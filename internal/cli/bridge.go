package cli

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"mime"
	"net"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/spiffa/spiffa/internal/agents"
	"github.com/spiffa/spiffa/internal/api"
	"github.com/spiffa/spiffa/internal/server"
	"github.com/spiffa/spiffa/internal/store"
)

// errMCPNeedsAgent is spiffa mcp's when no agent is named or detected.
var errMCPNeedsAgent = errors.New("spiffa mcp needs --agent NAME: the agent whose token its calls carry")

// JSON-RPC's error codes the bridge answers with.
const (
	rpcParseError     = -32700
	rpcInvalidRequest = -32600
	rpcInternalError  = -32603
)

// notifyTimeout bounds the POST of a notification, or of a response to the
// server, which no call waits for: one still going when stdin ends holds
// the bridge's end for this long at most.
const notifyTimeout = 10 * time.Second

// mcpBridge is spiffa mcp [--agent NAME]: Spiffa's MCP tools over stdio,
// for clients that start a command, as the agent NAME, else the one the
// command runs as. Its calls go to the local server's /mcp with the agent's
// token, read from its file, so no client's config holds a token. Only a new
// token needs the server, which it starts.
func (c *command) mcpBridge(ctx context.Context) error {
	if len(c.opts.args) > 0 {
		return errors.New("usage: spiffa mcp [--agent NAME]")
	}
	agent, named := c.value("agent")
	if !named {
		agent = c.agent
	}
	if agent == "" {
		return errMCPNeedsAgent
	}
	if err := store.CheckAgent(agent); err != nil {
		return err
	}
	if _, err := os.Stat(c.tokenPath(agent)); errors.Is(err, fs.ErrNotExist) {
		if err := c.client.Ensure(ctx); err != nil {
			return err
		}
	}
	token, err := c.agentToken(ctx, agent)
	if err != nil {
		return err
	}
	// requests refused at once start the server one at a time: the first
	// starts it, and the others find it running
	starting := make(chan struct{}, 1)
	b := &bridge{
		url:       c.cfg.URL() + "/mcp",
		token:     token,
		agent:     agent,
		tokenPath: c.tokenPath(agent),
		http:      bridgeHTTP(),
		ensure: func(ctx context.Context) error {
			select {
			case starting <- struct{}{}:
			case <-ctx.Done():
				return ctx.Err()
			}
			defer func() { <-starting }()
			// the bridge runs on while Spiffa is updated: the new server, which
			// speaks the same protocol, is not its to replace
			return c.client.EnsureAny(ctx)
		},
		patience: agents.WaitLimit(agent),
		out:      c.stdout,
		stderr:   c.stderr,
	}
	return b.pump(ctx, c.stdin)
}

// bridgeHTTP posts the bridge's messages, each over a connection of its own. One
// kept from an earlier call may lead to the server before the one that has the
// port now: while that one ends, it takes the call and goes without an answer.
func bridgeHTTP() *http.Client {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil // the server is on this machine
	transport.DisableKeepAlives = true
	return &http.Client{Transport: transport}
}

// bridge pumps JSON-RPC between a client's stdio and the local server's
// stateless streamable HTTP: each line of stdin is a message it POSTs, and
// each message of an answer, JSON or an event stream, a line it writes to
// out. It is a raw pump, not a go-sdk transport, so that a call the client
// cancels ends the HTTP request that carries it, which is what ends a call
// on a stateless server (mcp.withRequest).
type bridge struct {
	url   string // cfg.URL()+"/mcp"
	token string
	// agent and tokenPath are the agent whose token the bridge sends, and
	// its file, which a refusal of the token names
	agent, tokenPath string
	http             *http.Client                  // no Timeout: a wait lasts up to an hour
	ensure           func(context.Context) error   // starts the server, and waits until it has started
	patience         time.Duration                 // how long a call waits for that: as long as the agent's client lets one run
	out              io.Writer                     // one JSON-RPC message a line
	stderr           io.Writer                     // what goes wrong, which is no message
	mu               sync.Mutex                    // guards out, stderr, version and inflight
	version          string                        // initialize's result.protocolVersion, sent as Mcp-Protocol-Version
	inflight         map[string]context.CancelFunc // by the request's id, as compact JSON (idKey)
}

// message is what the bridge reads of a JSON-RPC message.
type message struct {
	ID     json.RawMessage `json:"id"`
	Method string          `json:"method"`
	Params json.RawMessage `json:"params"`
	Result json.RawMessage `json:"result"`
	Error  json.RawMessage `json:"error"`
}

// request tells whether m is a request: it has an id and a method.
func (m message) request() bool {
	return m.Method != "" && len(m.ID) > 0 && string(m.ID) != "null"
}

