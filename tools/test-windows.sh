#!/bin/bash
# Runs the Go tests natively on Windows, from WSL:
#   tools/test-windows.sh [--print] [--keep DIR] [go test args ...]        (default: ./...)
#
# It copies this checkout (the files git tracks or would add, and the page that is built) into a folder of its own on
# Windows, installs the page's and the thumbnail tools' npm packages there, and the headless Chromium in Playwright's cache,
# when there is a Node.js, runs go.exe test in it and removes it.
# --keep DIR uses the folder DIR on Windows' drive instead and leaves it there, so that the next run with it is quick.
# --print prints the folder, the variables and the command, and runs nothing.
#
# go.exe, node.exe, git.exe, ffmpeg.exe and ffprobe.exe are those in %USERPROFILE%\.cache\spiffa-wintools (go\bin, node,
# ffmpeg\bin: the official archives, unpacked; WINTOOLS names another folder), else those on the Windows user's PATH;
# GO_EXE names another go.exe. The copies and the caches are in that folder too, when it is there. Nothing is installed.
#
# The tests touch nothing of the Windows user's: their home, profile, app data and temp folders are in the copy, their
# PATH has the folders of those programs and Windows' own alone, and the script refuses to run without a SPIFFA_HOME and a
# SPIFFA_PORT that are not the installed Spiffa's. Every other SPIFFA_ variable goes along, but for one that is a path in
# WSL; the program SPIFFA_SMOKE_BIN names from the root of the checkout, such as dist/spiffa-windows-amd64.exe, is copied
# along (internal/smoketest). Processes the tests left running from the copy are ended.
set -euo pipefail
cd "$(dirname "$0")/.."

die() { echo "test-windows: $*" >&2; exit 2; }

print='' keep=''
while [ $# -gt 0 ]; do
  case $1 in
    --print) print=1; shift ;;
    --keep) [ $# -ge 2 ] || die "--keep needs a folder"; keep=$2; shift 2 ;;
    *) break ;;
  esac
done
[ $# -gt 0 ] || set -- ./...

[ -f web/dist/index.html ] || die "the page is not built, which the tests embed: run make page first"

[ -n "${WSL_DISTRO_NAME:-}" ] || die "this runs in WSL, beside Windows"
[ -n "${SPIFFA_HOME:-}" ] && [ "$(realpath -m "$SPIFFA_HOME")" != "$(realpath -m "$(getent passwd "$(id -u)" | cut -d: -f6)/.spiffa")" ] ||
  die "set SPIFFA_HOME to a scratch folder: the tests never run beside the installed Spiffa's home"
case ${SPIFFA_PORT:-7531} in 7531 | 7532) die "set SPIFFA_PORT to a port other than the installed Spiffa's" ;; esac

windows=$(wslpath -u 'C:\Windows') # where WSL finds Windows' own programs
system32=$windows/System32
# a program of Windows' starts in a folder of Windows'
win() { (cd "$windows" && "$@") | tr -d '\r'; }
value() { win "$system32/cmd.exe" /c "echo %$1%" 2>/dev/null; }
profile=$(value USERPROFILE)
tools=${WINTOOLS:-$(wslpath -u "$profile")/.cache/spiffa-wintools}
[ -d "$tools" ] || tools=''

# the Windows paths of the tools' folders, then the user's own PATH, to find the programs on
search=$(value Path)
if [ -n "$tools" ]; then
  w=$(wslpath -w "$tools")
  search="$w\\go\\bin;$w\\node;$w\\ffmpeg\\bin;$search"
fi
find_exe() { win env "Path=$search" WSLENV=Path/w "$system32/where.exe" "\$Path:$1" 2>/dev/null | head -n 1; }
go=${GO_EXE:-}
[ -z "$go" ] || go=$(wslpath -w "$go")
[ -n "$go" ] || go=$(find_exe go.exe)
[ -n "$go" ] || die "there is no go.exe: unpack Go's Windows archive into $profile\\.cache\\spiffa-wintools\\go, or set GO_EXE"
node=$(find_exe node.exe)

path=''
for exe in "$go" "$node" "$(find_exe git.exe)" "$(find_exe ffmpeg.exe)" "$(find_exe ffprobe.exe)"; do
  dir=${exe%\\*}
  case ";$path;" in *";$dir;"*) continue ;; esac
  [ -z "$exe" ] || path="$path${path:+;}$dir"
done
path="$path;C:\\Windows\\System32;C:\\Windows;C:\\Windows\\System32\\WindowsPowerShell\\v1.0"

if [ -n "$tools" ]; then base=$tools/runs; else base=$(wslpath -u "$(value TEMP)"); fi
if [ -n "$keep" ]; then
  copy=$(realpath -m "$keep")
  case $copy in /mnt/?/?*) ;; *) die "--keep $keep is not on a drive of Windows'" ;; esac
elif [ -n "$print" ]; then
  copy=$base/spiffa-wintest-XXXXXX
else
  mkdir -p "$base"
  copy=$(mktemp -d "$base/spiffa-wintest-XXXXXX")
fi
at=$(wslpath -w "$(dirname "$copy")")\\$(basename "$copy") # the copy's path on Windows, also before there is one

vars=("SPIFFA_HOME=$at\\home" "Path=$path" "USERPROFILE=$at\\profile" "HOMEDRIVE=${at%%\\*}" "HOMEPATH=${at#?:}\\profile"
  "APPDATA=$at\\profile\\AppData\\Roaming" "LOCALAPPDATA=$at\\profile\\AppData\\Local" "TEMP=$at\\tmp" "TMP=$at\\tmp"
  "GOFLAGS=-buildvcs=false")
