package cli

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/spiffa/spiffa/internal/api"
	"github.com/spiffa/spiffa/internal/derive/derivetest"
	"github.com/spiffa/spiffa/internal/filelock"
	"github.com/spiffa/spiffa/internal/gittest"
)

// posted is a POST the fake MCP server received.
type posted struct {
	header http.Header
	body   string
	// method is the JSON-RPC method of the body, "" for none
	method string
	id     string
}

// fakeMCP plays Spiffa's /mcp for the bridge's unit tests: it keeps every
// POST, in the order they came, and answers each with answer.
type fakeMCP struct {
	*httptest.Server
	mu    sync.Mutex
	posts []posted
}

// newFakeMCP is a fakeMCP that answers with answer, given the POST.
func newFakeMCP(t *testing.T, answer func(w http.ResponseWriter, r *http.Request, p posted)) *fakeMCP {
	t.Helper()
	f := &fakeMCP{}
	f.Server = httptest.NewServer(f.handler(answer))
	t.Cleanup(f.Close)
	return f
}

// handler keeps a POST and answers it.
func (f *fakeMCP) handler(answer func(w http.ResponseWriter, r *http.Request, p posted)) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		var msg struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
		}
		_ = json.Unmarshal(body, &msg)
		p := posted{header: r.Header.Clone(), body: string(body), method: msg.Method, id: string(msg.ID)}
		f.mu.Lock()
		f.posts = append(f.posts, p)
		f.mu.Unlock()
		answer(w, r, p)
	})
}

// received are the POSTs so far.
func (f *fakeMCP) received() []posted {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.posts)
}

// bridgeTo is a bridge to url, as the agent test-agent with the token tok,
// whose server never needs starting.
func bridgeTo(url string) *bridge {
	return &bridge{
		url:       url + "/mcp",
		token:     "tok",
		agent:     "test-agent",
		tokenPath: "/h/agents/test-agent.token",
		http:      bridgeHTTP(),
		ensure:    func(context.Context) error { return nil },
		stderr:    io.Discard,
	}
}

// bridged is a bridge running on pipes: the test writes its stdin a line
// at a time (send) and reads its stdout a line at a time (next).
type bridged struct {
	t     *testing.T
	in    *io.PipeWriter
	lines chan string
	done  chan error
	once  sync.Once
	err   error
}

// runBridge runs b on pipes until its stdin ends (end), which the test's
// cleanup does too.
func runBridge(t *testing.T, b *bridge) *bridged {
	t.Helper()
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	b.out = outW
	r := &bridged{t: t, in: inW, lines: make(chan string, 1000), done: make(chan error, 1)}
	go func() {
		defer close(r.lines)
		out := bufio.NewReader(outR)
		for {
			line, err := out.ReadString('\n')
			if line != "" {
				r.lines <- line
			}
			if err != nil {
				return
			}
		}
	}()
	go func() {
		err := b.pump(context.Background(), inR)
		outW.Close()
		r.done <- err
	}()
	t.Cleanup(func() {
		if err := r.end(); err != nil {
			t.Error(err)
		}
	})
	return r
}

// send writes line and a newline to the bridge's stdin.
func (r *bridged) send(line string) {
	r.t.Helper()
	if _, err := io.WriteString(r.in, line+"\n"); err != nil {
		r.t.Fatalf("writing %q to the bridge: %v", line, err)
	}
}

// next is the bridge's next line on stdout, without its newline; it fails
// the test after 5 s without one.
func (r *bridged) next() string {
	r.t.Helper()
	select {
	case line, ok := <-r.lines:
		if !ok {
			r.t.Fatal("the bridge's stdout ended")
		}
		if !strings.HasSuffix(line, "\n") {
			r.t.Fatalf("the bridge's stdout ended within a line: %q", line)
		}
		return strings.TrimSuffix(line, "\n")
	case <-time.After(5 * time.Second):
		r.t.Fatal("the bridge wrote no line within 5 s")
	}
	return ""
}

