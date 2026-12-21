// Package cloudflared brings Cloudflare's cloudflared, the program behind a
// quick tunnel, for a user who has none: one version, pinned here with the
// hashes of its files, downloaded from Cloudflare's releases into Spiffa's
// home and checked before anything can run it.
package cloudflared

import "maps"

// Version is the release of cloudflared that Spiffa downloads. Cloudflare
// supports a release for one year, so it must move at least that often:
// make cloudflared-pin tells when a newer one is out.
//
// To move it, write the new release's files into assets and run
// make cloudflared-pin DOWNLOAD=1, which compares them with what GitHub and
// the release notes say, then downloads each one and hashes it.
const Version = "2026.12.2"

// Releases is where Cloudflare publishes cloudflared.
const Releases = "https://github.com/cloudflare/cloudflared/releases"

// Asset is a file of the release.
type Asset struct {
	Name string // as the release names it
	File        // what is downloaded
	// Program is the program in an archive; nil when the file is itself the
	// program. The release notes give the SHA-256 of an archive's program,
	// GitHub the archive's own.
	Program *File
}

// File is what a file must be, to the byte.
type File struct {
	Size   int64
	SHA256 string // in lower-case hexadecimal
}

// Assets are the release's files by the target they are for, as GOOS/GOARCH:
// every one that Spiffa is built for.
func Assets() map[string]Asset { return maps.Clone(assets) }

var assets = map[string]Asset{
	"linux/amd64": {
		Name: "cloudflared-linux-amd64",
		File: File{40733367, "758796d8fdea3c095a6899865e50a7a80b99d12d63a6e0e881ac14dcb1da51c2"},
	},
	"linux/arm64": {
		Name: "cloudflared-linux-arm64",
		File: File{38129246, "4dcab96c353485a9b7f3919c2762f2875560553469460c821a696b6f16e2d947"},
	},
	"windows/amd64": {
		Name: "cloudflared-windows-amd64.exe",
		File: File{56006800, "6957105acaf646bd45a85f651057bde93738a7124dc41d6324f8abfe530a7264"},
	},
	"darwin/amd64": {
		Name:    "cloudflared-darwin-amd64.tgz",
		File:    File{22082726, "f64432dc7b116f78f70853900cc2bb2fd8bc2d9b38acd704b23dcdce2cacfa97"},
		Program: &File{42939504, "9baf2bba0c2d8e7cf4e78e7a452cd69a045d4c02d4b46e2267d2bb8e5230bbe7"},
	},
	"darwin/arm64": {
		Name:    "cloudflared-darwin-arm64.tgz",
		File:    File{20120113, "9a01239dc2fbdb1af4b7ea7230db612069ae2e6a2ca4466ee70e18b04b7156e3"},
		Program: &File{39933952, "fc141a98e7ea45a691b9c5b72fde614b1e5f17bf4ae3e499084a8da6d6595082"},
	},
}
