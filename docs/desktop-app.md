# The desktop app

Spiffa's desktop app: a window and a tray icon on the Spiffa of this machine, for Windows and macOS. This page is for those
who use it: installing it, what it shows when Spiffa does not answer, its tray, links, downloads, and where its log is. How
to build it is in [*Building the desktop app*](desktop-app-build.md).

The window shows Spiffa's own page, the one you can open in a browser too, so the app is optional. It has no server of its
own: when Spiffa does not run, it starts it. **Quit** ends the app only, and Spiffa runs on.

## Install

The downloads, and how to check them, are in [download.md](download.md).

The Windows installer is on the [latest release](https://github.com/spiffa/spiffa/releases/latest). There is no macOS app to download yet: its code is
type-checked, but it has not been built or run on a Mac.

### Windows

The installer is per user, and needs no administrator. It is unsigned: SmartScreen warns, and **More info → Run
anyway** starts it. It installs to `%LOCALAPPDATA%\Spiffa\` and writes, for this Windows user:
- `HKCU\Software\Microsoft\Windows\CurrentVersion\Run`, the value `Spiffa`: the app starts at log-on, in the tray;
- `HKCU\Software\Classes\spiffa`, the `spiffa://` links.

An installer that carries the `spiffa` command puts it into `%LOCALAPPDATA%\Spiffa\cli\` and sets Spiffa up on Windows
itself: it runs [`spiffa install --no-service`](install.md#what-install-writes), which puts that folder on your `PATH`,
connects the agent clients it finds and the first time downloads about 135 MB for thumbnails, and `spiffa start`. There is no
log-on task, as the app starts Spiffa. Where Spiffa runs in WSL, so that Windows has the task `Spiffa WSL`, it leaves all of
that, and so it does when Windows does not say whether it has the task: the app then offers to set Spiffa up. What the
command said is in `%LOCALAPPDATA%\com.timokorkalainen.spiffa\logs\installer.log`.

**Updating** is the new installer over the running app, clicked through or silent: it closes the app, stops Spiffa, replaces
both and starts Spiffa again. It keeps all that Spiffa has: your reviews and settings, which agents are connected, remote
access and its address, so that your devices stay paired. That holds also when you choose to have the other version's files
removed first. Agents go on: one that runs the `spiffa` command keeps the old one, under another name, until its client
ends, and talks to the new Spiffa with it.

**Uninstalling** (*Spiffa* in Windows' Installed apps) closes the app and removes it, the `Run` value and the links, and,
where it carried the command, stops Spiffa and takes back what `spiffa install` wrote. Your reviews in
`%USERPROFILE%\.spiffa`, the `Spiffa WSL` task and the app's log stay. While an agent still runs the command, its file stays
until you next log on, which the uninstaller says.

From a script, `Spiffa_<version>_x64-setup.exe /S /R` installs or updates silently, and starts the app as it ends (`/R`);
`%LOCALAPPDATA%\Spiffa\uninstall.exe /S` uninstalls. From WSL run them through `cmd.exe` from a Windows folder, such as
`cd /mnt/c/Windows && cmd.exe /c "%USERPROFILE%\Downloads\Spiffa_<version>_x64-setup.exe" /S /R`.

### macOS

For macOS 13 and later, on Apple silicon and Intel. Open the `.dmg`, drag Spiffa into Applications and open it from there.
The app carries the `spiffa` command, and its first start, and that of each new version, sets Spiffa up with it:
- it links the command as `/usr/local/bin/spiffa`, which every terminal finds. macOS asks for your password when that folder
  is an administrator's: "Spiffa wants to add the spiffa command to /usr/local/bin." If you cancel, the command is linked as
  `~/.local/bin/spiffa`, which your `PATH` may not have; **Install the spiffa Command…** in the app's menu asks again. A
  `/usr/local/bin/spiffa` that is not the app's stays as it is;
- it runs [`spiffa install`](install.md#what-install-writes), which has Spiffa run as your service, connects the agent clients
  it finds, and the first time downloads about 135 MB for thumbnails. What it said is in
  `~/Library/Logs/com.timokorkalainen.spiffa/installer.log`.

When there is another `spiffa` already, such as one you built from source, the first start leaves all of that alone, and the
app shows that one's Spiffa. A first start that fails is tried again as the app next starts.

**Updating** is the new app in place of the old one, then opening it.

**Uninstalling**: quit the app, run `spiffa uninstall`, put the app into the Trash, and `sudo rm /usr/local/bin/spiffa`.
Your reviews in `~/.spiffa` stay.

## When Spiffa does not run

The app starts Spiffa when you start the app, open its window or a link, or press a button in it. While it only runs in the
tray, it starts a Spiffa that ended by itself, as after a crash, and leaves one that you stopped with `spiffa stop`. It never
starts WSL by itself: a Spiffa in WSL that went with `wsl --shutdown` is one that you stopped, and so is one whose WSL
Windows shut down as idle, which [`spiffa install --wslconfig`](install.md#what-install-writes) in WSL prevents. An agent that needs Spiffa
starts it too.

Until Spiffa answers, the window says how it is:

| The window says | When | What to do |
|---|---|---|
| *Starting Spiffa* | Spiffa starts, however long that takes, as while it brings its database up to date | wait: the window shows Spiffa as soon as it answers |
| *Spiffa isn't set up* | there is no Spiffa here to start | press **Set up Spiffa**: the app does what its installer does, with the `spiffa` command that came with it. An app without the command says how to [install](install.md) Spiffa, and finds it within a minute |
| *Setting up Spiffa* | you pressed that, or the macOS app starts for the first time | wait: it says what it does |
| *Spiffa could not be set up* | the command failed, and the window says why | **Try again**; what it did is in the installer's log |
| *Spiffa is stopped* | you stopped it with `spiffa stop`, or WSL stopped, by `wsl --shutdown` or when idle | press **Start** when you want it again |
| *Spiffa did not start* | it could not: the window says why, what to do about it, and the error itself below | do that, then **Try again**. The app also tries every 5 minutes |
| *Spiffa did not start*: "Windows does not say whether Spiffa runs in WSL here." | Windows gave no list of its tasks, and none by the name `Spiffa WSL`, and Spiffa is not set up on Windows itself | **Try again**. Only where WSL has no Spiffa, **Set up Spiffa on Windows**, the second choice, sets up one there |
| *Spiffa isn't answering* | it was started, and did not answer for 90 seconds | **Try again**, or run `spiffa doctor` in a terminal, which says what is wrong |

A link or **Pair a device** that comes meanwhile opens once Spiffa answers. One that comes while Spiffa starts has it started
again when that start comes to nothing.

**Another port.** When another program has Spiffa's port, 7531, the window says so. To give Spiffa another, write
`SPIFFA_PORT=7541` into the file `spiffa.env` in its home (`~/.spiffa/spiffa.env`, on Windows
`%USERPROFILE%\.spiffa\spiffa.env`) and press **Try again**; where Spiffa runs as a service, as on macOS and in WSL, run
`spiffa install` first. The app goes to whatever port Spiffa has.

## Which Spiffa it shows

Most people have one Spiffa, and the app shows that. With more than one:
- **On Windows, the one in WSL** comes first, when `spiffa install` there made the Windows task `Spiffa WSL`. The app starts
  WSL by that task, when you ask for Spiffa. `SPIFFA_APP_START=native`, as a variable of your Windows user's, has it show the one on Windows itself,
  and `wsl` never that one.
- Otherwise it is the one that the `spiffa` command tells (`spiffa start --app`, [*Code reviews and the
  server*](commands.md#code-reviews-and-the-server)): the one whose home `SPIFFA_HOME` names, when the app itself has that
  variable, which one set in a terminal's settings is not; else the one that runs as your service; else the one in
  `~/.spiffa`. The app makes no new Spiffa unless you press **Set up Spiffa**, and goes to the port that one has.

It finds the `spiffa` command on its `PATH`, and on macOS also in `/opt/homebrew/bin`, `/usr/local/bin` and `~/.local/bin`,
as an app that the Finder starts does not have them on its `PATH`.

## Tray and menu bar

The icon counts what waits for you, over all projects, and its tooltip names them. It is grey while Spiffa is down or the
count cannot be read. A click opens the menu: **Open Spiffa**, **Pair a device** (the Devices page with its code) and
**Quit**. Closing the window hides it in the tray.

On macOS the icon is in the menu bar, in the menu bar's own colour with the count beside it, and faint while Spiffa is down.
The app's icon is in the Dock only while its window shows. The menu has one item more, **Open at Login**: the app turns
that on at its first start, once it is in the folder it stays in (not in the `.dmg`), and starts in the menu bar then, with
no window. What you turn off stays off, here or in System Settings under Login Items; one that you turned off there, the
menu opens System Settings for. It is the LaunchAgent `~/Library/LaunchAgents/Spiffa.plist`.

## Links

`spiffa://p/<project>/a/<asset>[/v/<n>][#t-<id>]` (`spiffa://p/-/a/…` for an asset in no project, and the old
`spiffa://a/<asset>…`) opens that asset, version or thread in the window, and starts the app when it does not run. Any
other `spiffa://` link only opens the window.

