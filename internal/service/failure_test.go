package service_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/spiffa/spiffa/internal/hub"
	"github.com/spiffa/spiffa/internal/service"
)

// zeros reads as an endless run of zero bytes.
type zeros struct{}

func (zeros) Read(p []byte) (int, error) {
	clear(p)
	return len(p), nil
}

// Every failure has a kind and a message for its caller, which the HTTP API
// and MCP both answer with: a refusal keeps its own message; a body or a
// file over its limit says which limit; a stopping server says so; and a
// failure of the server itself, whose error may name files or SQL, says
// only to read the log.
func TestFailuresHaveAKindAndAPublicMessage(t *testing.T) {
	svc, _ := newService(t)
	ctx := t.Context()
	publishImage(t, svc, "char-06", "")
	failure := func(_ any, err error) error { return err }
	for name, c := range map[string]struct {
		err  error
		kind service.Kind
		msg  string
	}{
		"an unknown token":      {failure(svc.LocalCaller(ctx, "nope")), service.Unauthorized, "unknown token"},
		"an agent allows":       {failure(svc.Allow(ctx, agent, "nope")), service.Forbidden, "only the owner can decide requests"},
		"a slug of a kind":      {failure(svc.EnsureAsset(ctx, agent, service.AssetInput{Slug: "char-06", Kind: "model"})), service.Conflict, "that slug is taken by an image asset"},
		"an unknown asset":      {failure(svc.GetAsset(ctx, "", "nope")), service.NotFound, "no asset nope"},
		"a bad kind":            {failure(svc.EnsureAsset(ctx, agent, service.AssetInput{Slug: "char-07", Kind: "film"})), service.Invalid, `kind "film": give one of code, text, image, model, scene, video, audio`},
		"a file over 50 MB":     {failure(svc.Upload(ctx, owner, io.LimitReader(zeros{}, service.MaxUpload+1), "big.png")), service.TooLarge, "the file is over 50 MB"},
		"a body over 2 MB":      {service.OverLimit("body too large", &http.MaxBytesError{Limit: 2 << 20}), service.TooLarge, "body too large"},
		"the server stops":      {fmt.Errorf("waiting for feedback: %w", hub.ErrClosed), service.Stopping, "the Spiffa server is stopping: try again in a moment"},
		"a read over its bound": {fmt.Errorf("publishing: %w", fmt.Errorf("reading /mnt/c/x.mp4 took too long: %w", service.ErrTimedOut)), service.TimedOut, "publishing: reading /mnt/c/x.mp4 took too long: timed out"},
		"the database fails":    {fmt.Errorf("reading /home/u/.spiffa/spiffa.db: %w", errors.New("disk I/O error")), service.Failed, service.FailedMessage()},
		"a request cut short":   {fmt.Errorf("SELECT 1: %w", io.ErrUnexpectedEOF), service.Failed, service.FailedMessage()},
		"a caller who went on":  {context.Canceled, service.Failed, service.FailedMessage()},
	} {
		kind, msg := service.Failure(c.err)
		if kind != c.kind || msg != c.msg {
			t.Errorf("%s (%v): %v %q, want %v %q", name, c.err, kind, msg, c.kind, c.msg)
		}
		if kind == service.Failed && (strings.Contains(msg, "/") || strings.Contains(msg, "SELECT")) {
			t.Errorf("%s: the message %q names a file or SQL", name, msg)
		}
	}
}

// A failure of the server itself says that its log says why and that spiffa
// status shows where it is, wherever it is: every caller is answered with
// it, paired devices too, so it names no file, as no public message does.
func TestFailedMessageNamesNoFile(t *testing.T) {
	t.Cleanup(func() { service.SetLogPlace("") })
	for _, where := range []string{"", "journalctl --user -u spiffa", "/home/u/.spiffa/server.log"} {
		service.SetLogPlace(where)
		if got, want := service.FailedMessage(), "the Spiffa server failed; its log says why (spiffa status shows where)"; got != want {
			t.Errorf("with the log at %q: FailedMessage = %q, want %q", where, got, want)
		}
		if _, msg := service.Failure(errors.New("disk I/O error")); msg != service.FailedMessage() {
			t.Errorf("Failure's message %q, want %q", msg, service.FailedMessage())
		}
	}
}
