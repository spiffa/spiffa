#!/usr/bin/env bash
# smoke.sh <windows SETUP.EXE | macos DMG>: installs the release's app on the
# release workflow's runner and goes through it as a user does: the first start
# with nothing but the app's own spiffa command, links, a second launch, an
# update, and taking it off again. It installs programs, registers the spiffa://
# links and changes the PATH, so it runs nowhere else. (On Windows it runs in
# Git's bash.)
#
# SPIFFA_VERSION is the version the app and the command must be of, else the
# Makefile's VERSION. OUT_DIR gets a screenshot and the logs.
set -euo pipefail

if [[ ${GITHUB_ACTIONS:-} != true ]]; then
	echo "smoke.sh runs only on the release runner: it installs the app and registers its links" >&2
	exit 2
fi
system=${1:-} artefact=${2:-}
[[ ($system == windows || $system == macos) && -f $artefact ]] || { echo "usage: smoke.sh windows SETUP.EXE | macos DMG" >&2; exit 2; }
artefact=$(cd "$(dirname "$artefact")" && pwd)/$(basename "$artefact")
cd "$(dirname "$0")/.."
version=${SPIFFA_VERSION:-$(sed -n 's/^VERSION *?= *//p' ../Makefile)}
id=com.timokorkalainen.spiffa
out=${OUT_DIR:-$PWD/smoke}
mkdir -p "$out"

export SPIFFA_PORT=8190
at=http://127.0.0.1:$SPIFFA_PORT
home=$(mktemp -d)/spiffa
if [[ $system == windows ]]; then
	# the programs that are no Git's get Windows paths, and their own /S and /TN
	export SPIFFA_HOME MSYS_NO_PATHCONV=1
	SPIFFA_HOME=$(cygpath -w "$home")
	local_data=$(cygpath -u "$LOCALAPPDATA")
	logs=$local_data/$id/logs
	folder=$local_data/Spiffa
	cli=$folder/cli/spiffa.exe
else
	export SPIFFA_HOME=$home
	logs=$HOME/Library/Logs/$id
	app=/Applications/Spiffa.app
	cli=$app/Contents/MacOS/spiffa
fi
log=$logs/spiffa-app.log

current=starting
fail() {
	echo "smoke: step \"$current\": $*" >&2
	for file in "$log" "$logs/installer.log"; do
		[[ ! -f $file ]] || { echo "== $file" >&2; tail -n 60 "$file" >&2; }
	done
	exit 1
}
trap 'status=$?; cp "$logs"/*.log "$out/" 2>/dev/null || true; ((status == 0)) || echo "smoke: failed at \"$current\"" >&2' EXIT
trap 'fail "line $LINENO: $BASH_COMMAND"' ERR
step() { current=$1; echo "smoke: $1"; }

# the log's part after mark
mark() { marked=$(wc -c <"$log" 2>/dev/null | tr -d ' ' || true); marked=${marked:-0}; }
since() { tail -c "+$((marked + 1))" "$log" 2>/dev/null || true; }
# shows PATTERN SECONDS: the new part of the log has a line that matches
shows() {
	local until=$((SECONDS + $2))
	until since | grep -qE -- "$1"; do
		((SECONDS < until)) || fail "no \"$1\" in the log within $2 s"
		sleep 1
	done
}
is() { [[ $2 == "$3" ]] || fail "$1 is \"$2\", want \"$3\""; }
holds() { [[ $2 == *"$3"* ]] || fail "$1 is \"$2\", want it to hold \"$3\""; }

# ---- what each system does its own way