// answers tells whether m is the answer to the call id, a result or an
// error.
func (m message) answers(id json.RawMessage) bool {
	return m.Method == "" && len(m.ID) > 0 && idKey(m.ID) == string(id)
}

// idKey is a JSON-RPC id as compact JSON, which names a call in inflight:
// 7 and "7" are two calls.
func idKey(id json.RawMessage) string {
	var buf bytes.Buffer
	if json.Compact(&buf, id) != nil {
		return string(id)
	}
	return buf.String()
}

// pump runs until stdin ends, or ctx does: it then cancels the calls in
// flight, waits for every POST it made to end, and returns nil, or an error
// reading stdin. A line has no length limit, as a message with pictures can
// be megabytes.
func (b *bridge) pump(ctx context.Context, in io.Reader) error {
	b.inflight = map[string]context.CancelFunc{}
	calls, endCalls := context.WithCancel(ctx)
	defer endCalls()
	lines, ended, stop := make(chan []byte), make(chan error, 1), make(chan struct{})
	go func() {
		r := bufio.NewReader(in)
		for {
			line, err := r.ReadBytes('\n')
			if len(line) > 0 {
				select {
				case lines <- line:
				case <-stop:
					return
				}
			}
			if err != nil {
				if errors.Is(err, io.EOF) {
					err = nil
				} else {
					err = fmt.Errorf("reading stdin: %w", err)
				}
				ended <- err
				return
			}
		}
	}()
	var wg sync.WaitGroup
	var err error
pump:
	for {
		select {
		case line := <-lines:
			b.take(ctx, calls, &wg, line)
		case err = <-ended:
			break pump
		case <-ctx.Done():
			break pump
		}
	}
	close(stop)
	endCalls()
	wg.Wait()
	return err
}

// take handles a line of stdin: a request is posted as a call of its own,
// which a notifications/cancelled for its id ends, and which that
// notification is not posted for; anything else is posted, and its answer
// dropped.
func (b *bridge) take(ctx, calls context.Context, wg *sync.WaitGroup, line []byte) {
	line = bytes.TrimRight(line, "\r\n")
	if len(bytes.TrimSpace(line)) == 0 {
		return
	}
	var m message
	if err := json.Unmarshal(line, &m); err != nil {
		code, why := rpcInvalidRequest, "a line that is not a JSON-RPC message"
		if !json.Valid(line) {
			code, why = rpcParseError, "a line that is not JSON"
		}
		b.logf("%s: %v", why, err)
		b.fail(context.Background(), json.RawMessage("null"), code, why)
		return
	}
	switch {
	case m.Method == "notifications/cancelled":
		var p struct {
			RequestID json.RawMessage `json:"requestId"`
		}
		_ = json.Unmarshal(m.Params, &p)
		b.mu.Lock()
		cancel := b.inflight[idKey(p.RequestID)]
		b.mu.Unlock()
		if cancel != nil {
			cancel()
		}
	case m.request():
		id := json.RawMessage(idKey(m.ID))
		call, cancel := context.WithCancel(calls)
		b.mu.Lock()
		b.inflight[string(id)] = cancel
		b.mu.Unlock()
		wg.Go(func() {
			defer cancel()
			b.handle(call, line, id, m.Method)
			b.mu.Lock()
			delete(b.inflight, string(id))
			b.mu.Unlock()
		})
	default:
		what := cmp.Or(m.Method, "a response")
		wg.Go(func() {
			ctx, cancel := context.WithTimeout(ctx, notifyTimeout)
			defer cancel()
			if err := b.notify(ctx, line); err != nil {
				b.logf("%s: %v", what, err)
			}
		})
	}
}

// handle posts the request line, a call with id, and writes its answer's
// messages. A refusal the server gives as the call's JSON-RPC error goes to
// the client as it is, with its code and data, which a client's version
// negotiation reads: a client on MCP 2026-07-28 that asks server/discover
// first is refused, as the bridge sends none of that version's headers,
// and falls back to initialize. Any other refusal, and a call that ends
// without its answer, is answered with a JSON-RPC error of the bridge's, so
// the client never waits for an answer that does not come. A call the
// client cancelled, or that ends with stdin, gets nothing.
func (b *bridge) handle(ctx context.Context, line []byte, id json.RawMessage, method string) {
	res, err := b.ask(ctx, line, true)
	if err != nil {
		b.fail(ctx, id, rpcInternalError, err.Error())
		return
	}
	defer res.Body.Close()
	if res.StatusCode < 200 || res.StatusCode > 299 {
		data, _ := io.ReadAll(io.LimitReader(res.Body, 1<<16))
		if res.StatusCode != http.StatusUnauthorized && rpcError(res, data, id) {
			if _, err := b.write(ctx, data, id, method); err != nil {
				b.logf("%s: %v", method, err)
			}
			return
		}
		b.fail(ctx, id, rpcInternalError, b.refusal(res, data))
		return
	}
	answered, err := b.relay(ctx, res, id, method)
	switch {
	case ctx.Err() != nil:
		// the client cancelled the call, or stdin ended: nothing is wrong
	case err != nil && answered:
		b.logf("%s: %v", method, err)
	case err != nil:
		b.fail(ctx, id, rpcInternalError, err.Error())
	case !answered:
		b.fail(ctx, id, rpcInternalError, "the server's answer ended without the call's result")
	}
}