// end closes the bridge's stdin and returns pump's error, an error of its
// own when pump has not returned within a second.
func (r *bridged) end() error {
	r.once.Do(func() {
		r.in.Close()
		select {
		case r.err = <-r.done:
		case <-time.After(time.Second):
			r.err = errors.New("the bridge did not return within 1 s of its stdin's end")
		}
	})
	return r.err
}

// rest are the lines the bridge wrote after the ones next read, once it has
// ended.
func (r *bridged) rest() []string {
	r.t.Helper()
	if err := r.end(); err != nil {
		r.t.Fatal(err)
	}
	var lines []string
	for line := range r.lines {
		lines = append(lines, line)
	}
	return lines
}

// sse writes events, each a list of data lines, as an event stream.
func sse(w http.ResponseWriter, events ...[]string) {
	w.Header().Set("Content-Type", "text/event-stream")
	for i, data := range events {
		fmt.Fprintf(w, "event: message\nid: s_%d\n", i)
		for _, d := range data {
			fmt.Fprintf(w, "data: %s\n", d)
		}
		fmt.Fprint(w, "\n")
		w.(http.Flusher).Flush()
	}
}

// The bridge relays a JSON answer and an event stream's messages, a line
// each, in the order they came; every POST carries the agent's token and
// takes an event stream, and every one after initialize the protocol
// version it answered.
func TestBridgeRelaysJSONAndSSE(t *testing.T) {
	t.Parallel()
	srv := newFakeMCP(t, func(w http.ResponseWriter, r *http.Request, p posted) {
		switch p.method {
		case "initialize":
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprintf(w, "{\n  \"jsonrpc\": \"2.0\",\n  \"id\": %s,\n  \"result\": {\"protocolVersion\": \"2025-06-18\", \"capabilities\": {}}\n}\n", p.id)
		case "tools/call":
			w.Header().Set("Content-Type", "text/event-stream")
			// a comment, and a message over two data lines
			fmt.Fprint(w, ": the stream starts\n\nevent: message\r\ndata: {\"jsonrpc\": \"2.0\",\r\ndata:\"method\": \"notifications/progress\", \"params\": {\"progressToken\": \"p\", \"progress\": 1}}\r\n\r\n")
			w.(http.Flusher).Flush()
			sse(w, []string{`{"jsonrpc": "2.0", "id": ` + p.id + `, "result": {"content": [{"type": "text", "text": "done"}]}}`})
			// a close event has no data, and is no message
			fmt.Fprint(w, "event: close\nretry: 5000\n\n")
		default:
			http.Error(w, "unexpected", http.StatusBadRequest)
		}
	})
	b := runBridge(t, bridgeTo(srv.URL))
	initialize := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"c","version":"1"}}}`
	b.send(initialize)
	got := []string{b.next()}
	call := `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"get_asset","arguments":{},"_meta":{"progressToken":"p"}}}`
	b.send(call)
	got = append(got, b.next(), b.next())
	want := []string{
		`{"jsonrpc":"2.0","id":1,"result":{"protocolVersion":"2025-06-18","capabilities":{}}}`,
		`{"jsonrpc":"2.0","method":"notifications/progress","params":{"progressToken":"p","progress":1}}`,
		`{"jsonrpc":"2.0","id":2,"result":{"content":[{"type":"text","text":"done"}]}}`,
	}
	if !slices.Equal(got, want) {
		t.Errorf("the bridge wrote\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if rest := b.rest(); len(rest) != 0 {
		t.Errorf("the bridge wrote more: %q", rest)
	}

	posts := srv.received()
	if len(posts) != 2 {
		t.Fatalf("the server got %d POSTs, want 2", len(posts))
	}
	for i, p := range posts {
		if p.body != []string{initialize, call}[i] {
			t.Errorf("POST %d's body %q, want the line as it was", i+1, p.body)
		}
		if got := p.header.Get("Authorization"); got != "Bearer tok" {
			t.Errorf("POST %d's Authorization %q", i+1, got)
		}
		if got := p.header.Get("Accept"); !strings.Contains(got, "text/event-stream") || !strings.Contains(got, "application/json") {
			t.Errorf("POST %d's Accept %q", i+1, got)
		}
		if got := p.header.Get("Content-Type"); got != "application/json" {
			t.Errorf("POST %d's Content-Type %q", i+1, got)
		}
	}
	if got := posts[0].header.Values("Mcp-Protocol-Version"); len(got) != 0 {
		t.Errorf("initialize carried Mcp-Protocol-Version %q", got)
	}
	if got := posts[1].header.Get("Mcp-Protocol-Version"); got != "2025-06-18" {
		t.Errorf("the call after initialize carried Mcp-Protocol-Version %q, want 2025-06-18", got)
	}
}

// A notification, such as notifications/initialized, is posted, and
// nothing of its answer reaches stdout; a refusal of it is said on stderr.
func TestBridgePostsNotifications(t *testing.T) {
	t.Parallel()
	srv := newFakeMCP(t, func(w http.ResponseWriter, r *http.Request, p posted) {
		if p.method == "notifications/initialized" {
			w.WriteHeader(http.StatusAccepted)
			return
		}
		http.Error(w, "no such notification", http.StatusBadRequest)
	})
	var stderr syncBuffer
	br := bridgeTo(srv.URL)
	br.stderr = &stderr
	b := runBridge(t, br)
	b.send(`{"jsonrpc":"2.0","method":"notifications/initialized"}`)
	b.send(`{"jsonrpc":"2.0","method":"notifications/unknown"}`)
	if rest := b.rest(); len(rest) != 0 {
		t.Errorf("the bridge wrote %q for notifications", rest)
	}
	if got := len(srv.received()); got != 2 {
		t.Errorf("the server got %d POSTs, want both notifications", got)
	}
	if got := stderr.String(); !strings.Contains(got, "notifications/unknown") || !strings.Contains(got, "no such notification") ||
		strings.Contains(got, "notifications/initialized") {
		t.Errorf("stderr: %q, want the refused notification and its reason only", got)
	}
}

// A client's notifications/cancelled ends the HTTP request that carries
// the call, so the stateless server stops its work; it is not posted, and
// nothing is written for the call.
func TestBridgeCancelEndsTheRequest(t *testing.T) {
	t.Parallel()
	arrived, cancelled := make(chan struct{}), make(chan struct{})
	srv := newFakeMCP(t, func(w http.ResponseWriter, r *http.Request, p posted) {
		if p.id != "7" {
			http.Error(w, "unexpected", http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		w.(http.Flusher).Flush()
		close(arrived)
		<-r.Context().Done()
		close(cancelled)
	})
	b := runBridge(t, bridgeTo(srv.URL))
	b.send(`{"jsonrpc":"2.0","id":7,"method":"tools/call","params":{"name":"wait_for_feedback","arguments":{}}}`)
	select {
	case <-arrived:
	case <-time.After(5 * time.Second):
		t.Fatal("the call did not reach the server")
	}
	b.send(`{"jsonrpc":"2.0","method":"notifications/cancelled","params":{"requestId":7,"reason":"the user stopped it"}}`)
	select {
	case <-cancelled:
	case <-time.After(time.Second):
		t.Fatal("the server's request did not end within 1 s of the cancel")
	}
	for _, line := range b.rest() {
		if strings.Contains(line, `"id":7`) {
			t.Errorf("the bridge answered the cancelled call: %q", line)
		}
	}
	for _, p := range srv.received() {
		if p.method == "notifications/cancelled" {
			t.Errorf("the server got the cancel: %q", p.body)
		}
	}
}

// A line of a megabyte, in a request and in an event of the answer, goes
// through whole, the answer's string byte for byte as it was.
func TestBridgeLongLine(t *testing.T) {
	t.Parallel()
	// escapes, HTML's specials and a letter of two bytes, which a compact
	// keeps as they are
	text := strings.Repeat(`a\n<&>é"\\`, 1<<20/10)
	srv := newFakeMCP(t, func(w http.ResponseWriter, r *http.Request, p posted) {
		sse(w, []string{`{ "jsonrpc": "2.0", "id": 5,`, `  "result": {"content": [{"type": "text", "text": "` + strings.ReplaceAll(text, `"`, `\"`) + `"}]} }`})
	})
	b := runBridge(t, bridgeTo(srv.URL))
	request := `{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"publish_version","arguments":{"content":"` + strings.Repeat("QUJD", 1<<20/4) + `"}}}`
	b.send(request)
	want := `{"jsonrpc":"2.0","id":5,"result":{"content":[{"type":"text","text":"` + strings.ReplaceAll(text, `"`, `\"`) + `"}]}}`
	if got := b.next(); got != want {
		t.Errorf("the answer of %d bytes came out as %d bytes", len(want), len(got))
	}
	if posts := srv.received(); len(posts) != 1 || posts[0].body != request {
		t.Errorf("the request of %d bytes did not reach the server whole", len(request))
	}
}

