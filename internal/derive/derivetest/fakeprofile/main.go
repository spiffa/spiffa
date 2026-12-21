// Command fakeprofile writes the fake render profile folder of Spiffa's Go
// tests (derivetest.WriteFakeProfile, its source "A") into a folder, so
// the page's smoke tests register the same folder:
//
//	go run ./internal/derive/derivetest/fakeprofile DIR
package main

import (
	"fmt"
	"os"

	"github.com/spiffa/spiffa/internal/derive/derivetest"
)

func main() {
	if len(os.Args) != 2 {
		fmt.Fprintln(os.Stderr, "usage: fakeprofile DIR")
		os.Exit(2)
	}
	if err := derivetest.WriteFakeFolder(os.Args[1], "A"); err != nil {
		fmt.Fprintln(os.Stderr, "fakeprofile:", err)
		os.Exit(1)
	}
}
