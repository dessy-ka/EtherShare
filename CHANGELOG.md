# Changelog

All notable changes to EtherShare are listed here, newest first.

Each release needs a heading of the form `## [1.0.0] - 2026-12-12`, written exactly
like that at the start of a line. The release workflow copies the section whose
heading matches the tag (tag `v1.0.0` uses `[1.0.0]`).

Write for users, not developers. GitHub adds the list of merged pull requests
under "What's changed" on its own.

## [1.1.0] - 2026-12-23

### Added
- Incoming transfer requests now appear as a card in the sidebar, with Accept and Decline buttons. When several requests are waiting they stack, with a count of how many more there are.
- **History & privacy** settings (Settings, Storage): clear your transfer history in one click, or choose how long finished transfers are kept (forever, 90, 30, 7 or 1 day). Deleted entries, including file names, are wiped from the app's database file, not just hidden. Running and paused transfers and the files you received are never touched.
- Choosing a file or folder that is already in the send list is now refused with a message, instead of adding it twice.
- When the other computer cancels a transfer, you now see a message saying so.

### Changed
- When an app colour is in use, the Appearance setting reads "Palette" instead of still showing Light or Dark.
- The "Keep finished transfers" setting uses the app's own dropdown, which follows your colour theme.
- On the Send page, "Clear selection" and "Send files" now sit level on one row.
- The sidebar is a little wider, the Ethernet icon is centred in its pulsing ring, and message pop-ups no longer have a thick coloured edge.
- Uninstalling and choosing to delete your data now also removes the window's cache folder (`%APPDATA%\ethershare.exe`). Your received files are still never deleted.

### Fixed
- Only the first two incoming requests showed up. Any more were never offered to the receiver until an earlier transfer finished, so the counter stayed at two. All requests now arrive at once; the limit on simultaneous transfers only applies once they are accepted and sending.
- Incoming requests no longer change order between refreshes; the oldest is always at the front.
- Cancelling a paused transfer now cancels it on the other computer too. Before, the other side kept showing it as paused, and pressing Resume there showed "transfer is cancelled, not paused" or made the item disappear.
- Transfers that failed or were cancelled now record when they ended, so "keep finished transfers" counts from the right date.

### Removed
- The unused "nickname" field for paired devices.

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
