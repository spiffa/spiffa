// Command spiffa is a local review suite for what AI agents make: 3D models,
// pictures, text, video, sound, scenes and code, as numbered versions with
// notes on spots of them and verdicts. The one binary is both the command and
// the local server it talks to.
package main

import (
	"os"

	derivetools "github.com/spiffa/spiffa/derive"
	"github.com/spiffa/spiffa/internal/cli"
	"github.com/spiffa/spiffa/web"
)

// version is set at build time with -ldflags "-X main.version=...".
var version = "dev"

func main() {
	p := cli.Program{Version: version, Page: web.Page, Tools: derivetools.Files}
	os.Exit(p.Run(os.Args[1:], os.Stdout, os.Stderr))
}