// What the server refuses, or a request that never reaches it, is answered
// as a JSON-RPC error with the request's id, so the client never waits for
// an answer that does not come; a line that is not JSON gets a parse error.
func TestBridgeErrorsAsJSONRPC(t *testing.T) {
	t.Parallel()
	srv := newFakeMCP(t, func(w http.ResponseWriter, r *http.Request, p posted) {
		switch p.id {
		case "3":
			w.Header().Set("WWW-Authenticate", "Bearer")
			http.Error(w, "invalid token", http.StatusUnauthorized)
		case `"a"`:
			http.Error(w, "the server broke", http.StatusInternalServerError)
		case "4":
			// an event stream that ends without the call's answer
			sse(w, []string{`{"jsonrpc":"2.0","method":"notifications/progress","params":{"progressToken":"p","progress":1}}`})
		case "6":
			// the server's own JSON-RPC error, as it refuses a version
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadRequest)
			fmt.Fprint(w, `{"jsonrpc": "2.0", "id": 6, "error": {"code": -32022, "message": "unsupported", "data": {"supported": ["2025-11-25"]}}}`)
		}
	})
	b := runBridge(t, bridgeTo(srv.URL))
	b.send(`{"jsonrpc":"2.0","id":3,"method":"tools/list"}`)
	type rpcError struct {
		ID    json.RawMessage `json:"id"`
		Error struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	check := func(line, id string, code int, words ...string) {
		t.Helper()
		var e rpcError
		if err := json.Unmarshal([]byte(line), &e); err != nil || string(e.ID) != id || e.Error.Code != code {
			t.Errorf("%q: want an error with id %s and code %d (%v)", line, id, code, err)
		}
		for _, w := range words {
			if !strings.Contains(e.Error.Message, w) {
				t.Errorf("%q does not say %q", e.Error.Message, w)
			}
		}
	}
	line := b.next()
	if !strings.Contains(line, `"id":3`) || !strings.Contains(line, `"code":-32603`) {
		t.Errorf("a 401: %q", line)
	}
	check(line, "3", -32603, "spiffa mcp: ", "test-agent's token in /h/agents/test-agent.token is revoked or unknown; delete that file and spiffa makes a new one")
	b.send(`{"jsonrpc":"2.0","id":"a","method":"tools/list"}`)
	check(b.next(), `"a"`, -32603, "spiffa mcp: ", "500", "the server broke")
	b.send(`{"jsonrpc":"2.0","id":4,"method":"tools/call"}`)
	if got := b.next(); !strings.Contains(got, "notifications/progress") {
		t.Errorf("the progress before the stream ended: %q", got)
	}
	check(b.next(), "4", -32603, "spiffa mcp: ")
	b.send(`{"jsonrpc":"2.0","id":6,"method":"server/discover"}`)
	if got, want := b.next(), `{"jsonrpc":"2.0","id":6,"error":{"code":-32022,"message":"unsupported","data":{"supported":["2025-11-25"]}}}`; got != want {
		t.Errorf("the server's JSON-RPC refusal came out as %q, want it as it was, %q", got, want)
	}
	b.send(`not JSON`)
	check(b.next(), "null", -32700, "spiffa mcp: ")
	if got := len(srv.received()); got != 4 {
		t.Errorf("the server got %d POSTs, want 4: a line that is not JSON is not posted", got)
	}

	// a server that cannot be started
	down := bridgeTo(refusingURL(t))
	var ensured int
	down.ensure = func(context.Context) error {
		ensured++
		return errors.New("the server did not start; see server.log")
	}
	d := runBridge(t, down)
	d.send(`{"jsonrpc":"2.0","id":9,"method":"tools/list"}`)
	check(d.next(), "9", -32603, "spiffa mcp: the server did not start; see server.log")
	if rest := d.rest(); len(rest) != 0 || ensured != 1 {
		t.Errorf("after a start that failed: %q more, %d starts; want none more and one start", rest, ensured)
	}
}

