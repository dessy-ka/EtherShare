# Changelog

All notable changes to EtherShare are listed here, newest first.

Each release needs a heading of the form `## [1.0.0] - 2026-12-12`, written exactly
like that at the start of a line. The release workflow copies the section whose
heading matches the tag (tag `v1.0.0` uses `[1.0.0]`).

Write for users, not developers. GitHub adds the list of merged pull requests
under "What's changed" on its own.

## [1.0.1] - 2026-12-12

### Changed
- Uninstalling now asks whether to also delete your EtherShare settings, paired devices and transfer history. The default is No, so reinstalling or updating keeps your paired devices. Files you have received are never deleted.
- For scripted uninstalls, `uninstall.exe /S` keeps your data and `uninstall.exe /S /DELETEDATA` deletes it.

## [1.0.0] - 2026-12-12

First stable release.

### Added
- Pause, resume and cancel work from either computer. A transfer paused on the receiving side can be resumed from there, and resuming survives restarting the app.
- Large selections of files are prepared in the background, with a progress percentage, instead of freezing the app.
- Transfers show a "Preparing" state, and paused and preparing transfers appear in the Send, Receive and All transfers lists.

### Changed
- Cancelling a transfer, from either side, removes the partial files.
- Connections try every known address of the other computer, so a changed or extra address no longer stops a transfer.
- Errors from pause, resume and cancel now appear as messages instead of failing silently.
- Offline devices can no longer be selected as a destination.
- File sizes, speeds and time remaining are formatted more clearly, including very large transfers.

### Security
- A device's identity is verified against its certificate before it is trusted during pairing, and pairing is tied to the encrypted connection.
- A file list is rejected if its sizes are impossible or any file is missing its checksum.
- Resuming refuses to continue if the source files were changed while the transfer was paused.

### Fixed
- A pause or cancel arriving just as a transfer finished could leave the two computers disagreeing about its state.
- Data already on its way could still finish and save a file after the receiver had cancelled.
- The app now keeps accepting connections after a temporary network error, and caps the number of simultaneous incoming connections.
- Files can be received onto a different drive from the temporary folder.
- A computer hanging up while an incoming request was waiting for approval now withdraws the request.
