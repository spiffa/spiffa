#!/usr/bin/env bash
# win-build.sh <check|build [--with-cli DIR]|try --cli DIR>: tests and lints the
# app's workspace with Windows cargo, and with `build` also bundles the NSIS
# installer, which carries the spiffa.exe in DIR when it is given. `try` runs the app there once, beside an installed one (try_app, below), with the
# spiffa.exe in DIR. Run it from app/ of any worktree. cargo.exe cannot build
# reliably from a \\wsl$ path, so it builds a copy in the Windows user's
# profile, .cache\spiffa-app-build.
# The installer's version is the Makefile's VERSION, given to tauri build by
# --config, and the Tauri CLI must be the pin in Cargo.toml's
# [workspace.metadata.tauri-cli].
set -euo pipefail

mode=${1:-} cli_dir=''
case $mode in
check) (($# == 1)) || mode= ;;
build) (($# == 1)) || { [[ $# == 3 && $2 == --with-cli ]] && cli_dir=$3; } || mode= ;;
try) [[ $# == 3 && $2 == --cli ]] && cli_dir=$3 || mode= ;;
*) mode= ;;
esac
if [[ -z $mode ]]; then
	echo "usage: tools/win-build.sh <check|build [--with-cli DIR]|try --cli DIR>" >&2
	exit 2
fi
if [[ -n $cli_dir ]]; then
	if [[ ! -f $cli_dir/spiffa.exe ]]; then
		echo "there is no spiffa.exe in $cli_dir" >&2
		exit 1
	fi
	cli_dir=$(realpath "$cli_dir")
fi
if [[ $mode == try ]]; then
	case ${SPIFFA_PORT:-7531} in
	7531 | 7532 | 20242)
		echo "set SPIFFA_PORT to a port other than the installed Spiffa's" >&2
		exit 2
		;;
	esac
fi

if [[ $mode != check ]]; then
	version=$(make -s -C .. version)
	if [[ -z $version ]]; then
		echo "make version printed no version" >&2
		exit 1
	fi
	pin=$(sed -n '/^\[workspace\.metadata\.tauri-cli\]/,/^\[/s/^version = "\(.*\)"$/\1/p' Cargo.toml)
	if [[ -z $pin ]]; then
		echo "Cargo.toml has no [workspace.metadata.tauri-cli] version" >&2
		exit 1
	fi
fi

profile=$(cd "$(dirname "$(command -v cmd.exe)")" && cmd.exe /d /c "echo %USERPROFILE%" | tr -d '\r')
root=$(wslpath -u "$profile")/.cache/spiffa-app-build
mkdir -p "$root"
free=$(df --output=avail -BG "$root" | tail -1 | tr -dc 0-9)
if ((free < 20)); then
	echo "the Windows user's profile has under 20 GB free" >&2
	exit 1
fi

branch=$(git rev-parse --abbrev-ref HEAD)
SYNC=$root/${branch//\//-}/app
mkdir -p "$SYNC"
rsync -a --delete --exclude target/ --exclude node_modules/ --exclude src-tauri/gen/ --exclude src-tauri/cli/ ./ "$SYNC/"
# what an installer with the command also carries, beside app/ as here
cp ../LICENSE ../NOTICE ../THIRD_PARTY.md "$SYNC/../"

if [[ -e $SYNC/src-tauri/capabilities ]]; then
	echo "src-tauri/capabilities must not exist" >&2
	exit 1
fi

cd "$SYNC"
target=target
cargo() {
	cmd.exe /d /c "set PATH=%USERPROFILE%\.cargo\bin;%PATH%&& set CARGO_TARGET_DIR=%USERPROFILE%\.cache\spiffa-app-build\\$target&& cargo $*"
}

if [[ $mode != check ]]; then
	cli=$(cargo tauri --version 2>/dev/null | tr -d '\r' || true)
	if [[ $cli != "tauri-cli $pin" ]]; then
		echo "cargo tauri --version: ${cli:-no tauri-cli}" >&2
		echo "install tauri-cli $pin: cargo install tauri-cli --version $pin --locked" >&2
		exit 1
	fi
fi

# A program of Windows' with the try's own port, home and way to start Spiffa,
# and no other setting of this shell's. It starts in a folder of Windows'.
in_try() {
	(cd "$(dirname "$(command -v cmd.exe)")" && env SPIFFA_HOME="$(wslpath -w "$try_home")" SPIFFA_APP_START=native \
		WSLENV=SPIFFA_HOME:SPIFFA_PORT:SPIFFA_APP_START "$@" </dev/null) | tr -d '\r'
}
powershell() { in_try powershell.exe -NoProfile -NonInteractive -Command "$1"; }

# The new part of the try's log.
try_log() { tail -c "+$((try_logged + 1))" "$try_data/logs/spiffa-app.log" 2>/dev/null || true; }

# What is in the log by now is not looked at again.
try_mark() { try_logged=$(stat -c %s "$try_data/logs/spiffa-app.log" 2>/dev/null || echo 0); }

# try_launch [ARGUMENT]: launches the app, and prints its PID.
try_launch() { powershell "(Start-Process -PassThru -FilePath '$(wslpath -w "$try_exe")'${1:+ -ArgumentList '$1'}).Id"; }

# Ends the app by its PID.
try_kill() {
	powershell "Get-Process -Id $try_pid -ErrorAction SilentlyContinue | Where-Object Path -eq '$(wslpath -w "$try_exe")' | Stop-Process -Force"
	try_pid=''
}

# try_shows WHAT TEXT SECONDS: waits until the log shows TEXT.
try_shows() {
	local until=$((SECONDS + $3))
	until try_log | grep -qF -- "$2"; do
		if ((SECONDS >= until)); then
			echo "try: $1: no \"$2\" in the log within $3 s:" >&2
			try_log >&2
			exit 1
		fi
		sleep 0.5
	done
	echo "try: $1"
}

# Ends what the try started, the app by its PID and the server by spiffa stop,
# and removes its home, and the app's log and data when they were not there.
try_ends() {
	local status=$?
	trap - EXIT
	[[ -z $try_pid ]] || try_kill || status=1
	in_try "$try_cli" stop || status=1
	# WebView2's processes end a moment after the app
	for _ in {1..20}; do
		rm -rf "$try_home" 2>/dev/null || true
		[[ -n $try_kept || $status != 0 ]] || rm -rf "$try_data" "$try_settings" 2>/dev/null || true
		[[ -e $try_home ]] || [[ -z $try_kept && $status == 0 && (-e $try_data || -e $try_settings) ]] || break
		sleep 0.5
	done
	[[ ! -e $try_home ]] || { echo "try: $try_home could not be removed" >&2; status=1; }
	((status)) || echo "try: ok"
	exit $status
}

# try_app runs the app as the installed one runs, but under the identifier of
# tauri.dev.conf.json, so that it is another app to Windows, with no installer:
# it registers no links and no start at log-on. It uses the spiffa.exe beside it,
# with SPIFFA_PORT and a home made for the try. In the tray, it has to make no
# Spiffa in that home while there is none. Once there is one, it has to start
# it, show its page, take a link from a second launch, which ends, and leave it
# running as the app ends. In the tray again, it has to leave one that spiffa
# stop stopped, which it finds within a minute, until its window is opened.
try_app() {
	target=target-dev
	cargo tauri build --no-bundle --config "{\"version\":\"$version\"}" --config src-tauri/tauri.dev.conf.json -- --locked
	try_exe=$root/$target/release/spiffa-app.exe
	local identifier
	identifier=$(sed -n 's/.*"identifier": "\(.*\)".*/\1/p' src-tauri/tauri.dev.conf.json)
	# one with the installed app's identifier would hand over to that one
	if [[ $identifier != *.dev ]] || ! grep -qaF "$identifier" "$try_exe"; then
		echo "$try_exe does not have the identifier of tauri.dev.conf.json" >&2
		exit 1
	fi
	try_cli=$root/$target/release/cli/spiffa.exe
	mkdir -p "$(dirname "$try_cli")"
	cp "$cli_dir/spiffa.exe" "$try_cli"
	local at=http://127.0.0.1:$SPIFFA_PORT local_data roaming
	local_data=$(wslpath -u "$(cd "$root" && cmd.exe /d /c "echo %LOCALAPPDATA%" | tr -d '\r')")
	roaming=$(wslpath -u "$(cd "$root" && cmd.exe /d /c "echo %APPDATA%" | tr -d '\r')")
	try_data=$local_data/$identifier try_settings=$roaming/$identifier
	try_kept='' try_pid=''
	[[ ! -e $try_data ]] || try_kept=1
	try_mark
	try_home=$(mktemp -d "$root/try-XXXXXX")
	trap try_ends EXIT
	if [[ $(in_try "$try_cli" status) != "not running" ]]; then
		echo "try: a Spiffa answers on $at already" >&2
		exit 1
	fi
	local start
	start="start native $(wslpath -w "$try_cli")"
	try_pid=$(try_launch --autostart)
	try_shows "where there is no Spiffa, the app makes none" "$start: NotSetUp" 60
	try_shows "and offers to set one up" "index.html?os=windows&cli=1#not-set-up" 10
	try_kill
	if [[ -n $(ls -A "$try_home") ]]; then
		echo "try: the app left $(ls -A "$try_home") in the home" >&2
		exit 1
	fi
	in_try "$try_cli" start
	in_try "$try_cli" stop

	try_mark
	try_pid=$(try_launch)
	try_shows "the app starts Spiffa by the command beside it" "$start: Started" 60
	try_shows "the window shows Spiffa" "the window loaded $at/" 60
	local ended
	ended=$(powershell "\$second = Start-Process -PassThru -FilePath '$(wslpath -w "$try_exe")' -ArgumentList 'spiffa://p/-/a/try'; \$second.WaitForExit(10000)")
	if [[ $ended != True ]]; then
		echo "try: a second launch did not end within 10 s" >&2
		exit 1
	fi
	try_shows "a second launch hands over" "another launch: " 10
	try_shows "the link of the second launch opens" "the window loaded $at/p/-/a/try" 30
	try_kill
	if [[ $(in_try "$try_cli" status | head -n 1) != "running on $at "* ]]; then
		echo "try: Spiffa does not run on after the app has ended" >&2
		exit 1
	fi
	echo "try: Spiffa runs on after the app has ended"

	try_mark
	try_pid=$(try_launch --autostart)
	try_shows "launched in the tray, the app finds Spiffa" "the window loaded $at/" 60
	in_try "$try_cli" stop
	try_shows "a stopped Spiffa stays stopped" "$start: Stopped" 100
	try_shows "the window says so" "index.html?os=windows&cli=1#stopped" 10
	try_mark
	try_launch >/dev/null
	try_shows "opening the window starts it" "$start: Started" 60
	try_shows "the window shows Spiffa again" "the window loaded $at/" 60
	try_kill
}

if [[ $mode == try ]]; then
	try_app
	exit 0
fi

cargo test --locked --workspace
cargo clippy --locked --workspace -- -D warnings
[[ $mode == build ]] || exit 0

with=()
if [[ -n $cli_dir ]]; then
	bash tools/stage-cli.sh "$cli_dir" >/dev/null
	with=(--config src-tauri/tauri.with-cli.conf.json)
fi
cargo tauri build --bundles nsis --config "{\"version\":\"$version\"}" "${with[@]}" -- --locked
rm -rf src-tauri/cli
status=0
for built in "$root/target/release/spiffa-app.exe" "$root/target/release/bundle/nsis/Spiffa_${version}_x64-setup.exe"; do
	if [[ -f $built ]]; then
		echo "$built"
	else
		echo "missing: $built" >&2
		status=1
	fi
done
exit $status
