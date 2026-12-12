# EtherShare

A zero-configuration, peer-to-peer desktop file transfer system for direct Ethernet connections.

## Overview

EtherShare enables two computers connected via Ethernet to discover each other, establish a secure connection, and exchange files — without routers, DHCP, SMB, or manual IP configuration.

**Just connect a cable, open the app, and send.**

## Download

Get the latest version from the [Releases page](https://github.com/dessy-ka/EtherShare/releases):

- **`EtherShare-<version>-windows-amd64-setup.exe`** — installer (recommended). Adds Start Menu and desktop shortcuts and installs the WebView2 runtime if your PC lacks it.
- **`EtherShare-<version>-windows-amd64-portable.exe`** — single file, no install.

Windows may show an "unknown publisher" SmartScreen warning because the app is not code-signed. Choose **More info → Run anyway**. Uninstalling removes the program but keeps your paired devices, history and received files.

## How it works

1. Connect the two computers with an Ethernet cable and open EtherShare on both.
2. They find each other automatically. Pick the other computer and pair once with an 8-digit code.
3. Choose files or folders and send. The receiver accepts, and the transfer starts.

Transfers can be **paused, resumed and cancelled** from either computer. Resuming survives restarting the app, and both computers must be online to resume. Cancelling removes partial files.

## Features

- **Zero Configuration** — No manual IP addresses, subnet masks, or network shares
- **Peer-to-Peer** — Files travel directly between computers, no cloud needed
- **Auto Discovery** — mDNS/DNS-SD + UDP fallback finds peers automatically
- **Secure by Default** — SPAKE2+ pairing bound to the TLS 1.3 channel, SHA-256 integrity check on every file
- **Pause, Resume and Cancel** — From either side, with resume after interruptions or restarts
- **Folders and Large Selections** — Files are prepared in the background with progress
- **Modern UI** — Clean, responsive desktop interface built with React

## Tech Stack

| Layer | Technology |
|-------|-----------|
| Desktop Framework | Wails v3 |
| Backend | Go |
| Frontend | React + TypeScript |
| Styling | CSS |
| Discovery | mDNS/DNS-SD + UDP fallback |
| Security | TLS 1.3 + SPAKE2+ |
| Integrity | SHA-256 per file |
| Storage | SQLite |

## Project Structure

```
ethershare/
├── main.go             # Wails application entry point
├── backend/
│   ├── app/            # Service exposed to the UI: pairing, transfers, settings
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
│   ├── bindings/       # Generated Go → TypeScript bindings (tracked)
│   └── src/
│       ├── components/
│       ├── pages/
│       ├── services/
│       ├── styles/
│       ├── types/
│       └── utils/
├── build/              # Wails config, icons, Windows installer script
├── migrations/         # SQLite schema
├── scripts/            # Firewall setup and cleanup
└── docs/               # Protocol documentation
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

# Build the portable app (build/bin/ethershare.exe)
wails3 build

# Build the app and the installer (build/bin/ethershare-amd64-installer.exe)
wails3 task windows:package
```

The installer needs [NSIS](https://nsis.sourceforge.io) on your PATH (`winget install NSIS.NSIS` or `choco install nsis`).

The Wails development configuration and task files are tracked under `Taskfile.yml` and `build/`. Use the Wails v3.1.0 CLI with this project. Do not remove those source files; only generated binaries under `build/bin/` are ignored.

### Tests

```bash
go test ./backend/... -race
cd frontend && pnpm tsc --noEmit
```

CI runs both on Windows, and builds the app, for every push and pull request.

### Bindings

`frontend/bindings/` is generated from the Go code but kept in git. After changing an exposed Go method or model, run `wails3 generate bindings -ts` (or any build) and commit the result with your change.

### Releasing

1. Add a `## [x.y.z] - date` section to `CHANGELOG.md` and set the version in `frontend/package.json`, `build/config.yml`, `build/windows/info.json` and `AppVersion` in `backend/app/service.go`.
2. Merge to `main`, then push a tag: `git tag -a vx.y.z -m "EtherShare x.y.z" && git push origin vx.y.z`.
3. The release workflow runs the tests, builds the installer and portable app, and publishes a GitHub Release. The notes come from `CHANGELOG.md`, with GitHub's list of merged pull requests grouped by label.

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

## Status and Roadmap

EtherShare 1.0 runs on Windows 11 (64-bit). Linux and macOS support is planned; several parts (credential storage, adapter selection, discovery binding, firewall handling) are Windows-specific today and would need per-platform versions.

See [`docs/protocol.md`](docs/protocol.md) for the transfer protocol, and [`CHANGELOG.md`](CHANGELOG.md) for what changed in each release.

## License

MIT. See [`LICENSE`](LICENSE).
