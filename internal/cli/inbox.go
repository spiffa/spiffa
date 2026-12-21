package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/spiffa/spiffa/internal/api"
	"github.com/spiffa/spiffa/internal/git"
	"github.com/spiffa/spiffa/internal/service"
)

const (
	// hookTimeout bounds all a SessionStart hook does, so a session never
	// waits for it.
	hookTimeout = 2 * time.Second
	// maxHookInput is the most of the hook's JSON read.
	maxHookInput = 1 << 20
	// waitSlack is how much longer than its wait a wait's request may take.
	waitSlack = time.Minute
)

// nothingAwaits is the inbox when nothing awaits an agent.
const nothingAwaits = "Nothing awaits an agent's answer."

// inbox prints what awaits an agent's answer in this checkout's project,
// every project's outside a checkout, and how much of it is new to the
// session; with --brief in at most 10 lines. With --hook it is a client's
// session-start hook (hookInbox).
func (c *command) inbox(ctx context.Context) error {
	if c.has("hook") {
		return c.hookInbox(ctx)
	}
	if _, ok := c.value("format"); ok {
		return errors.New("--format goes with --hook")
	}
	project, err := c.projectOrNone(ctx)
	if err != nil {
		return err
	}
	if err := c.connect(ctx); err != nil {
		return err
	}
	q := url.Values{"project": {project}}
	if session, ok := c.value("session"); ok {
		q.Set("session", session)
	}
	var text string
	if c.has("brief") {
		q.Set("brief", "1")
		var brief api.Brief
		if err := c.client.Do(ctx, http.MethodGet, "/api/inbox?"+q.Encode(), nil, &brief); err != nil {
			return err
		}
		text = brief.Brief
	} else {
		var in api.Inbox
		if err := c.client.Do(ctx, http.MethodGet, "/api/inbox?"+q.Encode(), nil, &in); err != nil {
			return err
		}
		text = service.InboxText(in, 0)
	}
	if text == "" {
		text = nothingAwaits
	}
	c.println(text)
	return nil
}

// hookInbox is a client's session-start hook (Claude Code's, Codex's or
// Gemini CLI's), as the agent the command runs as: from the hook's JSON on
// stdin it takes the session and its folder, and prints the brief inbox of
// the folder's project for that session, then the project's guide when it
// has one, as one text in --format (hookOutput); nothing when nothing awaits
// and there is no guide, and nothing at all when it runs as no agent. Both
// come in one request. It never starts the server, and all it does takes at
// most hookTimeout: what it cannot tell in that time, or at all, as when
// the server is down, it leaves out, so a session starts at once and is
// never told what went wrong.
func (c *command) hookInbox(ctx context.Context) error {
	format := "text"
	if v, ok := c.value("format"); ok {
		format = v
	}
	// a format it cannot print fails before it reads or asks anything
	if err := hookFormat(format); err != nil {
		return err
	}
	if c.agent == "" {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, hookTimeout)
	defer cancel()
	hook, err := readHookInput(ctx, c.stdin)
	if err != nil {
		return err
	}
	dir := hook.Cwd
	if dir == "" {
		if dir, err = os.Getwd(); err != nil {
			return err
		}
	}
	project, err := git.CommonDir(ctx, dir)
	if err != nil {
		return err
	}
	// this home's server, when one is ready, and never another's
	if h, err := c.client.Running(ctx); err != nil || h == nil || h.Starting {
		return err
	}
	token, err := c.agentToken(ctx, c.agent)
	if err != nil {
		return err
	}
	c.client.UseToken(token)
	var brief api.Brief
	q := url.Values{"project": {project}, "session": {hook.SessionID}, "brief": {"1"}}
	if err := c.client.Do(ctx, http.MethodGet, "/api/inbox?"+q.Encode(), nil, &brief); err != nil {
		return err
	}
	var parts []string
	if brief.Brief != "" {
		parts = append(parts, brief.Brief)
	}
	if brief.Guide != "" {
		parts = append(parts, "Project "+brief.Handle+": its guide (call get_project for its decisions, folders and looks):",
			strings.TrimRight(brief.Guide, "\n"))
	}
	out, err := hookOutput(strings.Join(parts, "\n"), format)
	if err != nil || out == "" {
		return err
	}
	c.println(out)
	return nil
}

