#!/usr/bin/env bash
# stage-cli.sh <dir>: puts the files of <dir>, which has the Windows spiffa.exe
# at its root, into src-tauri/cli/, in place of what is there, for a Windows
# installer that carries the command (tauri.with-cli.conf.json). It prints how
# many files that were. Run it from app/ or anywhere.
set -euo pipefail

src=${1:?usage: stage-cli.sh <dir>}
to=$(cd "$(dirname "$0")/.." && pwd)/src-tauri/cli
if [[ ! -f $src/spiffa.exe ]]; then
	echo "spiffa.exe is not at the root of $src" >&2
	exit 1
fi
rm -rf "$to"
mkdir -p "$to"
cp -R "$src/." "$to/"
find "$to" -type f | wc -l | tr -d ' '
