package remote

import (
	"strings"
	"testing"

	"github.com/spiffa/spiffa/internal/config"
)

// Take takes the remote listener's address, none when remote access is off,
// and says why it could not without the address, which the caller names.
func TestTake(t *testing.T) {
	if l, err := Take(config.Config{Remote: config.Remote{Mode: config.RemoteOff}}); l != nil || err != nil {
		t.Fatalf("off: Take = %v, %v; want no listener and no error", l, err)
	}
	l, err := Take(config.Config{Remote: config.Remote{Mode: config.RemoteQuickTunnel, Listen: "127.0.0.1:0"}})
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	held := l.Addr().String()
	again, err := Take(config.Config{Remote: config.Remote{Mode: config.RemoteDirect, Listen: held}})
	if again != nil || err == nil || strings.Contains(err.Error(), held) || strings.HasPrefix(err.Error(), "listen") {
		t.Fatalf("a held address: Take = %v, %v; want only why it failed", again, err)
	}
	if l, err := Take(config.Config{Remote: config.Remote{Mode: config.RemoteURL}}); l != nil || err == nil {
		t.Fatalf("no address: Take = %v, %v; want an error, never every address", l, err)
	}
}
