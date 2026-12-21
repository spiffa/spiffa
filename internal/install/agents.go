package install

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"

	"github.com/BurntSushi/toml"

	"github.com/spiffa/spiffa/internal/agents"
)

// shellQuote is s as one word of a shell's command line.
func shellQuote(s string) string {
	if s != "" && strings.Trim(s, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789/._-+:@=,%") == "" {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// tomlString is s as a TOML basic string.
func tomlString(s string) string {
	var b strings.Builder
	b.WriteByte('"')
	for _, r := range s {
		switch {
		case r == '"' || r == '\\':
			b.WriteByte('\\')
			b.WriteRune(r)
		case r < 0x20 || r == 0x7f:
			fmt.Fprintf(&b, `\u%04x`, r)
		default:
			b.WriteRune(r)
		}
	}
	b.WriteByte('"')
	return b.String()
}

// A client's settings belong to the user and the client. Spiffa changes only
// an entry that is, as data, the one install.json records it writing; any
// other it leaves, and says so. A client is connected when the entry spiffa
// wants is there, whoever wrote it, and when one of the user's leads to this
// Spiffa all the same (judge).

// mcpState is what became of a client's MCP entry.
type mcpState struct {
	// there: the client has the entry spiffa wants, or yours.
	there bool
	// yours is whose the entry is by which the client is connected, when it
	// is not as spiffa wants it: yoursChanged or yoursAlone.
	yours string
	// left is what keeps an entry named spiffa, which is not as spiffa wants
	// it, from connecting the client, and what to do; "" when there is none.
	left string
	// unsure tells that the client may be connected by that entry, in a way
	// that spiffa does not know.
	unsure bool
}

// What an entry is by which a client is connected though it is not as spiffa
// writes it, as its line says.
const (
	yoursChanged = "an entry you changed"
	yoursAlone   = "an entry of your own"
)

// whose is yoursChanged for an entry of spiffa's that install.json records,
// else yoursAlone.
func whose(recorded bool) string {
	if recorded {
		return yoursChanged
	}
	return yoursAlone
}

// path fills in a path of the table for the client. One that does not come
// out absolute, for want of a variable such as %USERPROFILE%, is refused, as
// it would lead into the folder install runs in.
func (t Target) path(p agents.Paths) (string, error) {
	path := t.expand(p)
	if !filepath.IsAbs(path) {
		return "", fmt.Errorf("%s is no whole path here", path)
	}
	return filepath.Clean(path), nil
}

// leftAlone says that the file at path stays as it is, when err is why
// (leave). Any other error it gives back.
func (in *installer) leftAlone(path string, err error) error {
	if why, ok := errors.AsType[leave](err); ok {
		in.say("Left %s as it is: %s.", path, why.why)
		return nil
	}
	return err
}

// noEntry is the state of a client whose config at path stays as it is, when
// err is why (leave). Any other error it gives back.
func (in *installer) noEntry(c agents.Client, t Target, path string, err error) (mcpState, error) {
	lost, ok := errors.AsType[emptied](err)
	if !ok {
		return mcpState{}, in.leftAlone(path, err)
	}
	if lost.backup != "" {
		lost.backup = t.shown(c.Config) + ".spiffa-backup"
	}
	return mcpState{left: t.shown(c.Config) + " " + lost.says() + ", and run spiffa connect " + c.ID + " again"}, nil
}

// ownCommandMCP adds spiffa's MCP server with the client's own add command,
// at user scope, and records the entry as the client wrote it. The entry
// that spiffa wrote before it replaces when it wants another; any other
// entry named spiffa stays. Without a change to make, the command need not
// be here.
func (in *installer) ownCommandMCP(c agents.Client, t Target) (mcpState, error) {
	path, err := t.path(c.Config)
	if err != nil {
		return mcpState{}, err
	}
	current, plain, err := in.mcpEntry(path, c.Entry)
	if err != nil {
		return in.noEntry(c, t, path, err)
	}
	entry, program, args, env := t.entry(c)
	item := Item{Kind: kindAgentMCP, Client: c.ID, Path: path, Content: entry}
	earlier, recorded := in.earlier(item)
	ours := recorded && earlier.wroteEntry(current)
	name := c.Name + "'s MCP server spiffa in " + path
	switch {
	case current == nil && !plain:
		return mcpState{}, in.leftAlone(path, leave{"it is not plain JSON"})
	case current == nil:
	case holds(current, entry) && ours:
		item.Content = compactJSON(current)
		return mcpState{there: true}, in.keep(item)
	case holds(current, entry):
		in.say("Left %s as it is: spiffa did not write it so, and uninstall leaves it too.", name)
		return mcpState{there: true}, nil
	case ours && !plain:
		return mcpState{}, in.leftAlone(path, leave{"it is not plain JSON"})
	case !ours:
		return in.yours(c, "its MCP server spiffa in "+t.shown(c.Config), mcpData(current), recorded), nil
	}
	if why := untouchable(path); why != nil {
		return mcpState{}, in.leftAlone(path, why)
	}
	command, _ := in.env.command(c.Add[0])
	if command == "" {
		return mcpState{}, nil
	}
	if err := in.begin(item); err != nil {
		return mcpState{}, err
	}
	if current != nil {
		if err := in.runClient(c, path, command, c.Remove[1:]); err != nil {
			return mcpState{}, err
		}
	}
	if err := in.runClient(c, path, command, addArgv(c.Add, entry, program, args, env)[1:]); err != nil {
		return mcpState{}, err
	}
	current, _, err = in.mcpEntry(path, c.Entry)
	if err != nil {
		return mcpState{}, err
	}
	if current == nil || !holds(current, entry) {
		return mcpState{}, fmt.Errorf("%s said that it added it, and %s does not have it", c.Add[0], path)
	}
	item.Content = compactJSON(current)
	in.say("Added spiffa's MCP server to %s, at user scope.", c.Name)
	return mcpState{there: true}, in.keep(item)
}

// untouchable is why spiffa does not have the file at path changed: it is
// read-only. A client's command may put a new file in its place all the
// same.
func untouchable(path string) error {
	if info, err := os.Stat(path); err == nil && info.Mode().Perm()&0o200 == 0 {
		return leave{"it is read-only"}
	}
	return nil
}

// removeOwnCommandMCP removes spiffa's MCP server with the client's own
// command while it is as that command added it.
func (in *installer) removeOwnCommandMCP(it Item) error {
	c, ok := agents.Lookup(it.Client)
	if !ok || len(c.Remove) == 0 {
		return fmt.Errorf("%s lists an MCP server of an unknown client: %s", in.path, it.Client)
	}
	current, plain, err := in.mcpEntry(it.Path, c.Entry)
	command, _ := in.env.command(c.Remove[0])
	switch {
	case err != nil:
		return in.leftAlone(it.Path, err)
	case current == nil && !plain:
		return in.leftAlone(it.Path, leave{"it is not plain JSON"})
	case current == nil:
		in.say("%s's MCP server spiffa is gone already.", c.Name)
	case !it.wroteEntry(current):
		in.say("Kept %s's MCP server spiffa in %s: it was changed since spiffa added it.", c.Name, it.Path)
	case untouchable(it.Path) != nil:
		return fmt.Errorf("%s is read-only, with %s's MCP server spiffa in it", it.Path, c.Name)
	case command == "":
		in.say("Kept %s's MCP server spiffa in %s: its %s command is not here to remove it.", c.Name, it.Path, c.Remove[0])
	default:
		if err := in.runClient(c, it.Path, command, c.Remove[1:]); err != nil {
			return err
		}
		in.say("Removed spiffa's MCP server from %s.", c.Name)
	}
	return nil
}

// runClient runs the client's own command on its config at path: with the
// variable that moves the client's folder set to lead there, or not set, as
// uninstall may run in a window that has it otherwise than install's.
func (in *installer) runClient(c agents.Client, path, command string, args []string) error {
	t := in.env.target()
	var environ []string
	if name, value, ok := agents.MovedTo(c.Config.For(t.GOOS), path, t.Home, t.getenv); ok {
		environ = slices.DeleteFunc(os.Environ(), func(v string) bool { return strings.HasPrefix(v, name+"=") })
		if value != "" {
			environ = append(environ, name+"="+value)
		}
	}
	_, err := in.runWith(environ, command, args...)
	return err
}

// jsonFormat is a JSON settings file, whose start never reads as a whole one.
var jsonFormat = format{whole: func(data []byte) bool { return json.Valid(plainJSON(data)) }}

// mcpEntry is the value at the JSON pointer of the settings file at path, or
// nil when the file or the value is not there. A file with comments is read
// too: plain tells whether it is JSON as it stands, which is all that spiffa
// changes or has changed.
func (in *installer) mcpEntry(path, pointer string) (entry json.RawMessage, plain bool, err error) {
	s, err := in.settingsAt(path, jsonFormat)
	if err != nil {
		return nil, false, err
	}
	if blank(s.data) {
		return nil, true, nil
	}
	plain = json.Valid(s.data)
	value := json.RawMessage(plainJSON(s.data))
	for _, key := range strings.Split(strings.TrimPrefix(pointer, "/"), "/") {
		var object map[string]json.RawMessage
		if err := json.Unmarshal(value, &object); err != nil {
			return nil, false, nil // not an object, or not JSON at all
		}
		next, ok := object[key]
		if !ok {
			return nil, plain, nil
		}
		value = next
	}
	return value, plain, nil
}

// plainJSON is data without comments and without the comma after a last
// element, which some clients allow in their settings. Each becomes spaces,
// so what is left is where it was.
func plainJSON(data []byte) []byte {
	out := slices.Clone(data)
	fill := func(from, to int) {
		for i := from; i < to; i++ {
			if out[i] != '\n' && out[i] != '\r' {
				out[i] = ' '
			}
		}
	}
	comma := -1 // the last comma with nothing but space after it
	for i := 0; i < len(out); i++ {
		switch c := out[i]; {
		case c == '"':
			comma = -1
			for i++; i < len(out) && out[i] != '"'; i++ {
				if out[i] == '\\' {
					i++
				}
			}
		case c == '/' && i+1 < len(out) && out[i+1] == '/':
			end := i
			for end < len(out) && out[end] != '\n' {
				end++
			}
			fill(i, end)
			i = end - 1
		case c == '/' && i+1 < len(out) && out[i+1] == '*':
			end := strings.Index(string(out[i+2:]), "*/")
			if end < 0 {
				return out
			}
			fill(i, i+2+end+2)
			i += 2 + end + 1
		case c == ',':
			comma = i
		case (c == '}' || c == ']') && comma >= 0:
			out[comma], comma = ' ', -1
		case c != ' ' && c != '\t' && c != '\n' && c != '\r':
			comma = -1
		}
	}
	return out
}

// wroteEntry tells whether entry, as it is found, is the one spiffa had the
// client write: as data the Content, or after an install that ended before
// it read the entry back, the Pending.
func (it Item) wroteEntry(entry json.RawMessage) bool {
	if entry == nil {
		return false
	}
	return sameJSON(entry, it.Content) || it.Pending != "" && reflect.DeepEqual(mcpData(entry), mcpData([]byte(it.Pending)))
}

// mcpData is an MCP entry as data, without what a client's own command adds
// to the entry of a program: its type and its tools, and an empty env.
func mcpData(entry []byte) map[string]any {
	var fields map[string]any
	if json.Unmarshal(entry, &fields) != nil {
		return nil
	}
	if _, program := fields["command"]; program {
		delete(fields, "type")
		delete(fields, "tools")
	}
	for _, name := range []string{"env", "environment"} {
		if env, ok := fields[name].(map[string]any); ok && len(env) == 0 {
			delete(fields, name)
		}
	}
	return fields
}

// switchedOff tells whether the user turned an MCP entry off, in the words
// clients have for it.
func switchedOff(fields map[string]any) bool {
	return fields["disabled"] == true || fields["enabled"] == false
}

// holds tells whether an MCP entry has every field of want, and the same
// SPIFFA_ variables. What else is in it is the client's or the user's.
func holds(entry json.RawMessage, want string) bool {
	got, set := mcpData(entry), mcpData([]byte(want))
	if got == nil || set == nil {
		return false
	}
	ours := func(fields map[string]any) map[string]any {
		vars := map[string]any{}
		for _, name := range []string{"env", "environment"} {
			env, _ := fields[name].(map[string]any)
			for name, value := range env {
				if strings.HasPrefix(name, "SPIFFA_") {
					vars[name] = value
				}
			}
		}
		return vars
	}
	if !reflect.DeepEqual(ours(got), ours(set)) || switchedOff(got) {
		return false
	}
	for name, value := range set {
		if name != "env" && name != "environment" && !reflect.DeepEqual(got[name], value) {
			return false
		}
	}
	return true
}

// sameJSON tells whether two JSON texts hold the same value.
func sameJSON(a json.RawMessage, b string) bool {
	var va, vb any
	return json.Unmarshal(a, &va) == nil && json.Unmarshal([]byte(b), &vb) == nil && reflect.DeepEqual(va, vb)
}

// hookEntry is spiffa's entry in a client's SessionStart hooks: a session
// that starts, resumes or compacts is told what awaits an agent.
type hookEntry struct {
	// Matcher are the ways a session starts that the hooks are run for;
	// "" for every one.
	Matcher string       `json:"matcher,omitempty"`
	Hooks   []hookAction `json:"hooks"`
}

type hookAction struct {
	Type    string `json:"type"`
	Command string `json:"command"`
}

// hookMatcher are the ways a session starts that the hook is run for, in the
// words of Claude Code and Codex.
const hookMatcher = "startup|resume|compact"

// hook adds spiffa's entry to the SessionStart hooks in the client's file,
// after a backup, as an element of its own: every other key and hook stays
// as it was, in its place. It tells whether the hook is there. The entry
// spiffa wrote before, as install.json records it, it rewrites in place;
// when that was changed or removed since, it leaves the file as it is, as it
// leaves a TOML table, rather than add a second entry. again adds one that
// was removed once more.
func (in *installer) hook(c agents.Client, t Target, again bool) (there bool, err error) {
	path, err := t.path(c.HookFile)
	if err != nil {
		return false, err
	}
	// Gemini CLI matches a start by its exact word, so it gets no matcher
	matcher := hookMatcher
	if c.Hook == agents.JSONHook {
		matcher = ""
	}
	entry := compactJSON(hookEntry{Matcher: matcher, Hooks: []hookAction{{Type: "command", Command: t.hookCommand(c)}}})
	item := Item{Kind: kindAgentHook, Client: c.ID, Path: path, Content: entry}
	earlier, recorded := in.earlier(item)
	found, rewrote, left, changed := false, false, false, false
	var bad error
	wrote, err := in.edit(&item, jsonFormat, 0o644, true, func(s settings) ([]byte, bool) {
		in.firstState(&item, s.data, s.exists())
		found, left = false, false
		var updated []byte
		updated, bad = editSessionStart(s.data, func(entries []json.RawMessage) []json.RawMessage {
			if slices.ContainsFunc(entries, isEntry(entry)) {
				found = true
				return entries
			}
			for _, older := range []string{earlier.Content, earlier.Pending} {
				if i := slices.IndexFunc(entries, isEntry(older)); recorded && i >= 0 {
					rewrote = true
					entries[i] = json.RawMessage(entry)
					return entries
				}
			}
			if recorded && earlier.Pending == "" {
				changed = runsInbox(s.data)
				left = changed || !again
			}
			if left {
				return entries
			}
			return append(entries, json.RawMessage(entry))
		})
		return updated, bad == nil && !found && !left
	}, func(data []byte) bool { return hooked(data, isEntry(entry)) })
	switch {
	case err != nil:
		return false, in.leftAlone(path, err)
	case bad != nil:
		return false, in.leftAlone(path, leave{"it is not plain JSON (" + bad.Error() + "), so the session-start hook is yours to add: spiffa connect " + c.ID + " --print"})
	case found && !wrote:
		return true, in.keepFound(item, "spiffa's SessionStart hook in "+path)
	case left && changed:
		in.say("Left %s as it is: spiffa's SessionStart hook was changed since spiffa wrote it, and stays so. For spiffa's own, remove it and run spiffa connect %s --hook.", path, c.ID)
		return false, nil
	case left:
		in.say("Left %s as it is: spiffa's SessionStart hook was removed since spiffa wrote it, and stays out. spiffa connect %s --hook adds it again.", path, c.ID)
		return false, nil
	}
	if rewrote {
		in.say("Rewrote spiffa's SessionStart hook in %s.", path)
	} else {
		in.say("Added spiffa's SessionStart hook to %s.", path)
		if c.ID == "codex" {
			in.say("Codex runs it once you trust it, with /hooks in Codex.")
		}
	}
	return true, in.keep(item)
}

// runsInbox tells whether a hook in a client's settings, on any event, runs
// spiffa inbox, as spiffa's own does: that one, as the user changed it.
func runsInbox(data []byte) bool {
	var conf struct {
		Hooks any `json:"hooks"`
	}
	_ = json.Unmarshal(data, &conf) // what does not read runs nothing
	var runs func(value any) bool
	runs = func(value any) bool {
		switch value := value.(type) {
		case []any:
			return slices.ContainsFunc(value, runs)
		case map[string]any:
			command, _ := value["command"].(string)
			if strings.Contains(command, "spiffa") && strings.Contains(command, "inbox") {
				return true
			}
			for _, inner := range value {
				if runs(inner) {
					return true
				}
			}
		}
		return false
	}
	return runs(conf.Hooks)
}

// hooked tells whether the SessionStart hooks of a client's settings have an
// entry that is isIt.
func hooked(data []byte, isIt func(json.RawMessage) bool) bool {
	found := false
	_, _ = editSessionStart(data, func(entries []json.RawMessage) []json.RawMessage { // what does not read has none
		found = slices.ContainsFunc(entries, isIt)
		return entries
	})
	return found
}

// removeHook takes spiffa's entry out of the SessionStart hooks while it is as
// install added it. The file comes back byte for byte when nothing else in
// it changed: what is left is then, as data, what the backup holds.
func (in *installer) removeHook(it Item) error {
	var done, why string
	wrote, err := in.edit(&it, jsonFormat, 0o644, false, func(s settings) ([]byte, bool) {
		done, why = "", ""
		if !s.exists() {
			done = it.Path + " is gone already."
			return nil, false
		}
		removed := false
		updated, err := editSessionStart(s.data, func(entries []json.RawMessage) []json.RawMessage {
			kept := slices.DeleteFunc(entries, func(e json.RawMessage) bool { return it.wroteEntry(e) })
			removed = len(kept) < len(entries)
			return kept
		})
		switch {
		case err != nil:
			why = "it is not plain JSON (" + err.Error() + ")"
			return nil, false
		case !removed:
			why = "it has no SessionStart hook as spiffa added it"
			return nil, false
		case it.Created && noMembers(updated):
			return nil, true
		}
		if it.Backup != "" {
			if backup, err := os.ReadFile(it.Backup); err == nil {
				// read as the hook's editor leaves it: without an empty hooks
				same, err := editSessionStart(backup, func(entries []json.RawMessage) []json.RawMessage { return entries })
				if err == nil && sameJSON(updated, string(same)) {
					return backup, true
				}
			}
		}
		if it.NoFinalNewline {
			updated = []byte(strings.TrimSuffix(string(updated), "\n"))
		}
		return updated, true
	}, func(data []byte) bool { return !hooked(data, it.wroteEntry) })
	if readOnly, ok := errors.AsType[leave](err); ok && !wrote && why == "" && readOnly.why == "it is read-only" {
		return fmt.Errorf("%s is read-only, with spiffa's SessionStart hook in it", it.Path)
	}
	switch {
	case err != nil:
		return in.leftAlone(it.Path, err)
	case done != "" && !wrote:
		in.say("%s", done)
	case why != "" && !wrote:
		in.say("Kept %s as it is: %s.", it.Path, why)
	default:
		in.say("Removed spiffa's SessionStart hook from %s.", it.Path)
		in.saidGone(it)
	}
	return nil
}

// saidGone says that a file spiffa made is gone, when it is.
func (in *installer) saidGone(it Item) {
	if _, err := os.Lstat(it.Path); it.Created && errors.Is(err, os.ErrNotExist) {
		in.say("Removed %s, which spiffa made and nothing else is in.", it.Path)
	}
}

// isEntry tells whether a hook entry is entry, however the client that
// keeps the file has ordered and spaced it since.
func isEntry(entry string) func(json.RawMessage) bool {
	return func(e json.RawMessage) bool { return sameJSON(e, entry) }
}

// tomlFormat is a TOML settings file. Its start may read as a whole one.
var tomlFormat = format{parts: true, whole: func(data []byte) bool {
	_, _, err := codexEntry(string(data))
	return err == nil
}}

// inlineServers finds mcp_servers given as a value. Codex starts with no
// table beside it, so spiffa cannot add one: TOML lets nothing extend an
// inline table.
var inlineServers = regexp.MustCompile(`(?m)^[ \t]*(?:mcp_servers|"mcp_servers"|'mcp_servers')[ \t]*=`)

// tomlTable appends spiffa's MCP entry to the client's TOML config, after a
// backup, as text: the rest of the file stays byte for byte. The table
// spiffa wrote before, as install.json records it, it rewrites in place; one
// changed since stays, and so does any other spiffa entry, and a file that
// the table would break.
func (in *installer) tomlTable(c agents.Client, t Target) (mcpState, error) {
	path, err := t.path(c.Config)
	if err != nil {
		return mcpState{}, err
	}
	table := t.codexTable(t.runsSpiffa())
	item := Item{Kind: kindAgentTOML, Client: c.ID, Path: path, Content: table}
	earlier, recorded := in.earlier(item)
	var state mcpState
	var alone leave
	found, rewrote := false, false
	wrote, err := in.edit(&item, tomlFormat, 0o600, true, func(s settings) ([]byte, bool) {
		in.firstState(&item, s.data, s.exists())
		state, alone, found = mcpState{}, leave{}, false
		text := string(s.data)
		current, has, err := codexEntry(text)
		if err != nil {
			alone = leave{"it is not valid TOML (" + err.Error() + ")"}
			return nil, false
		}
		updated := text + blankLineBefore(text, "\n") + table
		if has {
			found = isCodexTable(text, current, table)
			again := false
			for _, older := range []string{earlier.Content, earlier.Pending} {
				if recorded && !found && !again && older != "" && isCodexTable(text, current, older) {
					updated, again, rewrote = strings.Replace(text, older, table, 1), true, true
				}
			}
			switch {
			case found || again:
			case holdsTable(current, table):
				state.there = true
			default:
				entry, _ := current.(map[string]any)
				state = in.yours(c, "its [mcp_servers.spiffa] in "+t.shown(c.Config), entry, recorded)
			}
			return []byte(updated), again
		}
		if inlineServers.MatchString(text) {
			alone = leave{"its mcp_servers is written as one value, which nothing can be added to from outside"}
			return nil, false
		}
		if _, has, err := codexEntry(updated); err != nil || !has {
			alone = leave{fmt.Sprintf("it would not read as TOML with spiffa's entry (%v)", err)}
			return nil, false
		}
		return []byte(updated), true
	}, func(data []byte) bool {
		current, has, err := codexEntry(string(data))
		return err == nil && has && isCodexTable(string(data), current, table)
	})
	switch {
	case err != nil:
		return in.noEntry(c, t, path, err)
	case alone.why != "":
		return mcpState{}, in.leftAlone(path, alone)
	case found && !wrote:
		return mcpState{there: true}, in.keepFound(item, "the [mcp_servers.spiffa] in "+path)
	case state.yours != "":
		return state, nil
	case state.there:
		in.say("Left the [mcp_servers.spiffa] in %s as it is: spiffa did not write it so, and uninstall leaves it too.", path)
		return state, nil
	case state.left != "":
		return state, nil
	}
	if rewrote {
		in.say("Rewrote spiffa's MCP server in %s.", path)
	} else {
		in.say("Added spiffa's MCP server to %s.", path)
	}
	return mcpState{there: true}, in.keep(item)
}

// removeTOMLTable takes the table install appended out of the client's
// config, with the blank line before it, while it is as written.
func (in *installer) removeTOMLTable(it Item) error {
	var kept string
	wrote, err := in.edit(&it, tomlFormat, 0o600, false, func(s settings) ([]byte, bool) {
		kept = ""
		text := string(s.data)
		current, found, err := codexEntry(text)
		table := it.Content
		if err == nil && it.Pending != "" && isCodexTable(text, current, it.Pending) {
			table = it.Pending
		}
		switch {
		case !s.exists():
			kept = it.Path + " is gone already."
		case err != nil:
			kept = fmt.Sprintf("Kept %s as it is: it is not valid TOML (%v).", it.Path, err)
		case !found:
			kept = it.Path + " has no spiffa entry any more."
		case !isCodexTable(text, current, table):
			kept = "Kept the [mcp_servers.spiffa] in " + it.Path + ": it was changed since spiffa wrote it."
		}
		if kept != "" {
			return nil, false
		}
		before, after, _ := strings.Cut(text, table)
		if strings.HasSuffix(before, "\n\n") {
			before = before[:len(before)-1]
		}
		left := before + after
		if it.Created && blank([]byte(left)) {
			return nil, true
		}
		if it.NoFinalNewline {
			left = strings.TrimSuffix(strings.TrimSuffix(left, "\n"), "\r")
		}
		return []byte(left), true
	}, func(data []byte) bool {
		current, has, err := codexEntry(string(data))
		return err != nil || !has || !isCodexTable(string(data), current, it.Content) && (it.Pending == "" || !isCodexTable(string(data), current, it.Pending))
	})
	if why, ok := errors.AsType[leave](err); ok && why.why == "it is read-only" {
		return fmt.Errorf("%s is read-only, with spiffa's [mcp_servers.spiffa] in it", it.Path)
	}
	switch {
	case err != nil:
		return in.leftAlone(it.Path, err)
	case kept != "" && !wrote:
		in.say("%s", kept)
	default:
		in.say("Removed spiffa's MCP server from %s.", it.Path)
		in.saidGone(it)
	}
	return nil
}

// holdsTable tells whether a spiffa entry of a config.toml has every field
// of table, whatever else it has and however it is written.
func holdsTable(current any, table string) bool {
	got, ok := current.(map[string]any)
	want, _, err := codexEntry(table)
	if !ok || err != nil || switchedOff(got) {
		return false
	}
	for name, value := range want.(map[string]any) {
		if !reflect.DeepEqual(got[name], value) {
			return false
		}
	}
	return true
}

// codexEntry is the value of mcp_servers.spiffa in a config.toml text, and
// whether it has one.
func codexEntry(text string) (any, bool, error) {
	var conf map[string]any
	if _, err := toml.Decode(text, &conf); err != nil {
		return nil, false, err
	}
	servers, _ := conf["mcp_servers"].(map[string]any)
	entry, found := servers["spiffa"]
	return entry, found, nil
}

// isCodexTable tells whether a config.toml text holds table as written and
// its spiffa entry, current, is just that table's.
func isCodexTable(text string, current any, table string) bool {
	written, _, err := codexEntry(table)
	return err == nil && strings.Contains(text, table) && reflect.DeepEqual(current, written)
}

// blankLineBefore is what goes between text and what is appended to it, so
// that a blank line parts them: nothing when text is empty.
func blankLineBefore(text, newline string) string {
	switch {
	case text == "":
		return ""
	case strings.HasSuffix(text, newline):
		return newline
	}
	return newline + newline
}