windows_install() { "$artefact" /S || fail "the installer ended with $?"; }
# launch [ARGUMENT...]: starts the app, and returns
windows_launch() { (cd "$folder" && powershell -NoProfile -Command "Start-Process -FilePath '$(cygpath -w "$folder/spiffa-app.exe")'${1:+ -ArgumentList '$1'}"); }
windows_link() { powershell -NoProfile -Command "Start-Process '$1'"; }
windows_apps() { powershell -NoProfile -Command "@(Get-Process spiffa-app -ErrorAction SilentlyContinue).Count" | tr -d '\r'; }
windows_quit() { powershell -NoProfile -Command "Get-Process spiffa-app -ErrorAction SilentlyContinue | Stop-Process -Force"; }
windows_value() { powershell -NoProfile -Command "(Get-ItemProperty '$1' -ErrorAction SilentlyContinue).'$2'" | tr -d '\r'; }
windows_screenshot() {
	powershell -NoProfile -Command "Add-Type -AssemblyName System.Windows.Forms, System.Drawing; \$b = [Windows.Forms.Screen]::PrimaryScreen.Bounds; \$i = New-Object Drawing.Bitmap \$b.Width, \$b.Height; [Drawing.Graphics]::FromImage(\$i).CopyFromScreen(0, 0, 0, 0, \$i.Size); \$i.Save('$(cygpath -w "$out")\\app.png')"
}

macos_install() {
	local volume
	volume=$(mktemp -d)
	hdiutil attach "$artefact" -nobrowse -readonly -mountpoint "$volume"
	rm -rf "$app"
	cp -R "$volume/Spiffa.app" /Applications/
	hdiutil detach "$volume"
	/System/Library/Frameworks/CoreServices.framework/Frameworks/LaunchServices.framework/Support/lsregister -f "$app"
}
macos_launch() { open --env "SPIFFA_HOME=$SPIFFA_HOME" --env "SPIFFA_PORT=$SPIFFA_PORT" "$app"; }
# with no variable of Spiffa's, as from a web page: the session's service tells the app where Spiffa is
macos_link() { env -u SPIFFA_HOME -u SPIFFA_PORT open "$1"; }
macos_apps() { pgrep -x spiffa-app | wc -l | tr -d ' '; }
macos_quit() { osascript -e "tell application id \"$id\" to quit" || pkill -x spiffa-app || true; }
macos_screenshot() { screencapture -x "$out/app.png"; }

on() { local what=$1; shift; "${system}_$what" "$@"; }
gone() {
	for _ in {1..20}; do [[ $(on apps) != 0 ]] || return 0; sleep 1; done
	fail "the app still runs"
}

# ---- the steps

step "install"
mark
if [[ $system == macos ]]; then
	# a runner answers no password dialog: the folder is the user's, so the link is made plainly
	sudo mkdir -p /usr/local/bin
	sudo chown "$USER" /usr/local/bin
	[[ ! -e /usr/local/bin/spiffa ]] || fail "there is a /usr/local/bin/spiffa already"
fi
on install

step "what is in the bundle"
is "the command's version" "$("$cli" version | tr -d '\r')" "spiffa $version"
if [[ $system == windows ]]; then
	for file in LICENSE NOTICE THIRD_PARTY.md; do [[ -f $folder/$file ]] || fail "there is no $file"; done
	holds "the Run value" "$(windows_value 'HKCU:\Software\Microsoft\Windows\CurrentVersion\Run' Spiffa)" "--autostart"
	holds "the links' command" "$(windows_value 'HKCU:\Software\Classes\spiffa\shell\open\command' '(default)')" "spiffa-app.exe"
	grep -q "spiffa install --no-service ended with 0" "$logs/installer.log" || fail "spiffa install did not end with 0"
	grep -q "spiffa start ended with 0" "$logs/installer.log" || fail "spiffa start did not end with 0"
else
	plist() { plutil -extract "$1" raw "$app/Contents/Info.plist"; }
	is "the identifier" "$(plist CFBundleIdentifier)" "$id"
	is "the app's version" "$(plist CFBundleShortVersionString)" "$version"
	is "the links' scheme" "$(plist CFBundleURLTypes.0.CFBundleURLSchemes.0)" spiffa
	is "the oldest macOS" "$(plist LSMinimumSystemVersion)" 13.0
	is "http on this machine" "$(plist NSAppTransportSecurity.NSAllowsLocalNetworking)" true
	for file in LICENSE NOTICE THIRD_PARTY.md; do [[ -f $app/Contents/Resources/$file ]] || fail "there is no $file"; done
	codesign --verify --strict "$cli"
	has=" $(lipo -archs "$cli") "
	holds "what the command is for" "$has" " x86_64 "
	holds "what the command is for" "$has" " arm64 "
