# EtherShare Documentation

## Specification

The system specification (v1.2) defines the complete product requirements and system design.

## Architecture

See the [Implementation Plan](../../docs/architecture.md) for detailed component breakdowns.

## Network Protocol

EtherShare uses a custom application-level protocol called LFTP (Local File Transfer Protocol) operating over authenticated encrypted TCP streams.

### Discovery Flow

1. Application starts → enumerates Ethernet adapters
2. Selects best physical Ethernet adapter (scored by hardware flags, link state, addresses)
3. Begins mDNS service advertisement on `_lantransfer._tcp.local.`
4. Simultaneously listens for peer mDNS advertisements
5. If mDNS fails → falls back to UDP beacons on port 45877
6. Peers deduplicated by device ID across both discovery methods

### Connection Flow

1. Peer discovered → endpoint resolved (IP + port + IPv6 zone)
2. TCP connection initiated to port 45876
3. HELLO message exchanged (protocol version + capabilities)
4. If first time: SPAKE2+ pairing with 8-digit code
5. TLS 1.3 mutual authentication established
6. Session marked ready → transfer operations available

### Transfer Flow

1. Sender builds file manifest (paths, sizes, SHA-256 checksums)
2. FILE_OFFER sent to receiver
3. Receiver displays approval dialog → FILE_ACCEPT or FILE_REJECT
4. Data streamed in 1 MiB chunks via FILE_DATA messages
5. Receiver writes to temp file, verifies SHA-256
6. On match: atomic rename to final destination
7. TRANSFER_COMPLETE confirms success
