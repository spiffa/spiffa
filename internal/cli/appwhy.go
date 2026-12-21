package cli

import (
	"bufio"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"

	"github.com/spiffa/spiffa/internal/client"
	"github.com/spiffa/spiffa/internal/config"
	"github.com/spiffa/spiffa/internal/hostos"
	"github.com/spiffa/spiffa/internal/install"
	"github.com/spiffa/spiffa/internal/store"
)

// settingsError is a setting of Spiffa's that does not read.
type settingsError struct{ error }

// explain says why the app's Spiffa, of which cfg is as far as it is known,
// does not run: in a sentence, what to do about it, and as spiffa says it in a
// terminal. What to enter or open is between backquotes.
func (a *appAnswer) explain(err error, cfg config.Config) {
	a.State, a.Said = appFailed, strings.Join(strings.Fields(err.Error()), " ")
	terminal := "a terminal"
	if hostos.WSL() {
		terminal = "a WSL terminal"
	}
	a.Why, a.Do = "Spiffa could not be started.", "In "+terminal+", run `spiffa doctor`: it says what to do."
	if _, ok := errors.AsType[settingsError](err); ok {
		a.Why = "One of Spiffa's settings cannot be read."
		a.Do = "Correct it in `" + filepath.Join(a.Home, config.SettingsFile) + "`, then try again."
		return
	}
	if newer, ok := errors.AsType[store.Newer](err); ok {
		a.Why = "A newer Spiffa has used these reviews, and this one is " + newer.This + "."
		if newer.Made != "" {
			a.Why = fmt.Sprintf("A newer Spiffa, %s, has used these reviews, and this one is %s.", newer.Made, newer.This)
		}
		a.Do = "Install " + newer.Again() + " again, then try again."
		return
	}
	held, ok := errors.AsType[client.PortHeld](err)
	if ended, notStarted := errors.AsType[client.NotStarted](err); notStarted && !ok {
		if held, ok = portTaken(cfg); !ok {
			a.Why = "Spiffa's server ended as it started."
			if last := lastLine(ended.Logs); last != "" {
				a.Said += ", which ends with: " + last
			}
		}
	}
	if !ok {
		return
	}
	other := cfg.Port + 10
	if other > 65535 {
		other = cfg.Port - 10
	}
	set := fmt.Sprintf("write `SPIFFA_PORT=%d` into the file `%s`, ", other, filepath.Join(cfg.Home, config.SettingsFile))
	if _, service := install.ServerService(cfg); service {
		set += "run `spiffa install` in " + terminal + ", "
	}
	set += "then try again."
	if held.Home != "" {
		a.Why = fmt.Sprintf("Another Spiffa, the one of %s, uses port %d.", held.Home, cfg.Port)
		a.Do = "To run both, give this one another port: " + set
		return
	}
	a.Why = fmt.Sprintf("Another program uses port %d, which Spiffa answers on.", cfg.Port)
	a.Do = "End that program, or give Spiffa another port: " + set
}

// portTaken tells whether a program has cfg's port that answers nothing there,
// not even as one that is silent does: the server could not listen on it.
func portTaken(cfg config.Config) (client.PortHeld, bool) {
	ln, err := net.Listen("tcp", cfg.HostPort())
	if err == nil {
		_ = ln.Close()
		return client.PortHeld{}, false
	}
	return client.PortHeld{}, true
}

// lastLine is the last line with words in the file at path, "" where path
// names none, as where a service's log is its manager's.
func lastLine(path string) (last string) {
	file, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer file.Close()
	lines := bufio.NewScanner(file)
	for lines.Scan() {
		if line := strings.TrimSpace(lines.Text()); line != "" {
			last = line
		}
	}
	return last
}
