package client

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

	"github.com/spiffa/spiffa/internal/api"
	"github.com/spiffa/spiffa/internal/config"
	"github.com/spiffa/spiffa/internal/links"
	"github.com/spiffa/spiffa/internal/proc"
)

// The home's server notes in the home, which its user alone writes in, what
// process it is and on which port: in startFile from its first answer until it
// is ready or ends (NoteStart), and in whereFile while it holds the home
// (NoteWhere). Its settings may say another port by then, and whoever ends it
// has to find it all the same (Where); and what answers on a port may say that
// it is any process, so this alone proves which one the server is (proven).
const (
	whereFile = "server.json"
	startFile = "starting.json"
)

type where struct {
	PID  int `json:"pid"`
	Port int `json:"port"`
}

// NoteStart notes that this process starts as the server of cfg's home, until
// gone is called.
func NoteStart(cfg config.Config) (gone func(), err error) { return note(cfg, startFile) }

// NoteWhere notes that this process is the server of cfg's home, which it
// holds the lock of, until gone is called.
func NoteWhere(cfg config.Config) (gone func(), err error) { return note(cfg, whereFile) }

func note(cfg config.Config, name string) (gone func(), err error) {
	path := filepath.Join(cfg.Home, name)
	data, err := json.Marshal(where{os.Getpid(), cfg.Port})
	if err == nil {
		err = os.MkdirAll(cfg.Home, 0o700)
	}
	if err == nil {
		// a reader that meets half of it goes by the settings
		err = os.WriteFile(path, append(data, '\n'), 0o600)
	}
	if err != nil {
		return func() {}, fmt.Errorf("noting where the server runs: %w", err)
	}
	return func() {
		// another that started since may have put its own there
		if now, ok := noted(cfg.Home, name); ok && now.PID == os.Getpid() {
			_ = os.Remove(path)
		}
	}, nil
}

// noted is what the file name in home notes, not ok for nothing, or for what
// no server noted.
func noted(home, name string) (w where, ok bool) {
	data, err := os.ReadFile(filepath.Join(home, name))
	if err != nil || json.Unmarshal(data, &w) != nil {
		return where{}, false
	}
	return w, ownProcess(w.PID) && w.Port >= 1 && w.Port <= 65535
}

// ownProcess tells whether pid can be a server's that Spiffa names or ends: 0
// and 1 are the system's own, and kill 0 ends all that the shell started.
func ownProcess(pid int) bool { return pid > 1 }

// Pid names the process of the server h followed by after, as "pid 4711, "; ""
// where h names none that can be told.
func Pid(h *api.Health, after string) string {
	if !ownProcess(h.PID) {
		return ""
	}
	return fmt.Sprintf("pid %d%s", h.PID, after)
}

// inBrackets is the process of h as " (pid 4711)", "" for none.
func inBrackets(h *api.Health) string {
	if pid := Pid(h, ""); pid != "" {
		return " (" + pid + ")"
	}
	return ""
}

// Where is cfg with the port of the server that runs for its home, where that
// noted another than the settings name by now; moved tells so. The note counts
// only while what answers there is that server, by its home and its process:
// after a server that was killed, another program may have its port.
func Where(ctx context.Context, cfg config.Config) (at config.Config, moved bool) {
	for _, name := range []string{whereFile, startFile} {
		w, ok := noted(cfg.Home, name)
		if !ok {
			continue
		}
		at = cfg
		at.Port = w.Port
		h, err := New(at).Health(ctx)
		if err == nil && h != nil && h.Version != "" && h.PID == w.PID && h.Home != "" && links.Same(h.Home, cfg.Home) {
			return at, w.Port != cfg.Port
		}
	}
	return cfg, false
}

// proven tells whether pid is this home's server on the client's port: one
// that noted itself so, and that still runs as one.
func (c *Client) proven(pid int) bool {
	for _, name := range []string{whereFile, startFile} {
		if w, ok := noted(c.cfg.Home, name); ok && w == (where{pid, c.cfg.Port}) {
			return proc.HasArgs(pid, "serve")
		}
	}
	return false
}
