//go:build windows

package network

import (
	"fmt"
	"net"
	"sort"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

// WindowsAdapterEnumerator enumerates physical Ethernet adapters using
// GetAdaptersAddresses and GetIfEntry2 / MIB_IF_ROW2.
type WindowsAdapterEnumerator struct{}

// NewAdapterEnumerator returns the Windows implementation of AdapterEnumerator.
func NewAdapterEnumerator() AdapterEnumerator {
	return &WindowsAdapterEnumerator{}
}

// Enumerate queries Windows for Ethernet adapters, enriches them via GetIfEntry2,
// extracts link-local IPv4/IPv6 addresses, and scores each candidate.
func (w *WindowsAdapterEnumerator) Enumerate() ([]EthernetAdapter, error) {
	flags := uint32(windows.GAA_FLAG_INCLUDE_PREFIX | windows.GAA_FLAG_INCLUDE_ALL_INTERFACES)
	var size uint32 = 16384
	var buf []byte

	for {
		buf = make([]byte, size)
		err := windows.GetAdaptersAddresses(
			windows.AF_UNSPEC,
			flags,
			0,
			(*windows.IpAdapterAddresses)(unsafe.Pointer(&buf[0])),
			&size,
		)
		if err == nil {
			break
		}
		if err != windows.ERROR_BUFFER_OVERFLOW {
			return nil, fmt.Errorf("GetAdaptersAddresses failed: %w", err)
		}
		if size == 0 {
			return nil, fmt.Errorf("GetAdaptersAddresses returned zero buffer size")
		}
	}

	var adapters []EthernetAdapter
	for aa := (*windows.IpAdapterAddresses)(unsafe.Pointer(&buf[0])); aa != nil; aa = aa.Next {
		if aa.IfType != IfTypeEthernetCSMACD {
			continue
		}

		adapter := EthernetAdapter{
			Name:           windows.BytePtrToString(aa.AdapterName),
			Description:    windows.UTF16PtrToString(aa.Description),
			InterfaceAlias: windows.UTF16PtrToString(aa.FriendlyName),
			InterfaceIndex: aa.IfIndex,
			IPv6IfIndex:    aa.Ipv6IfIndex,
			InterfaceLUID:  aa.Luid,
			OperStatus:     aa.OperStatus,
		}

		if aa.PhysicalAddressLength > 0 && aa.PhysicalAddressLength <= uint32(len(aa.PhysicalAddress)) {
			mac := make(net.HardwareAddr, aa.PhysicalAddressLength)
			copy(mac, aa.PhysicalAddress[:aa.PhysicalAddressLength])
			adapter.HardwareAddr = mac
		}

		// Enrich with GetIfEntry2 / windows.MibIfRow2
		var row windows.MibIfRow2
		row.InterfaceLuid = aa.Luid
		if err := getIfEntry2(&row); err == nil {
			DecodeStatusFlags(row.InterfaceAndOperStatusFlags, &adapter)
			adapter.MediaType = row.MediaType
			adapter.PhysicalMediumType = row.PhysicalMediumType
			adapter.MediaConnectState = row.MediaConnectState
			adapter.MediaConnected = row.MediaConnectState == MediaConnectStateConnected && !adapter.NotMediaConnected
			if row.InterfaceIndex != 0 {
				adapter.InterfaceIndex = row.InterfaceIndex
			}
		} else {
			// Fallback if GetIfEntry2 fails: derive MediaConnected from OperStatus
			adapter.MediaConnected = aa.OperStatus == IfOperStatusUp
		}

		// Extract IPv4 and IPv6 link-local addresses
		for ua := aa.FirstUnicastAddress; ua != nil; ua = ua.Next {
			ip := sockaddrToIP(ua.Address.Sockaddr)
			if ip == nil {
				continue
			}
			if IsIPv6LinkLocal(ip) && adapter.IPv6LinkLocal == nil {
				adapter.IPv6LinkLocal = ip
			} else if IsIPv4LinkLocal(ip) && adapter.IPv4LinkLocal == nil {
				adapter.IPv4LinkLocal = ip
				adapter.IPv4PrefixLen = ua.OnLinkPrefixLength
			}
		}

		EvaluateAndScore(&adapter)
		adapters = append(adapters, adapter)
	}

	sort.SliceStable(adapters, func(i, j int) bool {
		if adapters[i].Eligible != adapters[j].Eligible {
			return adapters[i].Eligible
		}
		if adapters[i].ConfidenceScore != adapters[j].ConfidenceScore {
			return adapters[i].ConfidenceScore > adapters[j].ConfidenceScore
		}
		return adapters[i].InterfaceIndex < adapters[j].InterfaceIndex
	})

	return adapters, nil
}

// SelectBest picks the highest-scoring eligible adapter.
func (w *WindowsAdapterEnumerator) SelectBest(adapters []EthernetAdapter) (*EthernetAdapter, error) {
	return SelectBestAdapter(adapters)
}

func sockaddrToIP(sa *syscall.RawSockaddrAny) net.IP {
	if sa == nil {
		return nil
	}
	switch sa.Addr.Family {
	case windows.AF_INET:
		addr4 := (*syscall.RawSockaddrInet4)(unsafe.Pointer(sa))
		ip := make(net.IP, net.IPv4len)
		copy(ip, addr4.Addr[:])
		return ip
	case windows.AF_INET6:
		addr6 := (*syscall.RawSockaddrInet6)(unsafe.Pointer(sa))
		ip := make(net.IP, net.IPv6len)
		copy(ip, addr6.Addr[:])
		return ip
	default:
		return nil
	}
}

var (
	modiphlpapi     = windows.NewLazySystemDLL("iphlpapi.dll")
	procGetIfEntry2 = modiphlpapi.NewProc("GetIfEntry2")
)

func getIfEntry2(row *windows.MibIfRow2) error {
	r0, _, _ := procGetIfEntry2.Call(uintptr(unsafe.Pointer(row)))
	if r0 != 0 {
		return syscall.Errno(r0)
	}
	return nil
}
