export interface EthernetAdapter {
  name: string;
  description: string;
  interface_alias: string;
  interface_index: number;
  ipv6_if_index: number;
  ipv6_link_local?: string;
  ipv4_link_local?: string;
  media_connected: boolean;
  hardware_interface: boolean;
  connector_present: boolean;
  physical_medium_type: number;
  confidence_score: number;
  eligible: boolean;
  ineligible_reason?: string;
}

export type NetworkState =
  | 'searching'
  | 'ready'
  | 'no_cable'
  | 'no_adapter'
  | 'no_address'
  | 'error';

export interface NetworkStatus {
  selected_adapter?: EthernetAdapter;
  all_adapters: EthernetAdapter[];
  has_ipv6_link_local: boolean;
  has_ipv4_link_local: boolean;
  status: NetworkState;
  error_message?: string;
}

export type PeerState =
  | 'searching'
  | 'discovered'
  | 'available'
  | 'connecting'
  | 'connected'
  | 'offline';

export interface PeerEndpoint {
  device_id: string;
  device_name: string;
  addresses: string[];
  port: number;
  protocol_version: number;
  sources: string[];
  interface_index: number;
  last_seen: string;
  state: PeerState;
  trusted: boolean;
}

export interface SelectedFileInfo {
  path: string;
  name: string;
  size: number;
  is_dir: boolean;
}

export type TransferState =
  | 'pending'
  | 'preparing'
  | 'queued'
  | 'active'
  | 'paused'
  | 'completed'
  | 'failed'
  | 'cancelled'
  | 'interrupted';

export interface TransferFile {
  id: number;
  name: string;
  relative_path: string;
  size: number;
  sha256: string;
  transferred_bytes: number;
  state: TransferState;
  error_message?: string;
}

export interface Transfer {
  id: string;
  peer_id: string;
  peer_name: string;
  direction: 'send' | 'receive';
  files: TransferFile[];
  total_bytes: number;
  transferred_bytes: number;
  state: TransferState;
  speed_bps: number;
  eta_seconds: number;
  percentage: number;
  started_at: string;
  completed_at?: string;
  error_message?: string;
}

export interface TransferProgress {
  transfer_id: string;
  file_id: number;
  bytes_transferred: number;
  total_bytes: number;
  speed_bps: number;
  eta_seconds: number;
  percentage: number;
  state: TransferState;
}

export interface IncomingRequest {
  transfer_id: string;
  sender_id: string;
  sender_name: string;
  trusted: boolean;
  file_count: number;
  total_size: number;
  file_names: string[];
  received_at: string;
}

export interface TrustedDevice {
  id: number;
  device_id: string;
  device_name: string;
  fingerprint: string;
  trusted_at: string;
  nickname: string;
  auto_accept: boolean;
  status: string;
}

export interface FirewallRuleStatus {
  name: string;
  port: number;
  proto: string;
  active: boolean;
  details?: string;
}

export interface DiagnosticInfo {
  device_id: string;
  device_name: string;
  fingerprint: string;
  network_status: NetworkStatus;
  discovery_status: {
    mdns_active: boolean;
    mdns_error?: string;
    udp_fallback_active: boolean;
    udp_fallback_error?: string;
    peer_count: number;
  };
  listener_addr: string;
  listener_port: number;
  firewall_rules: FirewallRuleStatus[];
  recent_errors: string[];
  protocol_version: number;
  app_version: string;
}