`spiffa open` and `spiffa compare` hand the app the pages of assets, in WSL too, when they are of the Spiffa that the app
shows; those of another one open in the browser ([*App links*](install.md#app-links)). A link names no Spiffa, as any web
page may have one.

## Downloads

What you download from Spiffa's page goes into your Downloads folder, never over a file that is there. Windows shows it in
the window, and macOS in the Finder once it is there.

## Log and data

| | Windows | macOS |
|---|---|---|
| The app's log | `%LOCALAPPDATA%\com.timokorkalainen.spiffa\logs\spiffa-app.log` | `~/Library/Logs/com.timokorkalainen.spiffa/spiffa-app.log` |
| The window's size and place | `%APPDATA%\com.timokorkalainen.spiffa\` | `~/Library/Application Support/com.timokorkalainen.spiffa/` |
| The page's own storage | `%LOCALAPPDATA%\com.timokorkalainen.spiffa\` | `~/Library/WebKit/com.timokorkalainen.spiffa/` |

The log, in local time, has each page the window is sent to and has loaded, each start of Spiffa and how it went, such as
`start wsl task: Started` or `start native C:\…\spiffa.exe: Failed(…)`, the count, and each further launch of the app.
Reviews and drafts are Spiffa's, in `SPIFFA_HOME`, not the app's.
