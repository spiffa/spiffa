// Package mcp is Spiffa's MCP server for agents: the service layer's actions
// as tools over streamable HTTP, at /mcp on the local listener only. Each
// tool calls the service, as the HTTP API does, so the rules, the errors
// and the events are the same.
package mcp

import (
	"context"
	_ "embed"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/auth"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/spiffa/spiffa/internal/config"
	"github.com/spiffa/spiffa/internal/service"
)

//go:embed instructions.md
var instructions string

// Instructions are what the server tells every agent that connects: what
// Spiffa is and how to work with it. The first paragraph, the core, keeps
// within 512 characters, which Codex reads; all of it within 4096, which
// Claude Code reads.
var Instructions = strings.TrimSpace(instructions)

// toolTimeout bounds a tool's work, as the HTTP API bounds a request's; a
// wait for feedback has its own timeout, and a publish reads its files
// within a bound of its own (service.IngestTimeout).
const toolTimeout = 2 * time.Minute

// progressEvery is how often a wait for feedback tells a client that asked
// for progress that it still waits: twice within the shortest wait limit
// (agents.DefaultWaitLimit), so the client hears that the call goes on well
// before it ends. Handler reads it.
var progressEvery = 20 * time.Second

// tools are the MCP tools on svc. Their answers link to the page at base,
// the local listener's address; remoteHost tells the remote address.
type tools struct {
	svc           *service.Service
	base          string
	remoteHost    service.RemoteHost
	progressEvery time.Duration
}

// Handler answers MCP at /mcp. It is stateless streamable HTTP, so every
// request stands alone and a client on any protocol version the go-sdk
// speaks is served, Codex's 2025-06-18 among them. Every request needs the
// Bearer token of an agent (auth.RequireBearerToken): an unknown or revoked
// token, or none, is a 401; the owner has no token, as MCP is for agents.
// remoteHost tells the remote address, or why there is none, for the remote
// links of the tools' answers.
func Handler(svc *service.Service, cfg config.Config, remoteHost service.RemoteHost) http.Handler {
	t := &tools{svc: svc, base: cfg.URL(), remoteHost: remoteHost, progressEvery: progressEvery}
	srv := mcp.NewServer(&mcp.Implementation{Name: "spiffa", Title: config.Name, Version: cfg.Version},
		&mcp.ServerOptions{Instructions: Instructions})
	t.add(srv)
	streamable := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return srv }, &mcp.StreamableHTTPOptions{Stateless: true})
	calls := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		streamable.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), requestKey{}, r.Context())))
	})
	return auth.RequireBearerToken(t.verify, &auth.RequireBearerTokenOptions{AllowMissingExpiration: true})(calls)
}

// requestKey is the key of the context of the HTTP request that carries a
// tool call. The SDK's handler contexts keep its values, though not its end.
type requestKey struct{}

// withRequest is ctx, ended also when the HTTP request that carries the
// call ends. In stateless mode a call lives as long as its request, but the
// SDK ends a handler's context only on a cancel notification, which comes
// in a request of its own that a stateless server cannot match to the call;
// so a wait whose client went away would go on, and take feedback meant
// for the session's next wait.
func withRequest(ctx context.Context) (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithCancel(ctx)
	request, ok := ctx.Value(requestKey{}).(context.Context)
	if !ok {
		return ctx, cancel
	}
	stop := context.AfterFunc(request, cancel)
	return ctx, func() {
		stop()
		cancel()
	}
}

// whoKey is the key of the caller (service.Who) in a token's TokenInfo.Extra.
const whoKey = "who"

// verify is the agent whose token a request carries, as the HTTP API reads
// it (service.LocalCaller). Agents' tokens do not expire.
func (t *tools) verify(ctx context.Context, token string, _ *http.Request) (*auth.TokenInfo, error) {
	// LocalCaller takes no token as the owner's, who has no MCP
	if token == "" {
		return nil, auth.ErrInvalidToken
	}
	who, err := t.svc.LocalCaller(ctx, token)
	if errors.Is(err, service.ErrUnauthorized) {
		return nil, fmt.Errorf("%w: %v", auth.ErrInvalidToken, err)
	}
	if err != nil {
		log.Printf("reading an MCP token: %v", err)
		return nil, errors.New(service.FailedMessage())
	}
	return &auth.TokenInfo{UserID: who.Principal.ID, Extra: map[string]any{whoKey: who}}, nil
}

// whoOf is the agent that calls a tool: the one verify found.
func whoOf(req *mcp.CallToolRequest) (service.Who, error) {
	if req.Extra != nil && req.Extra.TokenInfo != nil {
		if who, ok := req.Extra.TokenInfo.Extra[whoKey].(service.Who); ok {
			return who, nil
		}
	}
	return service.Who{}, errors.New("a tool was called without a verified token")
}

// effect is what a tool does, which decides how long it may take and
// whether it finishes when its client goes away.
type effect int

const (
	// reads stop when the client goes away, after toolTimeout at most.
	reads effect = iota
	// writes finish even when the client goes away, as the HTTP API's do,
	// within toolTimeout.
	writes
	// waits stop when the client goes away, and otherwise last as long as
	// the tool's own timeout says.
	waits
)

// handler is a tool's work for the agent who calls it: the content it
// answers with, or the error safe makes the tool's error of.
type handler[In any] func(ctx context.Context, who service.Who, req *mcp.CallToolRequest, in In) ([]mcp.Content, error)

// add adds a tool, whose input is In (its JSON schema from the struct's
// json and jsonschema tags), to srv. A tool on a project's data (scoped)
// refuses a blank project.
func add[In any](srv *mcp.Server, tool *mcp.Tool, e effect, h handler[In]) {
	mcp.AddTool(srv, tool, func(ctx context.Context, req *mcp.CallToolRequest, in In) (*mcp.CallToolResult, any, error) {
		who, err := whoOf(req)
		if err != nil {
			return nil, nil, safe(ctx, tool.Name, err)
		}
		// the schema needs project; a blank one would name every project
		if s, ok := any(in).(scoped); ok && strings.TrimSpace(s.projectRef()) == "" {
			return nil, nil, errNoProject
		}
		if e == writes {
			ctx = context.WithoutCancel(ctx)
		} else {
			var stop context.CancelFunc
			ctx, stop = withRequest(ctx)
			defer stop()
		}
		if e != waits {
			var cancel context.CancelFunc
			ctx, cancel = context.WithTimeout(ctx, toolTimeout)
			defer cancel()
		}
		content, err := h(ctx, who, req, in)
		if err != nil {
			return nil, nil, safe(ctx, tool.Name, err)
		}
		return &mcp.CallToolResult{Content: content}, nil, nil
	})
}

// refusal is a tool's own refusal of its input, whose message is for the
// agent.
type refusal string

func (r refusal) Error() string { return string(r) }

func refusef(format string, args ...any) error {
	return refusal(fmt.Sprintf(format, args...))
}

// safe is the error a tool fails with for err: the tool's own refusal of
// its input as it says, else the message the HTTP API answers err with
// (service.Failure). A failure of the server itself, whose error may name
// files or SQL, is logged, unless the call's client went away, as then
// nothing is wrong.
func safe(ctx context.Context, tool string, err error) error {
	if _, ok := errors.AsType[refusal](err); ok {
		return err
	}
	kind, msg := service.Failure(err)
	if kind == service.Failed && !errors.Is(ctx.Err(), context.Canceled) {
		log.Printf("MCP %s: %v", tool, err)
	}
	return errors.New(msg)
}