// hookOutput is what the hook prints: for format text, text as it is; for
// json, the JSON of a SessionStart hook's output with text as its
// additional context, which Gemini CLI reads (and Claude Code too):
// {"hookSpecificOutput":{"hookEventName":"SessionStart","additionalContext":<text>}}.
// For an empty text it is "" in either format; another format is an error.
func hookOutput(text, format string) (string, error) {
	if err := hookFormat(format); err != nil {
		return "", err
	}
	if format == "text" || text == "" {
		return text, nil
	}
	type specific struct {
		HookEventName     string `json:"hookEventName"`
		AdditionalContext string `json:"additionalContext"`
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	err := enc.Encode(struct {
		HookSpecificOutput specific `json:"hookSpecificOutput"`
	}{specific{"SessionStart", text}})
	return strings.TrimSuffix(buf.String(), "\n"), err
}

// hookFormat refuses a --format the hook cannot print in: text and json are
// all it knows (hookOutput).
func hookFormat(format string) error {
	if format != "text" && format != "json" {
		return fmt.Errorf("--format must be text or json, not %q", format)
	}
	return nil
}

// hookInput is what the hook takes from the JSON its client gives it.
type hookInput struct {
	SessionID string `json:"session_id"`
	Cwd       string `json:"cwd"`
}

// readHookInput decodes the hook's JSON at the start of r, within the first
// maxHookInput of it, until ctx ends. It reads no further than that JSON, so
// it never waits for r to end.
func readHookInput(ctx context.Context, r io.Reader) (hookInput, error) {
	type decoded struct {
		hook hookInput
		err  error
	}
	done := make(chan decoded, 1)
	go func() {
		var got decoded
		got.err = json.NewDecoder(io.LimitReader(r, maxHookInput)).Decode(&got.hook)
		done <- got
	}()
	select {
	case got := <-done:
		return got.hook, got.err
	case <-ctx.Done():
		return hookInput{}, ctx.Err()
	}
}

// wait waits for the owner's next feedback in scope (ASSET, else this
// checkout's project as inbox counts it, else any) that is new to the
// session, as MCP's wait_for_feedback does, and prints it in words, with its
// thread; or "no feedback yet" when none came in time.
func (c *command) wait(ctx context.Context) error {
	q := url.Values{}
	wait := service.DefaultWait
	if v, ok := c.value("timeout"); ok {
		seconds, err := strconv.Atoi(v)
		if err != nil || seconds < 0 {
			return errors.New("--timeout must be a whole number of seconds")
		}
		q.Set("timeout", strconv.Itoa(seconds))
		if seconds > 0 {
			wait = time.Duration(min(seconds, int(service.MaxWait.Seconds()))) * time.Second
		}
	}
	if len(c.opts.args) > 0 {
		q.Set("asset", c.opts.args[0])
	} else {
		project, err := c.projectOrNone(ctx)
		if err != nil {
			return err
		}
		q.Set("project", project)
	}
	if session, ok := c.value("session"); ok {
		q.Set("session", session)
	}
	if err := c.connect(ctx); err != nil {
		return err
	}
	var answer api.Wait
	if err := c.client.DoWithin(ctx, wait+waitSlack, http.MethodGet, "/api/wait?"+q.Encode(), nil, &answer); err != nil {
		return err
	}
	f := answer.Feedback
	if f == nil {
		c.println("no feedback yet")
		return nil
	}
	out := []string{service.FeedbackWords(c.cfg.URL(), *f)}
	if f.Thread != nil {
		out = append(out, "", c.threadWords(*f.Thread, nil))
	}
	c.println(out...)
	return nil
}