// refusingURL is the address of a port nothing listens on, which refuses
// connections.
func refusingURL(t *testing.T) string {
	t.Helper()
	ln, err := takePort()
	if err != nil {
		t.Fatal(err)
	}
	url := "http://" + ln.Addr().String()
	if err := ln.Close(); err != nil {
		t.Fatal(err)
	}
	return url
}

// A request the server's port refuses starts the server (ensure), once,
// and is posted again.
func TestBridgeStartsTheServer(t *testing.T) {
	t.Parallel()
	url := refusingURL(t)
	f := &fakeMCP{}
	answer := f.handler(func(w http.ResponseWriter, r *http.Request, p posted) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%s,"result":{}}`, p.id)
	})
	var ensured int
	b := bridgeTo(url)
	b.ensure = func(context.Context) error {
		ensured++
		ln, err := net.Listen("tcp", strings.TrimPrefix(url, "http://"))
		if err != nil {
			return err
		}
		f.Server = &httptest.Server{Listener: ln, Config: &http.Server{Handler: answer}}
		f.Start()
		t.Cleanup(f.Close)
		return nil
	}
	r := runBridge(t, b)
	r.send(`{"jsonrpc":"2.0","id":1,"method":"ping"}`)
	if got := r.next(); got != `{"jsonrpc":"2.0","id":1,"result":{}}` {
		t.Errorf("the answer after the start: %q", got)
	}
	r.send(`{"jsonrpc":"2.0","id":2,"method":"ping"}`)
	if got := r.next(); got != `{"jsonrpc":"2.0","id":2,"result":{}}` {
		t.Errorf("the next answer: %q", got)
	}
	if rest := r.rest(); len(rest) != 0 {
		t.Errorf("the bridge wrote more: %q", rest)
	}
	if ensured != 1 {
		t.Errorf("the server was started %d times, want once", ensured)
	}
}

// A call that comes while the server starts is answered once it has: the
// bridge waits as a command does, whoever started it. When that takes longer
// than the agent's client lets a call run, the call fails in words that say
// what goes on and what to do, not with the server's status.
func TestBridgeWaitsForAServerThatStarts(t *testing.T) {
	var starting atomic.Bool
	starting.Store(true)
	f := newFakeMCP(t, func(w http.ResponseWriter, _ *http.Request, p posted) {
		w.Header().Set("Content-Type", "application/json")
		if starting.Load() {
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte(`{"error":"Spiffa is starting"}`))
			return
		}
		fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%s,"result":{}}`, p.id)
	})
	b := bridgeTo(f.URL)
	var waits atomic.Int32
	b.ensure = func(context.Context) error {
		waits.Add(1)
		time.Sleep(100 * time.Millisecond)
		starting.Store(false)
		return nil
	}
	r := runBridge(t, b)
	r.send(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`)
	if got := r.next(); got != `{"jsonrpc":"2.0","id":1,"result":{}}` || waits.Load() != 1 {
		t.Errorf("a call while the server starts is answered with %q after %d waits", got, waits.Load())
	}

	starting.Store(true)
	b = bridgeTo(f.URL)
	b.patience = 200 * time.Millisecond
	b.ensure = func(ctx context.Context) error { <-ctx.Done(); return ctx.Err() }
	r = runBridge(t, b)
	began := time.Now()
	r.send(`{"jsonrpc":"2.0","id":2,"method":"tools/call"}`)
	var m struct {
		ID    int
		Error struct {
			Code    int
			Message string
		}
	}
	if err := json.Unmarshal([]byte(r.next()), &m); err != nil || m.ID != 2 || m.Error.Message != "spiffa mcp: Spiffa is starting, and is not ready yet: try again in a moment" {
		t.Errorf("a call that cannot wait for the start is answered with %+v (%v)", m, err)
	}
	if took := time.Since(began); took > 5*time.Second {
		t.Errorf("after %s", took)
	}
}

// So it is with a Spiffa that really starts, as after an update: a client's
// first calls wait for it.
func TestMCPBridgeWaitsForTheStart(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	cs := e.bridge(t.Context(), "claude-code", "")
	if _, err := cs.ListTools(t.Context(), nil); err != nil {
		t.Fatal(err)
	}
	e.ok("stop")
	letGo, err := filelock.Lock(t.Context(), filepath.Join(e.home, "lock"))
	if err != nil {
		t.Fatal(err)
	}
	defer letGo()
	cmd := e.command("serve")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = cmd.Wait() }()
	defer e.ok("stop")
	derivetest.Eventually(t, "the server to start", func() bool { h := e.startingHealth(); return h != nil && h.Starting })
	go func() {
		time.Sleep(1500 * time.Millisecond)
		letGo()
	}()
	if tools, err := cs.ListTools(t.Context(), nil); err != nil || len(tools.Tools) == 0 {
		t.Errorf("a call while Spiffa starts: %v", err)
	}
}

// A call goes to the server that has the port now, not to the one before it,
// which ends and still holds a connection of an earlier call: there it would
// be lost, as that one ends without an answer.
func TestBridgeCallsTheServerThatIsThere(t *testing.T) {
	serve := func(ln net.Listener, name string, ending *atomic.Bool) *http.Server {
		s := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if ending.Load() {
				panic(http.ErrAbortHandler)
			}
			var m struct{ ID json.RawMessage }
			_ = json.NewDecoder(r.Body).Decode(&m)
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%s,"result":{"server":%q}}`, m.ID, name)
		})}
		go func() { _ = s.Serve(ln) }()
		t.Cleanup(func() { _ = s.Close() })
		return s
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := ln.Addr().String()
	var first, second atomic.Bool
	serve(ln, "first", &first)
	r := runBridge(t, bridgeTo("http://"+address))
	r.send(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`)
	if got := r.next(); !strings.Contains(got, `"first"`) {
		t.Fatalf("the first call: %s", got)
	}
	first.Store(true)
	ln.Close()
	if ln, err = net.Listen("tcp", address); err != nil {
		t.Skip(err) // another program took the port
	}
	serve(ln, "second", &second)
	r.send(`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`)
	if got := r.next(); !strings.Contains(got, `"second"`) {
		t.Errorf("the call after another server took the port is answered with %s", got)
	}
}

// Stdin's end ends the bridge at once: the calls in flight are cancelled,
// and their HTTP requests end.
func TestBridgeEndsWithStdin(t *testing.T) {
	t.Parallel()
	arrived, cancelled := make(chan struct{}), make(chan struct{})
	srv := newFakeMCP(t, func(w http.ResponseWriter, r *http.Request, p posted) {
		close(arrived)
		<-r.Context().Done()
		close(cancelled)
	})
	b := runBridge(t, bridgeTo(srv.URL))
	b.send(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"wait_for_feedback"}}`)
	<-arrived
	start := time.Now()
	if err := b.end(); err != nil {
		t.Fatalf("pump: %v, want nil", err)
	}
	if waited := time.Since(start); waited > time.Second {
		t.Errorf("pump returned %v after stdin ended", waited)
	}
	select {
	case <-cancelled:
	case <-time.After(time.Second):
		t.Error("the call's request did not end with stdin")
	}
	if rest := b.rest(); len(rest) != 0 {
		t.Errorf("the bridge wrote %q for the cancelled call", rest)
	}
}

