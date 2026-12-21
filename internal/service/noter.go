package service

import (
	"context"
	"log"
	"sync"
	"time"
)

// noter writes when something was last used, such as a paired device or a
// token, at most once a period (every) per key: not on every request. A
// note is never worth a failed request.
type noter struct {
	every time.Duration
	mu    sync.Mutex
	last  map[string]time.Time // when each key's note last ran
}

// note runs write, which writes the last use of key, unless a note of key
// ran less than a period before now; callers at the same time write once.
// The caller goes on whatever happens: a failed write is logged, unless the
// caller went away (ctx), and is tried again a period later.
func (n *noter) note(ctx context.Context, key string, now time.Time, write func() error) {
	n.mu.Lock()
	due := now.Sub(n.last[key]) >= n.every
	if due {
		if n.last == nil {
			n.last = map[string]time.Time{}
		}
		n.last[key] = now
	}
	n.mu.Unlock()
	if !due {
		return
	}
	if err := write(); err != nil && ctx.Err() == nil {
		log.Print(err)
	}
}
