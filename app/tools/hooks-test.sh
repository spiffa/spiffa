#!/usr/bin/env bash
# hooks-test.sh <old dir> <new dir>: runs the installer's hooks for real on the
# Windows beside this WSL, with the spiffa.exe in each folder, of two versions,
# and nothing installed: hooks-test.nsi has them work in a folder and registry
# key of the test's own, and has "spiffa install" and "uninstall" left out, which
# change the user's PATH and agent clients. It checks that an update and an
# uninstall go through while an agent runs the command (spiffa mcp), that the
# agent's goes on with the new server, and that all of it is left alone where
# Spiffa runs in WSL, or where Windows does not say whether it does. Then it
# runs the real installer, the script that Tauri's bundler wrote last, under a
# name of the test's own and with a stand-in for the app: an update that is
# clicked through (click-through.ps1), one that has the other version uninstalled
# first, and a silent one keep all that Spiffa has. SPIFFA_PORT names a free
# port. It needs the NSIS that Tauri's first bundle downloads and that script
# (win-build.sh build --with-cli).
set -euo pipefail
cd "$(dirname "$0")"

die() { echo "hooks-test: $*" >&2; exit 1; }
[[ $# == 2 && -f $1/spiffa.exe && -f $2/spiffa.exe ]] || { echo "usage: hooks-test.sh <old dir> <new dir>, each with a spiffa.exe" >&2; exit 2; }
case ${SPIFFA_PORT:-7531} in 7531 | 7532 | 20242) die "set SPIFFA_PORT to a port other than the installed Spiffa's" ;; esac

system32=$(dirname "$(command -v cmd.exe)")
value() { (cd "$system32" && cmd.exe /d /c "echo %$1%") | tr -d '\r'; }
local_data=$(value LOCALAPPDATA)
makensis=$(wslpath -u "$local_data")/tauri/NSIS/makensis.exe
[[ -f $makensis ]] || die "there is no NSIS in %LOCALAPPDATA%\\tauri: run win-build.sh build once"

base=$(wslpath -u "$(value USERPROFILE)")/.cache/spiffa-app-build
bundled=$base/target/release/nsis/x64
grep -qs 'oname=cli.spiffa.exe' "$bundled/installer.nsi" || die "there is no installer script with the command in $bundled: run win-build.sh build --with-cli"
mkdir -p "$base"
root=$(mktemp -d "$base/hooks-XXXXXX")
id=spiffa-$(basename "$root")
key="Software\\$id"
# what the real installer writes, under its own names
keys=("$key" "Software\\$id maker" "Software\\Classes\\$id" "Software\\Microsoft\\Windows\\CurrentVersion\\Uninstall\\$id")
home=$root/home to=$root/to log=$(wslpath -u "$local_data")/$id/logs/installer.log
in_test() { (cd "$system32" && env SPIFFA_HOME="$(wslpath -w "$home")" WSLENV=SPIFFA_HOME:SPIFFA_PORT "$@"); }
# the registry key's values
registry() { (cd "$system32" && reg.exe query "HKCU\\$key\\$1" 2>/dev/null) | tr -d '\r'; }

agent=''
# Ends the agent: it does as nothing holds its stdin any more.
agent_ends() {
	exec {to_agent}>&- {from_agent}<&-
	eval "exec ${AGENT[1]:-9}>&-" 2>/dev/null || true
	wait "$agent" || true
	agent=''
}
ends() {
	local status=$?
	trap - EXIT
	[[ -z $agent ]] || agent_ends
	for cli in "$to"/cli/spiffa.exe "$root"/real/cli/spiffa.exe "$root"/new/spiffa.exe; do
		[[ ! -f $cli ]] || in_test "$cli" stop </dev/null >/dev/null 2>&1 || true
	done
	for one in "${keys[@]}"; do (cd "$system32" && reg.exe delete "HKCU\\$one" /f) >/dev/null 2>&1 || true; done
	((status)) && [[ -f $log ]] && cat "$log" >&2
	for _ in {1..20}; do
		rm -rf "$root" "$(dirname "$(dirname "$log")")" 2>/dev/null && break
		sleep 0.5
	done
	[[ ! -e $root ]] || { echo "hooks-test: $root could not be removed" >&2; status=1; }
	((status)) || echo "hooks-test: ok"
	exit $status
}
trap ends EXIT

mkdir "$root/hooks" "$root/old" "$root/new" "$home"
cp hooks-test.nsi ../src-tauri/windows/hooks.nsh "$root/hooks/"
cp "$1/spiffa.exe" "$root/old/"
cp "$2/spiffa.exe" "$root/new/"
# makes the installer $1.exe, of the spiffa.exe in the folder $2, where the task $3 tells of a Spiffa in WSL, as $4 says
installer() {
	(cd "$root/hooks" && "$makensis" -V2 "-DOUT=$(wslpath -w "$root")\\$1.exe" "-DCLI=$(wslpath -w "$root/$2/spiffa.exe")" "-DBUNDLEID=$id" "-DKEY=$key" "-DWSL_TASK=$3" "-DSCHTASKS=\$SYSDIR\\${4:-schtasks.exe}" hooks-test.nsi) | tr -d '\r'
}
none="$id, which is no task"
installer old old "$none"
installer new new "$none"
installer wsl new 'Microsoft\Windows\Defrag\ScheduledDefrag' # every Windows has it
installer unsure new "$none" where.exe                        # which lists no tasks
installed() { in_test "$root/$1.exe" /S "/D=$(wslpath -w "$to")" </dev/null || die "the installer $1 ended with $?"; }
version() { in_test "$to/cli/spiffa.exe" version </dev/null | tr -d '\r'; }
running() { in_test "$to/cli/spiffa.exe" status </dev/null 2>&1 | tr -d '\r' | sed -n '1s/.*version \([^,)]*\).*/\1/p'; }
is() { [[ $2 == "$3" ]] || die "$1: \"$2\", want \"$3\""; echo "hooks-test: $1"; }
says() { grep -qF -- "$2" "$log" || die "$1: the log has no \"$2\""; echo "hooks-test: $1"; }
# what the hooks did by the log, in order
did() { tr -d '\r' <"$log" | grep -xE 'closes the app|spiffa .*:' | tr '\n' ' '; }
aside() { find "$to/cli" -name 'spiffa-*.old' 2>/dev/null | wc -l | tr -d ' '; }

old=$(in_test "$root/old/spiffa.exe" version </dev/null | tr -d '\r')
new=$(in_test "$root/new/spiffa.exe" version </dev/null | tr -d '\r')
[[ $old != "$new" ]] || die "both are $old"

installed old
is "an install puts the command there" "$(version)" "$old"
is "and starts Spiffa" "spiffa $(running)" "$old"
[[ $(registry Run) == *"--autostart"* ]] || die "there is no Run value: $(registry Run)"

# an agent's client, which talks to spiffa mcp over stdio
coproc AGENT { in_test "$to/cli/spiffa.exe" mcp --agent claude-code 2>"$root/agent.log"; }
agent=$AGENT_PID
exec {to_agent}>&"${AGENT[1]}" {from_agent}<&"${AGENT[0]}"
call() {
	local answer
	printf '%s\n' "$1" >&"$to_agent"
	read -r -t 60 answer <&"$from_agent" || die "the agent got no answer: $(cat "$root/agent.log")"
	[[ $answer == *'"result"'* ]] || die "the agent got: ${answer:0:300}"
}
call '{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"hooks-test","version":"1"}}}'
printf '%s\n' '{"jsonrpc":"2.0","method":"notifications/initialized"}' >&"$to_agent"
call '{"jsonrpc":"2.0","id":2,"method":"tools/list"}'
echo "hooks-test: an agent runs the command"

: >"$log"
installed new
is "an update puts the new command there" "$(version)" "$new"
# the app goes first, or it would start the Spiffa again that is stopped
is "it closes the app, then stops Spiffa, whose tunnel stays" "$(did)" "closes the app spiffa stop --keep-tunnel: spiffa version: spiffa start: "
is "the one in use is kept aside" "$(aside)" 1
is "the new Spiffa runs" "spiffa $(running)" "$new"
kill -0 "$agent" 2>/dev/null || die "the agent's process has ended"
call '{"jsonrpc":"2.0","id":3,"method":"tools/list"}'
is "the agent goes on with the new Spiffa" "spiffa $(running)" "$new"
in_test "$to/cli/spiffa.exe" stop </dev/null >/dev/null
call '{"jsonrpc":"2.0","id":4,"method":"tools/list"}'
is "and has it started" "spiffa $(running)" "$new"

: >"$log"
in_test "$to/uninstall.exe" /S "_?=$(wslpath -w "$to")" </dev/null || die "the uninstaller ended with $?"
is "an uninstall closes the app, then stops and uninstalls Spiffa" "$(did)" "closes the app spiffa stop: spiffa whoami: "
says "an uninstall says what stays" "stays until the next log on"
is "the command is gone" "$(find "$to/cli" -name spiffa.exe | wc -l | tr -d ' ')" 0
[[ $(registry Run) != *"--autostart"* ]] || die "the Run value is still there"
later=$(registry RunOnce | sed -n 's/^ *Spiffa uninstall *REG_SZ *//p')
[[ -n $later ]] || die "nothing is left to the next log on"
agent_ends
rm -f "$to/uninstall.exe" # _? above has it stay
# as Windows runs it: the line as it is, with no shell before it
(cd "$system32" && powershell.exe -NoProfile -NonInteractive -Command "\$start = New-Object Diagnostics.ProcessStartInfo 'cmd.exe', '${later#cmd.exe }'; \$start.UseShellExecute = \$false; [Diagnostics.Process]::Start(\$start).WaitForExit()" </dev/null)
[[ ! -e $to ]] || die "after the next log on $(find "$to") is there"
echo "hooks-test: the next log on removes the rest"

: >"$log"
installed wsl
says "where Spiffa runs in WSL, it is left alone" "spiffa install skipped"
is "and only the app is closed" "$(did)" "closes the app "
rm -rf "$to"
: >"$log"
installed unsure
says "where Windows does not say whether it does, no second one is set up" "does not say whether"
is "and only the app is closed there" "$(did)" "closes the app "

# --- the real installer ---
# The bundler's script, with names of the test's own in place of Spiffa's, its own copies of the hooks and the words,
# and a stand-in for the app, which nothing runs: the last page has running it and a shortcut off.
to=$root/real
cp "$system32/where.exe" "$root/hooks/spiffa-app.exe"
cp ../src-tauri/windows/English.nsh "$bundled/utils.nsh" "$bundled/FileAssociation.nsh" "$root/hooks/"
for name in LICENSE NOTICE THIRD_PARTY.md; do echo "$name" >"$root/hooks/$name"; done
# a path as Windows has it, for sed to put somewhere
in_sed() { wslpath -w "$1" | sed 's|\\|&&|g'; }
# makes the real installer real-$1.exe of version $2, with the spiffa.exe in the folder $1
real() {
	local at cli out
	at=$(in_sed "$root/hooks") cli=$(in_sed "$root/$1/spiffa.exe") out=$(in_sed "$root")
	tr -d '\r' <"$bundled/installer.nsi" | sed -E \
		-e 's|^!include ".*hooks\.nsh"|!include "hooks.nsh"|' \
		-e 's|^( *)!include ".*English\.nsh"|\1!include "English.nsh"|' \
		-e "s|^(!define PRODUCTNAME) .*|\\1 \"$id\"|; s|^(!define MANUFACTURER) .*|\\1 \"$id maker\"|; s|^(!define BUNDLEID) .*|\\1 \"$id\"|" \
		-e "s|^(!define VERSION) .*|\\1 \"$2\"|; s|^(!define VERSIONWITHBUILD) .*|\\1 \"$2.0\"|; s|^(!define MAINBINARYSRCPATH) .*|\\1 \"$at\\\\spiffa-app.exe\"|" \
		-e "s|^(!define OUTFILE) .*|\\1 \"$out\\\\real-$1.exe\"|" \
		-e "s|(\"/oname=cli.spiffa\.exe\") .*|\\1 \"$cli\"|; s#(\"/oname=(LICENSE|NOTICE|THIRD_PARTY\.md)\") .*#\\1 \"$at\\\\\\2\"#" \
		-e "s|Software\\\\Classes\\\\spiffa|Software\\\\Classes\\\\$id|g" >"$root/hooks/real-$1.nsi"
	! grep -v '^!define COPYRIGHT' "$root/hooks/real-$1.nsi" | grep -E 'Timo Korkalainen|"Spiffa"|com\.timokorkalainen|Classes\\\\spiffa"' || die "the real installer's script still has Spiffa's own names"
	(cd "$root/hooks" && "$makensis" -V1 -DMUI_FINISHPAGE_RUN_NOTCHECKED -DMUI_FINISHPAGE_SHOWREADME_NOTCHECKED "-DRUN_KEY=$key\\Run" "-DRUNONCE_KEY=$key\\RunOnce" \
		"-DWSL_TASK=$none" "-DSCHTASKS=\$SYSDIR\\schtasks.exe" -DCLI_INSTALL=version -DCLI_UNINSTALL=whoami "real-$1.nsi") | tr -d '\r'
	[[ -f $root/real-$1.exe ]] || die "there is no installer of $2"
}
old=${old#spiffa } new=${new#spiffa }
real old "$old"
real new "$new"
silently() { in_test "$root/real-$1.exe" /S /NS "/D=$(wslpath -w "$to")" </dev/null || die "the installer of $1 ended with $?"; }
# clicks through the installer real-$1.exe as its window has it, or with "first" takes the first choice
clicked() {
	in_test powershell.exe -NoProfile -NonInteractive -ExecutionPolicy Bypass -File "$(wslpath -w click-through.ps1)" -Program "$(wslpath -w "$root/real-$1.exe")" -Arguments /NS -Choose "${2:-offered}" \
		</dev/null 2>&1 | tr -d '\r' >"$root/pages" || { cat "$root/pages" >&2; die "the installer of $1 ended otherwise"; }
	! grep '^message:' "$root/pages" || die "the installer of $1 stopped with that message"
}
uninstall_key() { (cd "$system32" && reg.exe query "HKCU\\${keys[3]}" /v DisplayVersion 2>/dev/null) | tr -d '\r' | sed -n 's/.*REG_SZ *//p'; }
# checks that the version $2 runs after an update, and that Spiffa was only stopped for it, and not its tunnel
updated() {
	is "$1" "$(uninstall_key) $(version) $(running)" "$2 spiffa $2 $2"
	[[ $(registry Run) == *"--autostart"* ]] || die "the Run value is gone"
	is "and it uninstalls nothing of Spiffa's" "$(did)" "${3}spiffa version: spiffa start: "
}

: >"$log"
silently old
updated "the real installer installs" "$old" ""
in_test "$to/cli/spiffa.exe" status </dev/null >/dev/null
: >"$log"
clicked new
grep -qxF "offered: Install $id $new" "$root/pages" || { cat "$root/pages" >&2; die "the update does not offer to install over the old version"; }
updated "an update that is clicked through" "$new" "spiffa stop --keep-tunnel: "
: >"$log"
clicked old first
updated "one that removes the other version's files first" "$old" "spiffa stop --keep-tunnel: "
: >"$log"
silently new
updated "a silent update" "$new" "spiffa stop --keep-tunnel: "
: >"$log"
in_test "$to/uninstall.exe" /S "_?=$(wslpath -w "$to")" </dev/null || die "the uninstaller ended with $?"
is "an uninstall for good uninstalls Spiffa" "$(did)" "spiffa stop: spiffa whoami: "
[[ -z $(uninstall_key) && $(registry Run) != *"--autostart"* ]] || die "the uninstaller left its keys"
