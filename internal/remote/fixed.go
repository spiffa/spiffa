package remote

import "context"

// Fixed is the remote address in url and direct mode, the host devices
// open as the settings give it (config.Remote.Host), and "" in off mode:
// the server's address source where there is no quick tunnel to follow.
// It never changes, so it reads nothing and has nothing to run.
type Fixed string

// Run returns at once: the address has nothing to follow.
func (f Fixed) Run(context.Context) {}

// Host is the address, "" in off mode.
func (f Fixed) Host() string { return string(f) }

// Known is the address the remote listener's Host check compares with.
func (f Fixed) Known() string { return string(f) }

// Current is the address, as answers that give the remote link give it.
func (f Fixed) Current(context.Context) string { return string(f) }

// Refresh does nothing: there is nothing to read again.
func (f Fixed) Refresh(context.Context) {}