// notify posts the line of a notification, or of a response to the
// server, and drops the answer.
func (b *bridge) notify(ctx context.Context, line []byte) error {
	res, err := b.ask(ctx, line, false)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode < 200 || res.StatusCode > 299 {
		data, _ := io.ReadAll(io.LimitReader(res.Body, 1<<16))
		return errors.New(b.refusal(res, data))
	}
	_, err = io.Copy(io.Discard, res.Body)
	return err
}

// errNotReady is a call's error when the server still starts once the call has
// waited for it as long as it may (bridge.patience).
var errNotReady = errors.New(server.StartingWhy + ", and is not ready yet: try again in a moment")

// ask posts the line, and once more when the server has started: one that
// starts, which answers nothing but that (server.WhileStarting), and, where
// start says so, none at all. It waits for that for as long as the agent's
// client lets a call run, and then says so (errNotReady).
func (b *bridge) ask(ctx context.Context, line []byte, start bool) (*http.Response, error) {
	waiting, cancel := context.WithTimeout(ctx, cmp.Or(b.patience, agents.DefaultWaitLimit))
	defer cancel()
	for {
		res, err := b.post(ctx, line)
		none := refused(err) && start
		// a dial the call's end stopped starts no server
		if ctx.Err() != nil || !none && !starts(res) {
			return res, err
		}
		if !none {
			_ = res.Body.Close()
		}
		err = b.ensure(waiting)
		if waiting.Err() != nil && ctx.Err() == nil {
			return nil, errNotReady
		}
		if err != nil {
			return nil, err
		}
		start = false // once a call
	}
}

// starts tells whether res, nil for none, is the answer of a server that
// starts; what it read of another's body is put back.
func starts(res *http.Response) bool {
	if res == nil || res.StatusCode != http.StatusServiceUnavailable {
		return false
	}
	data, err := io.ReadAll(io.LimitReader(res.Body, 1<<16))
	var e api.Error
	if err == nil && json.Unmarshal(data, &e) == nil && e.Error == server.StartingWhy {
		return true
	}
	res.Body = struct {
		io.Reader
		io.Closer
	}{io.MultiReader(bytes.NewReader(data), res.Body), res.Body}
	return false
}

// post POSTs a message to the server with the agent's token, and the
// protocol version once initialize has answered it.
func (b *bridge) post(ctx context.Context, line []byte) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, b.url, bytes.NewReader(line))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	req.Header.Set("Authorization", "Bearer "+b.token)
	b.mu.Lock()
	version := b.version
	b.mu.Unlock()
	if version != "" {
		req.Header.Set("Mcp-Protocol-Version", version)
	}
	return b.http.Do(req)
}

// refused tells whether err is a connection the server's port refused, or
// any other that could not be made: no server listens there.
func refused(err error) bool {
	var op *net.OpError
	return errors.As(err, &op) && op.Op == "dial"
}

// rpcError tells whether data, the body of a refusal, is the server's
// JSON-RPC error for the call id.
func rpcError(res *http.Response, data []byte, id json.RawMessage) bool {
	media, _, _ := mime.ParseMediaType(res.Header.Get("Content-Type"))
	var m message
	return media == "application/json" && json.Unmarshal(data, &m) == nil && m.answers(id) && len(m.Error) > 0
}

// refusal says what an answer that is not a 2xx refuses, from its body,
// data: an agent's token the server does not know is in a file to delete.
func (b *bridge) refusal(res *http.Response, data []byte) string {
	if res.StatusCode == http.StatusUnauthorized {
		return fmt.Sprintf("%s's token in %s is revoked or unknown; delete that file and spiffa makes a new one", b.agent, b.tokenPath)
	}
	why := strings.TrimSpace(string(data))
	var e api.Error
	if json.Unmarshal(data, &e) == nil && e.Error != "" {
		why = e.Error
	}
	if why == "" {
		return "the server answered " + res.Status
	}
	return "the server answered " + res.Status + ": " + why
}

