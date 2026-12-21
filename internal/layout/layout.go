// Package layout tells where the parts of a running Spiffa are: in the
// checkout its binary was built in, or, for a binary anywhere else, in
// Spiffa's home, where the tools the binary holds are unpacked (Unpack).
package layout

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/spiffa/spiffa/internal/links"
)

// Layout is where the parts of a Spiffa are.
type Layout struct {
	// Exe is the program, as os.Executable gives it.
	Exe string
	// Checkout is the checkout the program was built in; "" for a program
	// that runs from anywhere else.
	Checkout string
	// DeriveDir holds the tools of derived files and their node_modules:
	// the folder SPIFFA_DERIVE names, else the checkout's derive/, else
	// ToolsHome/derive.
	DeriveDir string
	// ToolsHome is the folder in Spiffa's home that the tools are unpacked
	// into.
	ToolsHome string
}

// Resolve is the layout of the program exe for the Spiffa whose home is home,
// with its settings read through getenv. The program is a checkout's when
// it, or what links to it lead to, is in a dist/ beside the checkout's
// go.mod and derive/.
func Resolve(home, exe string, getenv func(string) string) (Layout, error) {
	l := Layout{Exe: exe, ToolsHome: filepath.Join(home, "tools")}
	derive := getenv("SPIFFA_DERIVE")
	switch real, err := links.Resolve(exe); {
	case err == nil:
		l.Checkout = checkoutOf(real)
	case derive == "":
		return Layout{}, fmt.Errorf("finding Spiffa's executable for the thumbnail tools (set SPIFFA_DERIVE): %w", err)
	}
	switch {
	case derive != "":
		var err error
		if l.DeriveDir, err = filepath.Abs(derive); err != nil {
			return Layout{}, fmt.Errorf("resolving SPIFFA_DERIVE %s: %w", derive, err)
		}
	case l.Checkout != "":
		l.DeriveDir = filepath.Join(l.Checkout, "derive")
	default:
		l.DeriveDir = filepath.Join(l.ToolsHome, "derive")
	}
	return l, nil
}

// checkoutOf is the checkout whose dist/ the program exe is in, or "".
func checkoutOf(exe string) string {
	dist := filepath.Dir(exe)
	if filepath.Base(dist) != "dist" {
		return ""
	}
	checkout := filepath.Dir(dist)
	for _, file := range []string{"go.mod", filepath.Join("derive", "package.json")} {
		if info, err := os.Stat(filepath.Join(checkout, file)); err != nil || !info.Mode().IsRegular() {
			return ""
		}
	}
	return checkout
}
