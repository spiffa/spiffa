package client

import "time"

// SetStartWait makes a server's longest start d until restore.
func SetStartWait(d time.Duration) (restore func()) {
	old := startWait
	startWait = d
	return func() { startWait = old }
}

// SetEndWait makes the time that a server which starts has to end d until
// restore.
func SetEndWait(d time.Duration) (restore func()) {
	old := endWait
	endWait = d
	return func() { endWait = old }
}
