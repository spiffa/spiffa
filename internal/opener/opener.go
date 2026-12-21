// Package opener opens a page in the user's default browser, by the program
// each system has for it.
package opener

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"time"

	"github.com/spiffa/spiffa/internal/hostos"
)

// wait is how long Open waits for the opener to end, to tell its failure.
const wait = 5 * time.Second

// Open opens url in the default browser, on Windows' side in WSL. It tells
// when there is no program to open it with, or that program fails. One that
// still runs after 5 seconds has opened the page, as it may be the browser
// itself, and runs on.
func Open(ctx context.Context, url string) error {
	wsl, system32 := hostos.WSL(), ""
	if wsl || runtime.GOOS == "windows" {
		// without it, command says what is missing, or does without
		system32, _ = hostos.System32()
	}
	name, args, err := command(runtime.GOOS, wsl, exec.LookPath, system32, url)
	if err != nil {
		return err
	}
	return run(ctx, wait, name, args...)
}

// plain is a web address with only the characters that mean nothing to a
// shell in quotes. wslview hands the address to a PowerShell that way, and
// the systems' openers open more than web addresses, so any other is
// refused. Spiffa's own addresses have no others in them.
var plain = regexp.MustCompile(`^https?://[A-Za-z0-9\-._~:/?#\[\]@&=+,;%]+$`)

// command is the program that opens url, and its arguments: Windows' own
// handler of addresses on Windows and in WSL, where wslview, when it is
// installed, does the same; open on macOS; xdg-open on any other system. An
// address that is not plain is refused.
func command(goos string, wsl bool, lookPath func(string) (string, error), system32, url string) (name string, args []string, err error) {
	if !plain.MatchString(url) {
		return "", nil, fmt.Errorf("spiffa opens only plain web addresses, not %q", url)
	}
	const handler = "url.dll,FileProtocolHandler"
	if wsl {
		if _, err := lookPath("wslview"); err == nil {
			return "wslview", []string{url}, nil
		}
		if system32 != "" {
			return system32 + "/rundll32.exe", []string{handler, url}, nil
		}
	}
	switch goos {
	case "windows":
		if system32 == "" {
			return "", nil, errors.New("Windows' System32 folder is not to be found")
		}
		return system32 + `\rundll32.exe`, []string{handler, url}, nil
	case "darwin":
		name = "open"
	default:
		name = "xdg-open"
	}
	if _, err := lookPath(name); err != nil {
		return "", nil, err
	}
	return name, []string{url}, nil
}

// run runs the opener name with args, and waits for its end for at most
// wait. Its output goes nowhere: an opener that runs on would lose it, and
// be stopped by writing to it, once this program has ended.
func run(ctx context.Context, wait time.Duration, name string, args ...string) error {
	cmd := exec.Command(name, args...)
	if err := cmd.Start(); err != nil {
		return err
	}
	ended := make(chan error, 1)
	go func() { ended <- cmd.Wait() }()
	timeout := time.NewTimer(wait)
	defer timeout.Stop()
	select {
	case err := <-ended:
		if err != nil {
			return fmt.Errorf("%s: %w", filepath.Base(name), err)
		}
		return nil
	case <-timeout.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