fi

step "the first start"
on launch
if [[ $system == macos ]]; then
	shows 'spiffa command: Created' 60
	is "the link" "$(readlink /usr/local/bin/spiffa)" "$cli"
fi
shows 'start native .*: Started' 120
shows "the window loaded $at/\$" 60
if [[ $system == macos ]]; then
	# it downloads what thumbnails need last
	shows 'spiffa install exited Some\(0\)' 600
	[[ -f $logs/installer.log ]] || fail "there is no installer.log"
fi

step "a link while the app runs"
mark
on link "spiffa://p/-/a/smoke"
shows "the window loaded $at/p/-/a/smoke\$" 30

step "a second launch"
mark
on launch
[[ $system == macos ]] || shows 'another launch' 30
sleep 3
is "how many apps run" "$(on apps)" 1
on screenshot || echo "smoke: warning: no screenshot" >&2

step "a link that starts the app"
on quit
gone
mark
on link "spiffa://p/-/a/cold"
shows "the window loaded $at/p/-/a/cold\$" 60
! since | grep -q 'spiffa install exited' || fail "the second start did the first one's work again"

if [[ $system == windows ]]; then
	step "an update over the running app and Spiffa"
	windows_install
	is "the command's version" "$("$cli" version | tr -d '\r')" "spiffa $version"
	holds "Spiffa after the update" "$("$cli" status | tr -d '\r')" "running on $at"

	step "an update where Spiffa runs in WSL"
	schtasks /Create /SC ONCE /ST 23:59 /TN "Spiffa WSL" /TR "cmd /c exit 0" /F
	: >"$logs/installer.log"
	windows_install
	grep -q "the Spiffa WSL task exists: spiffa install skipped" "$logs/installer.log" || fail "spiffa install was not skipped"
	! grep -q '^spiffa ' "$logs/installer.log" || fail "the installer ran the command"
	mark
	windows_launch
	shows 'start wsl task: ' 60
	windows_quit
	schtasks /Delete /TN "Spiffa WSL" /F
else
	step "what starts at login"
	grep -q -- --autostart "$HOME/Library/LaunchAgents/Spiffa.plist" || fail "the app does not start at login"
	[[ -f $HOME/Library/LaunchAgents/$id.server.plist ]] || fail "Spiffa does not run as a service"
	if arch -x86_64 /usr/bin/true 2>/dev/null; then
		step "the app on an Intel Mac"
		on quit
		gone
		mark
		open --arch x86_64 "$app"
		shows "the window loaded $at/" 90
	fi
fi

step "a stopped Spiffa stays stopped until the window is opened"
on launch
mark
"$cli" stop
shows 'start native .*: Stopped' 120
on launch
shows 'start native .*: Started' 60

step "uninstall"
on quit
gone
if [[ $system == windows ]]; then
	# it goes on from a copy of itself, which the call does not wait for
	"$folder/uninstall.exe" /S
	for _ in {1..60}; do [[ -e $folder ]] || break; sleep 1; done
	[[ ! -e $folder ]] || fail "$(find "$folder") is left"
	is "the Run value" "$(windows_value 'HKCU:\Software\Microsoft\Windows\CurrentVersion\Run' Spiffa)" ""
	is "the links" "$(windows_value 'HKCU:\Software\Classes\spiffa\shell\open\command' '(default)')" ""
else
	"$cli" uninstall
	"$cli" stop
	rm -rf "$app" /usr/local/bin/spiffa "$HOME/Library/LaunchAgents/Spiffa.plist"
	[[ ! -e $HOME/Library/LaunchAgents/$id.server.plist ]] || fail "the service is left"
fi
echo "smoke: ok"