// syncBuffer is a buffer that goroutines write at once.
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// bridge is an MCP client session through spiffa mcp --agent agent, run
// as a client runs it: a command that it talks to over stdin and stdout, on
// protocol version (the client's newest for ""). What spiffa mcp says on
// stderr is logged when the test fails.
func (e *env) bridge(ctx context.Context, agent, version string) *mcp.ClientSession {
	e.t.Helper()
	cmd := e.command("mcp", "--agent", agent)
	var stderr syncBuffer
	cmd.Stderr = &stderr
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil).Connect(ctx, &mcp.CommandTransport{Command: cmd},
		&mcp.ClientSessionOptions{ProtocolVersion: version})
	if err != nil {
		e.t.Fatalf("connecting through spiffa mcp: %v\n%s", err, stderr.String())
	}
	e.t.Cleanup(func() {
		if err := cs.Close(); err != nil {
			e.t.Errorf("closing the session: %v", err)
		}
		if e.t.Failed() {
			e.t.Logf("spiffa mcp's stderr:\n%s", stderr.String())
		}
	})
	return cs
}

// A client keeps its bridge while Spiffa is updated under it: the old one goes
// on with the new server, also while that starts, and replaces it with none of
// its own version.
func TestAnOldBridgeKeepsTheNewServer(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	cs := e.bridge(t.Context(), "claude-code", "")
	if _, err := cs.ListTools(t.Context(), nil); err != nil {
		t.Fatal(err)
	}
	e.ok("stop")
	newer := e.with()
	newer.version = "2.0.0"
	letGo, err := filelock.Lock(t.Context(), filepath.Join(e.home, "lock"))
	if err != nil {
		t.Fatal(err)
	}
	defer letGo()
	cmd := newer.command("serve")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = cmd.Wait() }()
	defer newer.ok("stop")
	derivetest.Eventually(t, "the new server to start", func() bool { h := e.startingHealth(); return h != nil && h.Starting })
	go func() {
		time.Sleep(time.Second)
		letGo()
	}()
	for _, when := range []string{"while the new server starts", "once it runs"} {
		if tools, err := cs.ListTools(t.Context(), nil); err != nil || len(tools.Tools) == 0 {
			t.Errorf("the old bridge's call %s: %v", when, err)
		}
		if h := e.health(); h == nil || h.Version != "2.0.0" || h.PID != cmd.Process.Pid {
			t.Errorf("after the old bridge's call %s the server is %+v, want the new one's pid %d", when, h, cmd.Process.Pid)
		}
	}
}

