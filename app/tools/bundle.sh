#!/usr/bin/env bash
# bundle.sh builds the desktop app's release bundle of the system it runs on, for
# the release workflow. Run it from app/ or anywhere, on that system (on Windows
# in Git's bash).
#
#   bundle.sh windows [--with-cli DIR]
#       the NSIS installer; with DIR, which has the Windows spiffa.exe at its
#       root, it carries the spiffa command
#   bundle.sh macos --with-cli DIR [--unsigned]
#       the universal .dmg, signed and notarised, of an app that carries the
#       spiffa command: DIR has spiffa-darwin-amd64 and spiffa-darwin-arm64.
#       --unsigned signs ad hoc, for a try, never for a release
#   bundle.sh macos --check-inputs
#       only tells which of the six APPLE_* inputs are missing
#
# SPIFFA_VERSION is the version, else the Makefile's VERSION. It runs the tests
# and clippy first, and ends with "artefact: <path>".
#
# The signing inputs, which the docs explain (docs/desktop-app-build.md):
# APPLE_CERTIFICATE, APPLE_CERTIFICATE_PASSWORD, APPLE_SIGNING_IDENTITY,
# APPLE_API_ISSUER, APPLE_API_KEY and APPLE_API_PRIVATE_KEY.
set -euo pipefail
cd "$(dirname "$0")/.."

usage() { echo "usage: bundle.sh windows [--with-cli DIR] | macos --with-cli DIR [--unsigned] | macos --check-inputs" >&2; exit 2; }
die() { echo "bundle.sh: $*" >&2; exit 1; }

system=${1:-}
[[ $system == windows || $system == macos ]] || usage
shift
cli='' unsigned='' check=''
while (($#)); do
	case $1 in
	--with-cli) (($# >= 2)) || usage; cli=$2; shift 2 ;;
	--unsigned) [[ $system == macos ]] || usage; unsigned=1; shift ;;
	--check-inputs) [[ $system == macos ]] || usage; check=1; shift ;;
	*) usage ;;
	esac
done

inputs=(APPLE_CERTIFICATE APPLE_CERTIFICATE_PASSWORD APPLE_SIGNING_IDENTITY APPLE_API_ISSUER APPLE_API_KEY APPLE_API_PRIVATE_KEY)
if [[ $system == macos && -z $unsigned ]]; then
	missing=()
	for name in "${inputs[@]}"; do [[ -n ${!name:-} ]] || missing+=("$name"); done
	if ((${#missing[@]})); then
		echo "bundle.sh macos needs: ${missing[*]}" >&2
		exit 2
	fi
fi
[[ -z $check ]] || exit 0
if [[ $system == macos && -z $cli ]]; then
	echo "bundle.sh macos needs --with-cli <dir>" >&2
	exit 2
fi
[[ -z $cli ]] || cli=$(cd "$cli" && pwd) || die "there is no folder $cli"

version=${SPIFFA_VERSION:-$(sed -n 's/^VERSION *?= *//p' ../Makefile)}
[[ $version =~ ^[0-9]+\.[0-9]+\.[0-9]+ ]] || die "no version: \"$version\""
pin=$(sed -n '/^\[workspace\.metadata\.tauri-cli\]/,/^\[/s/^version = "\(.*\)"$/\1/p' Cargo.toml)
have=$(cargo tauri --version | tr -d '\r')
[[ $have == "tauri-cli $pin" ]] || die "cargo tauri --version is \"$have\", want tauri-cli $pin: cargo install tauri-cli --version $pin --locked"
[[ ! -e src-tauri/capabilities ]] || die "src-tauri/capabilities must not exist: the app has no IPC"
target=${CARGO_TARGET_DIR:-$PWD/target}

# is_version PROGRAM: the command is of this version
is_version() {
	local said
	said=$("$1" version | tr -d '\r')
	[[ $said == "spiffa $version" ]] || die "$1 version says \"$said\", want \"spiffa $version\""
}

checks() {
	cargo test --locked --workspace
	cargo clippy --locked --workspace -- -D warnings
}

windows() {
	local with=()
	if [[ -n $cli ]]; then
		bash tools/stage-cli.sh "$cli" >/dev/null
		is_version src-tauri/cli/spiffa.exe
		with=(--config src-tauri/tauri.with-cli.conf.json)
	fi
	checks
	cargo tauri build --config "{\"version\":\"$version\"}" ${with[@]+"${with[@]}"} -- --locked
	artefact "$target/release/bundle/nsis/Spiffa_${version}_x64-setup.exe"
}

macos() {
	# Tauri takes the command of each architecture by its target's name, and
	# of a universal app by a name of its own. Downloads lose the mode.
	local to=src-tauri/binaries thin
	rm -rf "$to"
	mkdir -p "$to"
	for thin in amd64:x86_64 arm64:aarch64; do
		[[ -f $cli/spiffa-darwin-${thin%:*} ]] || die "there is no spiffa-darwin-${thin%:*} in $cli"
		cp "$cli/spiffa-darwin-${thin%:*}" "$to/spiffa-${thin#*:}-apple-darwin"
	done
	lipo -create "$to/spiffa-x86_64-apple-darwin" "$to/spiffa-aarch64-apple-darwin" -output "$to/spiffa-universal-apple-darwin"
	chmod 755 "$to"/*
	universal "$to/spiffa-universal-apple-darwin"
	is_version "$to/spiffa-universal-apple-darwin"

	if [[ -n $unsigned ]]; then
		unset "${inputs[@]}"
		export APPLE_SIGNING_IDENTITY=-
	else
		# Tauri and notarytool read the key from a file of this name
		keys=$(mktemp -d)
		trap 'rm -rf "$keys"' EXIT
		export APPLE_API_KEY_PATH=$keys/AuthKey_$APPLE_API_KEY.p8
		(umask 077 && printf '%s' "$APPLE_API_PRIVATE_KEY" | base64 --decode >"$APPLE_API_KEY_PATH")
	fi
	checks
	cargo tauri build --target universal-apple-darwin --config "{\"version\":\"$version\"}" --config src-tauri/tauri.macos-cli.conf.json -- --locked

	local bundle=$target/universal-apple-darwin/release/bundle
	local app=$bundle/macos/Spiffa.app dmg=$bundle/dmg/Spiffa_${version}_universal.dmg
	[[ -d $app && -f $dmg ]] || die "the build made no $app or no $dmg"
	universal "$app/Contents/MacOS/spiffa-app"
	universal "$app/Contents/MacOS/spiffa"
	codesign --verify --deep --strict --verbose=2 "$app"
	codesign --verify --strict --verbose=2 "$app/Contents/MacOS/spiffa"
	if [[ -z $unsigned ]]; then
		# Tauri notarises the app, and only signs the .dmg
		xcrun notarytool submit "$dmg" --key "$APPLE_API_KEY_PATH" --key-id "$APPLE_API_KEY" --issuer "$APPLE_API_ISSUER" --wait
		xcrun stapler staple "$dmg"
		spctl -a -t exec -vv "$app"
		spctl -a -t open --context context:primary-signature -vv "$dmg"
		xcrun stapler validate "$dmg"
	fi
	artefact "$dmg"
}

# universal FILE: the program runs on both kinds of Mac
universal() {
	local has
	has=" $(lipo -archs "$1") "
	[[ $has == *" x86_64 "* && $has == *" arm64 "* ]] || die "$1 is for$has"
}

artefact() {
	[[ -f $1 ]] || die "the build made no $1"
	echo "artefact: $1"
}

"$system"
