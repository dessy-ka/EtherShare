package network

import (
	"net"
	"time"
)

// EthernetAdapter represents a candidate network interface and its Windows/OS metadata.
type EthernetAdapter struct {
	Name               string           `json:"name"`
	Description        string           `json:"description"`
	InterfaceAlias     string           `json:"interface_alias"`
	InterfaceIndex     uint32           `json:"interface_index"`
	IPv6IfIndex        uint32           `json:"ipv6_if_index"`
	InterfaceLUID      uint64           `json:"interface_luid"`
	IPv6LinkLocal      net.IP           `json:"ipv6_link_local,omitempty"`
	IPv4LinkLocal      net.IP           `json:"ipv4_link_local,omitempty"`
	IPv4PrefixLen      uint8            `json:"ipv4_prefix_len"`
	HardwareAddr       net.HardwareAddr `json:"hardware_addr,omitempty"`
	OperStatus         uint32           `json:"oper_status"`
	MediaConnectState  uint32           `json:"media_connect_state"`
	MediaConnected     bool             `json:"media_connected"`
	HardwareInterface  bool             `json:"hardware_interface"`
	FilterInterface    bool             `json:"filter_interface"`
	ConnectorPresent   bool             `json:"connector_present"`
	NotMediaConnected  bool             `json:"not_media_connected"`
	Paused             bool             `json:"paused"`
	LowPower           bool             `json:"low_power"`
	EndPointInterface  bool             `json:"end_point_interface"`
	MediaType          uint32           `json:"media_type"`
	PhysicalMediumType uint32           `json:"physical_medium_type"`
	VirtualSuspect     bool             `json:"virtual_suspect"`
	UnverifiedOverride bool             `json:"unverified_override"`
	ConfidenceScore    int              `json:"confidence_score"`
	Eligible           bool             `json:"eligible"`
	IneligibleReason   string           `json:"ineligible_reason,omitempty"`
}

// InterfaceEventType classifies interface state transitions.
type InterfaceEventType string

const (
	EventConnected      InterfaceEventType = "connected"
	EventDisconnected   InterfaceEventType = "disconnected"
	EventAddressChanged InterfaceEventType = "address_changed"
	EventAdapterChanged InterfaceEventType = "adapter_changed"
)

// InterfaceEvent is emitted when the selected interface's link or addressing changes.
type InterfaceEvent struct {
	Type           InterfaceEventType `json:"type"`
	InterfaceIndex uint32             `json:"interface_index"`
	Adapter        *EthernetAdapter   `json:"adapter,omitempty"`
	Timestamp      time.Time          `json:"timestamp"`
}

// NetworkState represents the overall readiness of the Ethernet networking layer.
type NetworkState string

const (
	StateSearching   NetworkState = "searching"
	StateReady       NetworkState = "ready"
	StateNoCable     NetworkState = "no_cable"
	StateNoAdapter   NetworkState = "no_adapter"
	StateNoAddress   NetworkState = "no_address"
	StateError       NetworkState = "error"
)

// NetworkStatus summarizes the active adapter, all discovered adapters, and readiness.
type NetworkStatus struct {
	SelectedAdapter  *EthernetAdapter  `json:"selected_adapter,omitempty"`
	AllAdapters      []EthernetAdapter `json:"all_adapters"`
	HasIPv6LinkLocal bool              `json:"has_ipv6_link_local"`
	HasIPv4LinkLocal bool              `json:"has_ipv4_link_local"`
	Status           NetworkState      `json:"status"`
	ErrorMessage     string            `json:"error_message,omitempty"`
}