// callText calls a tool through cs, which must succeed, and returns its
// text.
func callText(t *testing.T, ctx context.Context, cs *mcp.ClientSession, name string, args map[string]any) string {
	t.Helper()
	res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	var parts []string
	for _, c := range res.Content {
		if tc, ok := c.(*mcp.TextContent); ok {
			parts = append(parts, tc.Text)
		}
	}
	if res.IsError {
		t.Fatalf("%s %v: %s", name, args, strings.Join(parts, "\n"))
	}
	return strings.Join(parts, "\n")
}

// spiffa mcp --agent serves Spiffa's MCP tools over stdio as that agent:
// it makes the agent's token once, in a file only its user reads, and its
// calls act as the agent. The client is on its newest protocol, so it asks
// server/discover first, which the bridge relays the server's refusal of,
// and falls back to initialize.
func TestMCPBridgeAsAgent(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	e := newEnv(t)
	e.dir = gittest.New(t).Dir
	files := e.writeFiles("hero.png")
	e.ok("publish", "char-06", "--kind", "image", "--file", "image="+filepath.Join(files, "hero.png"), "--as", "claude-code")
	var th api.Thread
	e.call(http.MethodPost, "/api/assets/char-06/-/threads", map[string]any{"body": "the hat"}, &th)

	cs := e.bridge(ctx, "test-agent", "")
	tools, err := cs.ListTools(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, tool := range tools.Tools {
		names = append(names, tool.Name)
	}
	for _, want := range []string{"publish_version", "wait_for_feedback"} {
		if !slices.Contains(names, want) {
			t.Errorf("the tools %q have no %s", names, want)
		}
	}
	if got := callText(t, ctx, cs, "reply", map[string]any{"thread": th.ID, "text": "smaller in v2"}); !strings.HasPrefix(got, "Comment ") {
		t.Errorf("reply = %q", got)
	}
	if got := last(threads(e, "char-06")[0]); got.Body != "smaller in v2" || got.Author != "test-agent" || got.AuthorKind != "agent" {
		t.Errorf("the reply is %q by %s (%s), want by test-agent (agent)", got.Body, got.Author, got.AuthorKind)
	}
	path := filepath.Join(e.home, "agents", "test-agent.token")
	if info, err := os.Stat(path); err != nil || runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Errorf("%s: %v %v, want a file of mode 0600", path, info, err)
	}
}