// relay writes the messages of a call's answer, a JSON body or an event
// stream, and tells whether the call's own answer was among them.
func (b *bridge) relay(ctx context.Context, res *http.Response, id json.RawMessage, method string) (answered bool, err error) {
	media, _, _ := mime.ParseMediaType(res.Header.Get("Content-Type"))
	switch media {
	case "application/json":
		data, err := io.ReadAll(res.Body)
		if err != nil {
			return false, fmt.Errorf("reading the server's answer: %w", err)
		}
		return b.write(ctx, data, id, method)
	case "text/event-stream":
		return b.events(ctx, res.Body, id, method)
	}
	return false, fmt.Errorf("the server answered %s with %q, neither JSON nor an event stream", res.Status, res.Header.Get("Content-Type"))
}

// events writes the messages of an event stream until it ends: each
// message event's data lines, joined by newlines. An event with no data,
// such as the stream's close, is no message.
func (b *bridge) events(ctx context.Context, body io.Reader, id json.RawMessage, method string) (answered bool, err error) {
	r := bufio.NewReader(body)
	var data bytes.Buffer
	var event string
	lines := 0
	for {
		line, err := r.ReadBytes('\n')
		if err != nil && !errors.Is(err, io.EOF) {
			return answered, fmt.Errorf("reading the server's answer: %w", err)
		}
		// an event the stream ends within is incomplete, and dropped
		if err != nil {
			return answered, nil
		}
		line = bytes.TrimSuffix(bytes.TrimSuffix(line, []byte("\n")), []byte("\r"))
		if len(line) == 0 {
			if data.Len() > 0 && (event == "" || event == "message") {
				a, err := b.write(ctx, data.Bytes(), id, method)
				answered = answered || a
				if err != nil {
					return answered, err
				}
			}
			data.Reset()
			event, lines = "", 0
			continue
		}
		if line[0] == ':' {
			continue // a comment
		}
		field, value, _ := bytes.Cut(line, []byte(":"))
		value = bytes.TrimPrefix(value, []byte(" "))
		switch string(field) {
		case "data":
			if lines > 0 {
				data.WriteByte('\n')
			}
			data.Write(value)
			lines++
		case "event":
			event = string(value)
		}
	}
}

// write writes a message of the call id's answer as one line of compact
// JSON, unless the call has ended, and tells whether it is the call's
// answer. initialize's answer sets the protocol version the next POSTs
// carry, before the client can send them.
func (b *bridge) write(ctx context.Context, data []byte, id json.RawMessage, method string) (answer bool, err error) {
	var line bytes.Buffer
	if err := json.Compact(&line, data); err != nil {
		return false, fmt.Errorf("the server's answer is not JSON: %w", err)
	}
	var m message
	_ = json.Unmarshal(line.Bytes(), &m) // a batch is no answer
	answer = m.answers(id)
	line.WriteByte('\n')
	b.mu.Lock()
	defer b.mu.Unlock()
	if ctx.Err() != nil {
		return answer, nil
	}
	if answer && method == "initialize" {
		var result struct {
			ProtocolVersion string `json:"protocolVersion"`
		}
		if json.Unmarshal(m.Result, &result) == nil && result.ProtocolVersion != "" {
			b.version = result.ProtocolVersion
		}
	}
	if _, err := b.out.Write(line.Bytes()); err != nil {
		return answer, fmt.Errorf("writing stdout: %w", err)
	}
	return answer, nil
}

// fail answers the call id with a JSON-RPC error that says why, prefixed
// spiffa mcp, unless the call has ended.
func (b *bridge) fail(ctx context.Context, id json.RawMessage, code int, why string) {
	type wireError struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	}
	var line bytes.Buffer
	enc := json.NewEncoder(&line) // ends the line
	enc.SetEscapeHTML(false)
	err := enc.Encode(struct {
		JSONRPC string          `json:"jsonrpc"`
		ID      json.RawMessage `json:"id"`
		Error   wireError       `json:"error"`
	}{"2.0", id, wireError{code, "spiffa mcp: " + why}})
	b.mu.Lock()
	defer b.mu.Unlock()
	if err == nil && ctx.Err() == nil {
		_, err = b.out.Write(line.Bytes())
	}
	if err != nil && ctx.Err() == nil {
		fmt.Fprintf(b.stderr, "spiffa mcp: answering %s: %v\n", id, err)
	}
}

// logf says on stderr what went wrong, which stdout, the client's
// messages only, cannot carry.
func (b *bridge) logf(format string, args ...any) {
	b.mu.Lock()
	defer b.mu.Unlock()
	fmt.Fprintf(b.stderr, "spiffa mcp: "+format+"\n", args...)
}