if [ -n "$tools" ]; then
  vars+=("GOPATH=$w\\gopath" "GOMODCACHE=$w\\gopath\\pkg\\mod" "GOCACHE=$w\\gocache" "npm_config_cache=$w\\npm-cache"
    "PLAYWRIGHT_BROWSERS_PATH=$w\\ms-playwright")
else
  # the user's own, as their defaults follow the profile
  for name in GOPATH GOMODCACHE GOCACHE; do vars+=("$name=$(win "$(wslpath -u "$go")" env $name)"); done
  vars+=("PLAYWRIGHT_BROWSERS_PATH=$(value LOCALAPPDATA)\\ms-playwright")
fi
smoke=${SPIFFA_SMOKE_BIN:-}
case $smoke in
  '' | /*) smoke='' ;;
  *) [ -f "$smoke" ] || die "SPIFFA_SMOKE_BIN $smoke is not there, from the root of the checkout" ;;
esac
while IFS= read -r name; do
  case $name in SPIFFA_HOME) continue ;; esac
  [ "$name" != SPIFFA_SMOKE_BIN ] || [ -z "$smoke" ] || { vars+=("$name=$at\\smoke\\${smoke##*/}"); continue; }
  case ${!name} in /*) echo "test-windows: $name is a path in WSL, so the tests do not get it" >&2; continue ;; esac
  vars+=("$name=${!name}")
done < <(compgen -e SPIFFA_ | sort)
list=''
for v in "${vars[@]}"; do list="$list${list:+:}${v%%=*}/w"; done

# runs a program of Windows' in a folder of the copy with the variables
run() { (cd "$1" && shift && env "${vars[@]}" WSLENV="$list${WSLENV_MORE:-}" "$@"); }

if [ -n "$print" ]; then
  printf 'folder: %s\n' "$at"
  printf '%s\n' "${vars[@]}" "WSLENV=$list"
  printf 'command: %s test -timeout 40m' "$go"; printf ' %q' "$@"; echo
  exit 0
fi

# ends what runs from the copy, so that nothing of it stays: a program is asked after by its path, never by its name
end_leftovers() {
  win env "SPIFFA_WINTEST_COPY=$at\\" WSLENV=SPIFFA_WINTEST_COPY/w "$system32/WindowsPowerShell/v1.0/powershell.exe" -NoProfile -NonInteractive -Command \
    'Get-Process | Where-Object { $_.Path -and $_.Path.StartsWith($env:SPIFFA_WINTEST_COPY, "OrdinalIgnoreCase") } | ForEach-Object { "test-windows: ending $($_.Path), which the tests left running"; Stop-Process -Force -Id $_.Id }' >&2 || true
}
finish() {
  status=$?
  trap - EXIT
  end_leftovers
  if [ -z "$keep" ]; then
    for _ in 1 2 3 4 5; do rm -rf "$copy" 2>/dev/null && break; sleep 1; done
    [ ! -e "$copy" ] || echo "test-windows: $at is still there; remove it" >&2
  fi
  exit $status
}
trap finish EXIT
trap 'exit 130' INT TERM

echo "test-windows: copying the checkout into $at" >&2
checkout=$copy/checkout # beside the tests' own folders, as some tests read all of it
mkdir -p "$checkout"
if [ -n "$keep" ]; then
  # what the last copy had and this checkout has not goes
  git ls-files -z --cached --others --exclude-standard | sort -z > "$copy/files.new"
  [ ! -f "$copy/files" ] || (cd "$checkout" && comm -z -23 ../files ../files.new | xargs -0 -r rm -f --)
  mv "$copy/files.new" "$copy/files"
fi
rm -rf "$copy/home" "$copy/profile" "$copy/tmp" "$copy/smoke" "$checkout/web/dist" "$checkout/page/public/dist"
[ -z "$smoke" ] || { mkdir -p "$copy/smoke" && cp "$smoke" "$copy/smoke/"; }
mkdir -p "$copy/home" "$copy/tmp" "$copy/profile/AppData/Roaming" "$copy/profile/AppData/Local"
{
  git ls-files -z --cached --others --exclude-standard | while IFS= read -r -d '' f; do [ ! -e "$f" ] || printf '%s\0' "$f"; done
  find web/dist page/public/index.html page/public/dist -type f -print0 2>/dev/null
} | tar --null --files-from=- -cf - | tar -C "$checkout" -xf -

# npm ci in a folder of the copy whose packages are missing or older than its lock file
packages() {
  [ ! "$checkout/$1/node_modules/.package-lock.json" -nt "$checkout/$1/package-lock.json" ] || return 1
  echo "test-windows: npm ci in $at\\checkout\\$1" >&2
  run "$checkout/$1" "$system32/cmd.exe" /c 'npm.cmd ci --no-audit --no-fund' >&2
}
if [ -n "$node" ]; then
  packages page || true # esbuild, which bundles a test's render profile
  if packages derive; then
    # the headless Chromium, once for all copies; the browsers of other programs stay
    PLAYWRIGHT_SKIP_BROWSER_GC=1 WSLENV_MORE=:PLAYWRIGHT_SKIP_BROWSER_GC/w run "$checkout/derive" "$(wslpath -u "$node")" 'node_modules\playwright-core\cli.js' install --only-shell chromium >&2
  fi
fi
run "$checkout" "$(wslpath -u "$go")" test -timeout 40m "$@"
