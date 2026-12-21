package mcp

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/spiffa/spiffa/internal/hub"
	"github.com/spiffa/spiffa/internal/logtest"
	"github.com/spiffa/spiffa/internal/service"
	"github.com/spiffa/spiffa/internal/store"
)

// A tool fails with the message the HTTP API answers the same error with
// (service.Failure), and only a failure of the server itself is logged, as
// the API logs it; a tool's own refusal keeps its message. A call whose
// client went away logs nothing.
func TestToolErrorsAreTheAPIs(t *testing.T) {
	logged := logtest.Capture(t)
	for name, c := range map[string]struct {
		err  error
		logs bool
	}{
		"a refusal":           {fmt.Errorf("x: %w", store.ErrInvalid), false},
		"nothing there":       {fmt.Errorf("x: %w", store.ErrNotFound), false},
		"a clash":             {fmt.Errorf("x: %w", store.ErrConflict), false},
		"not the owner":       {fmt.Errorf("x: %w", service.ErrForbidden), false},
		"no one Spiffa knows": {fmt.Errorf("x: %w", service.ErrUnauthorized), false},
		"a body over 2 MB":    {service.OverLimit("body too large", &http.MaxBytesError{Limit: 2 << 20}), false},
		"the server stops":    {fmt.Errorf("waiting for feedback: %w", hub.ErrClosed), false},
		"the database fails":  {fmt.Errorf("reading /home/u/.spiffa/spiffa.db: %w", errors.New("disk I/O error")), true},
	} {
		before := logged.String()
		_, want := service.Failure(c.err)
		if got := safe(t.Context(), "a_tool", c.err); got == nil || got.Error() != want {
			t.Errorf("%s: %v, want %q", name, got, want)
		}
		if line := strings.TrimPrefix(logged.String(), before); (line != "") != c.logs {
			t.Errorf("%s: logged %q", name, line)
		}
	}
	if !strings.Contains(logged.String(), "MCP a_tool: reading /home/u/.spiffa/spiffa.db: disk I/O error") {
		t.Errorf("the failure is not logged with its tool: %q", logged)
	}
	if got := safe(t.Context(), "a_tool", refusef("status %q: give open, resolved or all", "x")); got.Error() != `status "x": give open, resolved or all` {
		t.Errorf("a tool's own refusal: %v", got)
	}

	gone, cancel := context.WithCancel(t.Context())
	cancel()
	before := logged.String()
	if got := safe(gone, "a_tool", context.Canceled); got.Error() != service.FailedMessage() || logged.String() != before {
		t.Errorf("a call whose client went away: %v, logged %q", got, strings.TrimPrefix(logged.String(), before))
	}
}
