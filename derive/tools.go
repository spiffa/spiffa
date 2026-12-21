// Package derivetools holds the Node tools that make Spiffa's derived files
// (thumbnails, models' stats, light copies, pictures of the viewer),
// embedded in the binary: the scripts and pages of this folder, with the
// package.json and package-lock.json that pin their npm packages, which the
// binary does not hold. A binary that runs outside a checkout unpacks them
// into Spiffa's home (layout.Layout.Unpack).
package derivetools

import "embed"

// Files are the tools. testfixtures/, which makes the tests' files, is not
// among them.
//
//go:embed *.mjs *.html package.json package-lock.json
var Files embed.FS
