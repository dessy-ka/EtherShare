package network

import (
	"errors"
	"sort"
	"strings"
)

// NDIS and Windows interface constants (kept OS-agnostic here for scoring & unit testing).
const (
	IfTypeEthernetCSMACD        uint32 = 6
	IfOperStatusUp              uint32 = 1
	MediaConnectStateConnected  uint32 = 1
	NdisMedium802_3             uint32 = 0
	NdisPhysicalMediumUnspec    uint32 = 0
	NdisPhysicalMedium802_3     uint32 = 14
)

// MIB_IF_ROW2.InterfaceAndOperStatusFlags uint8 bitmasks (Appendix C.8).
const (
	FlagHardwareInterface uint8 = 0x01
	FlagFilterInterface   uint8 = 0x02
	FlagConnectorPresent  uint8 = 0x04
	FlagNotAuthenticated  uint8 = 0x08
	FlagNotMediaConnected uint8 = 0x10
	FlagPaused            uint8 = 0x20
	FlagLowPower          uint8 = 0x40
	FlagEndPointInterface uint8 = 0x80
)

var (
	ErrNoEthernetAdapter = errors.New("no eligible physical Ethernet adapter found")
	ErrAdapterNotFound   = errors.New("requested Ethernet adapter not found")
)

var virtualDescriptionKeywords = []string{
	"hyper-v",
	"vmware",
	"virtualbox",
	"wsl",
	"tap-",
	"tap ",
	"wireguard",
	"loopback",
	"pseudo",
	"km-test",
	"vpn",
	"zerotier",
	"tailscale",
}

// AdapterEnumerator enumerates and selects physical Ethernet adapters.
type AdapterEnumerator interface {
	Enumerate() ([]EthernetAdapter, error)
	SelectBest(adapters []EthernetAdapter) (*EthernetAdapter, error)
}

// DecodeStatusFlags unpacks MIB_IF_ROW2.InterfaceAndOperStatusFlags bitmasks into adapter fields.
func DecodeStatusFlags(flags uint8, adapter *EthernetAdapter) {
	adapter.HardwareInterface = flags&FlagHardwareInterface != 0
	adapter.FilterInterface = flags&FlagFilterInterface != 0
	adapter.ConnectorPresent = flags&FlagConnectorPresent != 0
	adapter.NotMediaConnected = flags&FlagNotMediaConnected != 0
	adapter.Paused = flags&FlagPaused != 0
	adapter.LowPower = flags&FlagLowPower != 0
	adapter.EndPointInterface = flags&FlagEndPointInterface != 0
}

// IsVirtualDescription checks secondary heuristic keywords in adapter descriptions/aliases.
func IsVirtualDescription(desc, alias string) bool {
	combined := strings.ToLower(desc + " " + alias)
	for _, kw := range virtualDescriptionKeywords {
		if strings.Contains(combined, kw) {
			return true
		}
	}
	return false
}

// EvaluateAndScore computes eligibility and confidence score for a candidate Ethernet adapter
// following Appendix C.2, C.8, and C.9.
func EvaluateAndScore(adapter *EthernetAdapter) int {
	adapter.VirtualSuspect = IsVirtualDescription(adapter.Description, adapter.InterfaceAlias)

	// Hard eligibility checks first (Appendix C.9)
	switch {
	case adapter.FilterInterface:
		adapter.Eligible = false
		adapter.IneligibleReason = "filter interface"
	case adapter.NotMediaConnected || !adapter.MediaConnected:
		adapter.Eligible = false
		adapter.IneligibleReason = "media not connected"
	case adapter.OperStatus != IfOperStatusUp:
		adapter.Eligible = false
		adapter.IneligibleReason = "interface operationally down"
	case adapter.Paused:
		adapter.Eligible = false
		adapter.IneligibleReason = "network stack paused"
	default:
		adapter.Eligible = true
		adapter.IneligibleReason = ""
	}

	score := 0

	// PhysicalMediumType == NdisPhysicalMedium802_3 (14) is strong positive evidence;
	// NdisPhysicalMediumUnspecified (0) is neutral/allowed for USB-to-Ethernet dongles
	// when HardwareInterface is set.
	if adapter.PhysicalMediumType == NdisPhysicalMedium802_3 {
		score += 30
	} else if adapter.PhysicalMediumType != NdisPhysicalMediumUnspec {
		// Non-802.3 explicit physical medium (e.g., Native 802.11 Wi-Fi = 9)
		score -= 60
		adapter.Eligible = false
		if adapter.IneligibleReason == "" {
			adapter.IneligibleReason = "non-Ethernet physical medium"
		}
	}

	if adapter.HardwareInterface {
		score += 20
	}
	if adapter.ConnectorPresent {
		score += 15
	}
	if adapter.MediaConnected && !adapter.NotMediaConnected {
		score += 10
	}
	if IsIPv6LinkLocal(adapter.IPv6LinkLocal) {
		score += 10
	}
	if IsIPv4LinkLocal(adapter.IPv4LinkLocal) {
		score += 5
	}

	if adapter.FilterInterface {
		score -= 100
	}
	if adapter.NotMediaConnected {
		score -= 100
	}
	if adapter.VirtualSuspect {
		score -= 50
	}

	adapter.ConfidenceScore = score
	return score
}

// SelectBestAdapter picks the highest-scoring eligible Ethernet adapter deterministically.
func SelectBestAdapter(adapters []EthernetAdapter) (*EthernetAdapter, error) {
	if len(adapters) == 0 {
		return nil, ErrNoEthernetAdapter
	}

	candidates := make([]EthernetAdapter, 0, len(adapters))
	for _, a := range adapters {
		if a.Eligible {
			candidates = append(candidates, a)
		}
	}
	if len(candidates) == 0 {
		return nil, ErrNoEthernetAdapter
	}

	sort.SliceStable(candidates, func(i, j int) bool {
		if candidates[i].ConfidenceScore != candidates[j].ConfidenceScore {
			return candidates[i].ConfidenceScore > candidates[j].ConfidenceScore
		}
		return candidates[i].InterfaceIndex < candidates[j].InterfaceIndex
	})

	best := candidates[0]
	return &best, nil
}