// A wait the client cancels ends on the server too, through the bridge, so
// it takes none of the owner's feedback: the session's next wait gets it,
// even after a wait that went on would have taken it. The bridge starts the
// server itself; the client is on 2025-06-18, as Codex is, so the bridge
// sends the version initialize answered.
func TestMCPBridgeCancelledWaitLeavesFeedback(t *testing.T) {
	t.Parallel()
	ctx, stop := context.WithTimeout(t.Context(), 30*time.Second)
	defer stop()
	e := newEnv(t)
	e.dir = gittest.New(t).Dir
	files := e.writeFiles("hero.png")
	cs := e.bridge(ctx, "test-agent", "2025-06-18")
	// the session starts
	callText(t, ctx, cs, "publish_version", map[string]any{"asset": "char-06", "kind": "image", "project": e.dir, "session": "s",
		"files": []map[string]any{{"path": filepath.Join(files, "hero.png"), "role": "image"}}})

	waiting, cancel := context.WithCancel(ctx)
	ended := make(chan error, 1)
	go func() {
		_, err := cs.CallTool(waiting, &mcp.CallToolParams{Name: "wait_for_feedback", Arguments: map[string]any{"project": e.dir, "session": "s", "timeout_s": 30}})
		ended <- err
	}()
	time.Sleep(500 * time.Millisecond)
	cancel()
	select {
	case err := <-ended:
		if err == nil {
			t.Fatal("the client cancelled the wait, yet it answered")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the cancelled wait did not return")
	}
	// the cancel reaches the server's wait through the bridge
	time.Sleep(300 * time.Millisecond)
	var th api.Thread
	e.call(http.MethodPost, "/api/assets/char-06/-/threads", map[string]any{"body": "the hat"}, &th)
	// a wait still going would take the thread meanwhile, and move the
	// session past it
	time.Sleep(500 * time.Millisecond)
	got := callText(t, ctx, cs, "wait_for_feedback", map[string]any{"project": e.dir, "session": "s", "timeout_s": 10})
	if !strings.Contains(got, th.ID) {
		t.Errorf("the next wait = %q, want the owner's thread %s", got, th.ID)
	}
}

// spiffa mcp needs the agent whose token its calls carry.
func TestMCPBridgeNeedsAnAgent(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	if got := e.fails("mcp"); got != "spiffa: spiffa mcp needs --agent NAME: the agent whose token its calls carry\n" {
		t.Errorf("spiffa mcp without an agent: %q", got)
	}
}
