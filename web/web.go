// Package web holds the review page the binary serves from memory: the build
// that make page writes into dist/ (index.html and the files it loads), and
// the placeholder served when no build is there.
package web

import "embed"

// Page is dist/ and placeholder.html.
//
//go:embed all:dist placeholder.html
var Page embed.FS
