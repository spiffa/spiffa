package service

import (
	"errors"
	"net/http"
	"sync/atomic"

	"github.com/spiffa/spiffa/internal/hub"
	"github.com/spiffa/spiffa/internal/store"
)

// Kind is the kind of a failure, which decides how the HTTP API (its
// status) and MCP (a tool error) answer it.
type Kind int

const (
	// Failed is a failure of the server itself: the caller logs it, and
	// answers with FailedMessage(). The API answers it with 500.
	Failed Kind = iota
	// Invalid is a request that is wrong as it is given (store.ErrInvalid):
	// 400.
	Invalid
	// Unauthorized is a caller who is no one Spiffa knows (ErrUnauthorized):
	// 401.
	Unauthorized
	// Forbidden is an action the caller may not do (ErrForbidden): 403.
	Forbidden
	// NotFound is something that is not there (store.ErrNotFound): 404.
	NotFound
	// Conflict is a clash with what is there (store.ErrConflict): 409.
	Conflict
	// TooLarge is a body or a file over its limit (an *http.MaxBytesError,
	// as OverLimit says which): 413.
	TooLarge
	// Stopping is an action the server cut short as it stops
	// (hub.ErrClosed): 503.
	Stopping
	// TimedOut is work over its own time limit, such as the reads of a
	// publish's files (ErrTimedOut): 504.
	TimedOut
)

// stoppingMessage is the answer to an action the server cut short as it
// stops.
const stoppingMessage = "the Spiffa server is stopping: try again in a moment"

// logPlace is where this process's log goes, as SetLogPlace tells: like the
// log package's output, it is the process's.
var logPlace atomic.Pointer[string]

// SetLogPlace tells where this process's log goes, which the server's
// health names locally, for spiffa status: the journal under spiffa
// install's unit ("journalctl --user -u spiffa"), else the server.log a
// command started the server with; "" for no place.
func SetLogPlace(where string) {
	logPlace.Store(&where)
}

// LogPlace is where this process's log goes, as SetLogPlace told; "" when
// it did not.
func LogPlace() string {
	if where := logPlace.Load(); where != nil {
		return *where
	}
	return ""
}

// FailedMessage is the answer to a failure of the server itself, whose
// error may name files or SQL: the log has it. Every caller gets it, paired
// devices too, so it names no file, not even the log's: spiffa status, run on
// the local machine, shows where the log is (LogPlace).
func FailedMessage() string {
	return "the Spiffa server failed; its log says why (spiffa status shows where)"
}

// refusals are the kinds whose errors carry a message for the caller.
var refusals = []struct {
	err  error
	kind Kind
}{
	{store.ErrInvalid, Invalid},
	{ErrUnauthorized, Unauthorized},
	{ErrForbidden, Forbidden},
	{store.ErrNotFound, NotFound},
	{store.ErrConflict, Conflict},
	{ErrTimedOut, TimedOut},
}

// Failure is the kind of err and the message its caller is shown, which the
// HTTP API and MCP both answer with. A refusal keeps its own message, as
// does a body or a file over its limit; a server that stops says so; any
// other error is a failure of the server itself, whose message may name
// files or SQL: it is answered with FailedMessage(), and the caller logs err.
func Failure(err error) (Kind, string) {
	for _, r := range refusals {
		if errors.Is(err, r.err) {
			return r.kind, err.Error()
		}
	}
	if _, ok := errors.AsType[*http.MaxBytesError](err); ok {
		return TooLarge, err.Error()
	}
	if errors.Is(err, hub.ErrClosed) {
		return Stopping, stoppingMessage
	}
	return Failed, FailedMessage()
}

// OverLimit is the error for a body or a file over its limit, err, with a
// message that says which, such as "the file is over 50 MB".
func OverLimit(msg string, err *http.MaxBytesError) error {
	return kindError{msg, err}
}
