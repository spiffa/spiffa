package client

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"time"
)

// stoppedFile in the home says that the user stopped Spiffa and that nothing
// has started it since: Stop leaves it, for spiffa stop, spiffa uninstall and
// the app's installer alike, and every server that starts takes it away
// (Starts), whoever starts it. The desktop app heeds it while it only runs in
// the tray (spiffa start --app --unless-stopped).
const stoppedFile = "stopped"

// WasStopped tells whether the user stopped the Spiffa in home.
func WasStopped(home string) bool {
	_, err := os.Stat(filepath.Join(home, stoppedFile))
	return err == nil
}

// Starts notes that the Spiffa in home is wanted again, as a server of it
// that began at since starts: a stop of that very server, which came after,
// stays.
func Starts(home string, since time.Time) error {
	path := filepath.Join(home, stoppedFile)
	info, err := os.Stat(path)
	if err == nil && info.ModTime().After(since) {
		return nil
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

// noteStop leaves stoppedFile, before the server is asked to stop: there is no
// moment between, in which the app could take the one that is gone for one
// that crashed. A home that is not there, and the Spiffa server of another home
// on the port, get none. undo takes it back when the stop failed and the
// server runs on.
func (c *Client) noteStop(ctx context.Context) (undo func()) {
	undo = func() {}
	if c.cfg.Port != 0 {
		if _, err := c.Running(ctx); err != nil {
			return undo
		}
	}
	if _, err := os.Stat(c.cfg.Home); err != nil {
		return undo
	}
	path := filepath.Join(c.cfg.Home, stoppedFile)
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		if c.notice != nil {
			c.notice(fmt.Sprintf("that Spiffa was stopped could not be kept, so the Spiffa app may start it again: %v", err))
		}
		return undo
	}
	return func() {
		if h, err := c.Running(ctx); err == nil && h != nil {
			_ = os.Remove(path)
		}
	}
}
