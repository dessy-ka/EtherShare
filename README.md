# EtherShare

A zero-configuration, peer-to-peer desktop file transfer system for direct Ethernet connections.

## Overview

EtherShare enables two computers connected via Ethernet to discover each other, establish a secure connection, and exchange files — without routers, DHCP, SMB, or manual IP configuration.

**Just connect a cable, open the app, and send.**

## Features

- **Zero Configuration** — No manual IP addresses, subnet masks, or network shares
- **Peer-to-Peer** — Files travel directly between computers, no cloud needed
- **Auto Discovery** — mDNS/DNS-SD + UDP fallback finds peers automatically
- **Secure by Default** — SPAKE2+ pairing, TLS 1.3 encryption, SHA-256 integrity
- **Resumable Transfers** — Recover interrupted transfers without retransmitting
- **Modern UI** — Clean, responsive desktop interface built with React

## Tech Stack

| Layer | Technology |
|-------|-----------|
| Desktop Framework | Wails v3 |
| Backend | Go |
| Frontend | React + TypeScript |
| Styling | Tailwind CSS |
| Discovery | mDNS/DNS-SD + UDP fallback |
| Security | TLS 1.3 + SPAKE2+ |
| Integrity | SHA-256 per file |
| Storage | SQLite |

## Project Structure

```
ethershare/
├── backend/
│   ├── network/        # Ethernet adapter detection, addresses, monitoring
│   ├── discovery/      # mDNS + UDP fallback peer discovery
│   ├── connection/     # TCP listener/dialer, session management
│   ├── security/       # Device identity, SPAKE2+ pairing, TLS
│   ├── protocol/       # LFTP message framing and types
│   ├── transfer/       # Chunked streaming, queues, resume
│   ├── files/          # Manifests, checksums, path validation
│   ├── storage/        # SQLite database, settings, history
│   └── platform/       # OS-specific integration
│       └── windows/
├── frontend/
│   └── src/
│       ├── components/
│       ├── pages/
│       ├── hooks/
│       ├── stores/
│       └── types/
├── migrations/
├── scripts/
├── tests/
└── docs/
```

## Getting Started

### Prerequisites

- Windows 11 (64-bit)
- Go 1.27.4 or newer
- Node.js 22+ (required by pnpm 12)
- pnpm 12.26.0+
- Wails v3.1.0 CLI (`go install github.com/wailsapp/wails/v3/cmd/wails3@v3.1.0`)

### Development

```bash
# Install dependencies
cd frontend && pnpm install && cd ..

# Run in development mode
wails3 dev

# Build for production
wails3 build
```

The Wails development configuration and task files are tracked under `Taskfile.yml` and `build/`. Use the Wails v3.1.0 CLI with this project. Do not remove those source files; only generated binaries under `build/bin/` are ignored.

### Firewall Setup (Admin required, one-time)

```powershell
# Run as Administrator
.\scripts\firewall-setup.ps1 -ExePath ".\build\bin\ethershare.exe" -AdapterAlias "Ethernet"
```

## Network Ports

| Port | Protocol | Purpose |
|------|----------|---------|
| 5353 | UDP | mDNS discovery (standard) |
| 45876 | TCP | Peer file transfer sessions |
| 45877 | UDP | Custom discovery fallback |

## Development Phases

1. **Networking Foundation** — Adapter detection, discovery, TCP connectivity
2. **Basic File Transfer** — Pairing, encryption, streaming, integrity
3. **Full Desktop App** — Complete UI with all features
4. **Reliability & Security** — Resume, reconnect, hardening
5. **Cross-Platform** — Linux and macOS support (future)

## License

TBD
