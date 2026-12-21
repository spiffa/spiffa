# Download and install

Spiffa's releases are on GitHub: [the latest release](https://github.com/spiffa/spiffa/releases/latest) has
the Windows installer and `SHA256SUMS`. The installer carries the `spiffa` command and sets Spiffa up as it first starts.
On macOS and Linux you build Spiffa from source for now; a signed macOS app comes in a later release. Nothing here,
and no update or uninstall, deletes your reviews in `~/.spiffa`.

## macOS

For now you build Spiffa on a Mac from source, as on Linux below: the program is `dist/spiffa-darwin-arm64` on Apple
silicon, `dist/spiffa-darwin-amd64` on Intel, and `install` has it run as your LaunchAgent
([install.md](install.md#macos)). Nobody has tried Spiffa on a real Mac yet.

Once a release has the macOS app, for macOS 13 or later on Apple silicon and Intel:
1. Download `Spiffa_<version>_universal.dmg`. It is signed and notarised by Apple, so it opens without a warning.
2. Open it, drag Spiffa into Applications, and open Spiffa from there.
3. Its first start links the `spiffa` command into `/usr/local/bin`, where macOS asks for your password once, and runs
   `spiffa install`. If you cancel the password, the command is linked as `~/.local/bin/spiffa`: add that folder to your
   `PATH`, or choose **Install the spiffa Command…** in the app's menu later.

Uninstalling: quit the app, run `spiffa uninstall`, put the app into the Trash, then `sudo rm /usr/local/bin/spiffa`.
[desktop-app.md](desktop-app.md#macos) has the rest.

## Windows

1. Download `Spiffa_<version>_x64-setup.exe` and run it. It needs no administrator.
2. It is not signed yet, so SmartScreen warns: **More info → Run anyway**.

It installs the app and the `spiffa` command, puts the command on your `PATH` and runs `spiffa install`. Spiffa then
starts with the app when you log on. Uninstall it as any app, in Windows' Installed apps.
[desktop-app.md](desktop-app.md#windows) has updating, silent installs and what stays.

## Linux: build from source

There is no Linux download. You need git, GNU make, Go (the version `go.mod` names; a newer Go fetches it by itself) and
Node.js 20.9 or later with npm.
```
git clone https://github.com/spiffa/spiffa.git && cd spiffa
(cd page && npm ci)
make page binary
dist/spiffa-linux-amd64 install      # dist/spiffa-linux-arm64 with an ARM processor
```
Spiffa then runs as your systemd user unit. Keep the checkout: the `spiffa` that install links to is the file in `dist/`.
To update, `git pull`, then `make page binary` again: [install.md](install.md#linux) says how it restarts. Spiffa is
tested on linux/amd64; linux/arm64 is built for, not tested. The same steps work on a Mac, where the program is
`dist/spiffa-darwin-<amd64|arm64>`.

## Windows with WSL

Build Spiffa inside your WSL distribution as on Linux, then run `dist/spiffa-linux-amd64 install --wslconfig` and
`loginctl enable-linger` there ([install.md](install.md#windows-in-wsl-2)). The Windows installer may be added for its
window and tray icon: it finds the `Spiffa WSL` task and leaves the command to WSL.

## After installing

- Open `http://127.0.0.1:7531`, or run `spiffa doctor`, which says what works and how to mend the rest.
- Keep Node.js 20.9 or later installed: Spiffa makes its thumbnails with it. With ffmpeg it also previews video and sound.
  If you install either later, run `spiffa setup`.
- [install.md](install.md) lists everything install writes, and how to undo it.

## Checking a download

`SHA256SUMS` holds the SHA-256 hash of each download. In the folder of both:
- macOS and Linux: `shasum -a 256 -c SHA256SUMS --ignore-missing`
- Windows, in PowerShell: `(Get-FileHash Spiffa_<version>_x64-setup.exe).Hash` prints the hash of its line in
  `SHA256SUMS`, in capitals.
