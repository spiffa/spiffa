package install

import (
	"cmp"
	"debug/buildinfo"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime/debug"
	"slices"
	"strconv"
	"strings"

	"github.com/spiffa/spiffa/internal/agents"
	"github.com/spiffa/spiffa/internal/config"
	"github.com/spiffa/spiffa/internal/links"
	"github.com/spiffa/spiffa/internal/store"
)

// An MCP entry named spiffa that is not as spiffa writes it is the user's. A
// client is connected by it only when spiffa can tell, from the entry and
// the files it names, that it leads to this Spiffa and gets in. Nothing the
// entry names is started or called to find out, and no token that is in it is
// written anywhere.

// verdict is what spiffa makes of such an entry.
type verdict struct {
	// here: it leads to this Spiffa and gets in.
	here bool
	// unsure: it may, in a way that spiffa does not know. Neither: it does
	// not.
	unsure bool
	// why tells, of an entry that is not here, what keeps it from that, as
	// what the entry does: "sends no token".
	why string
}

func leads() verdict { return verdict{here: true} }

func fails(format string, args ...any) verdict {
	return verdict{why: fmt.Sprintf(format, args...)}
}

func unsure(format string, args ...any) verdict {
	return verdict{unsure: true, why: fmt.Sprintf(format, args...)}
}

// isOff is why an entry that the user switched off does not count.
const isOff = "is switched off"

// yours is the state of a client whose entry named spiffa, called name, is
// the user's, or spiffa's as the user changed it since (recorded).
func (in *installer) yours(c agents.Client, name string, entry map[string]any, recorded bool) mcpState {
	v := in.judge(c, entry)
	if v.here {
		return mcpState{there: true, yours: whose(recorded)}
	}
	do := "remove it and run spiffa connect " + c.ID + " again for Spiffa's own"
	if c.Method == agents.Print || c.Method == agents.OwnCommand && !in.env.Has(c.Add[0]) {
		do = "see spiffa connect " + c.ID + " --print for Spiffa's own"
	}
	switch {
	case v.unsure:
		do = "If it does not work: " + do
	case v.why == isOff:
		do = "Switch it on, or " + do
	default:
		do = strings.ToUpper(do[:1]) + do[1:]
	}
	return mcpState{left: name + " " + v.why + ". " + do, unsure: v.unsure}
}

// judge tells whether an entry of the client's leads to this Spiffa.
func (in *installer) judge(c agents.Client, entry map[string]any) verdict {
	if switchedOff(entry) {
		return fails(isOff)
	}
	address := ""
	for _, name := range []string{"url", "httpUrl", "serverUrl"} {
		if text, ok := entry[name].(string); ok {
			address = cmp.Or(address, text)
		}
	}
	_, program := entry["command"]
	switch {
	case address != "" && program:
		return unsure("has both an address and a program")
	case address != "":
		return in.judgeAddress(c, entry, address)
	case program:
		return in.judgeProgram(c, entry)
	}
	return fails("has neither an address nor a program")
}

// judgeAddress is judge of an entry that has the client call address.
func (in *installer) judgeAddress(c agents.Client, entry map[string]any, address string) verdict {
	server := in.env.Server
	if hasVariable(address) {
		return unsure("has a variable in its address")
	}
	// the rest of an address may hold a key: it is not repeated
	u, err := url.Parse(address)
	if err != nil || u.Host == "" {
		return fails("has an address that is none")
	}
	local := u.Hostname() == server.Host || strings.EqualFold(u.Hostname(), "localhost")
	switch {
	case u.Scheme != "http" || !local || u.Port() != strconv.Itoa(server.Port):
		return fails("calls %s://%s, and this Spiffa is at %s", u.Scheme, u.Host, server.URL())
	case u.Path != "/mcp":
		return fails("calls %s://%s, but not its /mcp", u.Scheme, u.Host)
	case u.User != nil || u.RawQuery != "" || u.Fragment != "":
		return unsure("has more in its address than Spiffa's %s/mcp", server.URL())
	}

	kind, _ := entry["type"].(string)
	claude := c.ID == "claude-code"
	switch {
	case kind == "sse":
		return fails("has the type sse, and Spiffa speaks http")
	case kind == "" && claude:
		return fails(`has no type, and Claude Code takes an address only with "type": "http"`)
	case kind == "http", kind == "streamable-http", !claude && slices.Contains([]string{"", "remote", "streamableHttp", "streamable_http"}, kind):
	default:
		return unsure("has a type that Spiffa does not know")
	}

	headers, helper := "headers", ""
	switch c.ID {
	case "claude-code":
		helper = "headersHelper"
	case "codex":
		headers, helper = "http_headers", "http_headers_helper"
	}
	if line, ok := entry[helper].(string); ok && line != "" {
		v := in.judgeHelper(line)
		if !v.here {
			v.why = "has a headers helper that " + v.why
		}
		return v
	}
	fields, _ := entry[headers].(map[string]any)
	for name, value := range fields {
		if strings.EqualFold(name, "Authorization") {
			return in.judgeAuthorization(value)
		}
	}
	for name := range entry {
		if lower := strings.ToLower(name); name != headers && (strings.Contains(lower, "token") || strings.Contains(lower, "header") || strings.Contains(lower, "auth")) {
			return unsure("gets its token in a way that Spiffa does not know")
		}
	}
	return fails("sends no token")
}

// judgeAuthorization is judge of an entry that sends value as its
// Authorization header.
func (in *installer) judgeAuthorization(value any) verdict {
	text, _ := value.(string)
	if hasVariable(text) {
		return unsure("has a variable for its token")
	}
	words := strings.Fields(text)
	if len(words) != 2 || !strings.EqualFold(words[0], "Bearer") {
		return fails("has an Authorization header that is no bearer token")
	}
	works, err := store.TokenWorks(in.ctx, in.env.Server.Home, words[1])
	switch {
	case err != nil:
		return unsure("has a token, and Spiffa's list of tokens could not be read")
	case !works:
		return fails("has a token that is not one of this Spiffa's")
	}
	return leads()
}

// judgeHelper is judge of an entry whose client gets its headers from the
// command line.
func (in *installer) judgeHelper(line string) verdict {
	words, ok := shellWords(line, in.env.OS == "windows")
	if !ok {
		return unsure("Spiffa cannot read")
	}
	vars := map[string]string{}
	args, v := in.started(assignments(words, vars), vars)
	if !v.here {
		return v
	}
	agent := ""
	switch {
	case len(args) == 4 && slices.Equal(args[:3], []string{"token", "--headers-json", "--agent"}):
		agent = args[3]
	case len(args) == 4 && args[0] == "token" && args[1] == "--agent" && args[3] == "--headers-json":
		agent = args[2]
	default:
		return unsure("gives spiffa words it does not know here")
	}
	if store.CheckAgent(agent) != nil {
		return fails("has an agent name that Spiffa does not take")
	}
	// the server is asked only for an agent's first token
	_, err := os.Stat(filepath.Join(in.env.Server.Home, "agents", agent+".token"))
	return in.sameSpiffa(vars, err != nil)
}

// judgeProgram is judge of an entry that starts a program.
func (in *installer) judgeProgram(c agents.Client, entry map[string]any) verdict {
	command, plain := texts(entry["command"])
	args, plainArgs := texts(entry["args"])
	if !plain || !plainArgs || len(command) == 0 {
		return unsure("starts a program in a way that Spiffa does not know")
	}
	if kind, _ := entry["type"].(string); !slices.Contains([]string{"", "stdio", "local"}, kind) {
		return unsure("has a type that Spiffa does not know")
	}
	given := "env"
	if c.ID == "opencode" {
		given = "environment"
	}
	vars := map[string]string{}
	fields, _ := entry[given].(map[string]any)
	for name, value := range fields {
		text, ok := value.(string)
		if strings.HasPrefix(name, "SPIFFA_") && (!ok || hasVariable(text)) {
			return unsure("has a variable for its %s", name)
		}
		vars[name] = text
	}
	args, v := in.started(append(command, args...), vars)
	if !v.here {
		return v
	}
	if len(args) == 0 || args[0] != "mcp" {
		return fails("starts spiffa without mcp as its first word")
	}
	// as spiffa mcp finds its agent
	agent := agents.Identify("", func(name string) string { return vars[name] }).Agent
	switch {
	case len(args) == 1:
	case len(args) == 3 && args[1] == "--agent":
		agent = cmp.Or(args[2], agent)
	default:
		return unsure("gives spiffa words it does not know here")
	}
	switch {
	case agent == "" && len(c.Markers) > 0:
		// Claude Code, for one, gives its programs the variable by which
		// spiffa knows it
		return unsure("names no agent (--agent %s), which works only when the client does", c.ID)
	case agent == "":
		return fails("names no agent (--agent %s)", c.ID)
	}
	if store.CheckAgent(agent) != nil {
		return fails("has an agent name that Spiffa does not take")
	}
	return in.sameSpiffa(vars, true)
}

// started is what follows the program in words, a command line that starts
// this Spiffa; else the verdict tells why it does not. What an env before it
// sets goes into vars.
func (in *installer) started(words []string, vars map[string]string) (args []string, v verdict) {
	if len(words) > 0 && in.env.OS != "windows" && filepath.Base(words[0]) == "env" {
		words = assignments(words[1:], vars)
		if len(words) > 0 && strings.HasPrefix(words[0], "-") {
			return nil, unsure("gives env words that Spiffa does not know")
		}
	}
	if len(words) == 0 {
		return nil, fails("starts no program")
	}
	named := words[0]
	if hasVariable(named) {
		return nil, unsure("has a variable in its program's path")
	}
	program := named
	if !filepath.IsAbs(program) {
		program = ""
		if !strings.ContainsAny(named, `/\`) {
			program, _ = in.env.command(named)
		}
		if program == "" {
			// the client may have another PATH, or run elsewhere
			return nil, unsure("starts %s, which Spiffa does not find from here", named)
		}
	}
	info, err := os.Stat(program)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return nil, fails("starts %s, which is not there", program)
	case err != nil:
		return nil, unsure("starts %s, which Spiffa may not look at", program)
	case info.IsDir():
		return nil, fails("starts %s, which is a folder", program)
	}
	if _, err := exec.LookPath(program); err != nil {
		return nil, fails("starts %s, which is no program", program)
	}
	if !in.isSpiffa(program, info) {
		return nil, unsure("starts %s, and Spiffa does not know what that does", program)
	}
	return words[1:], leads()
}

// isSpiffa tells whether the program at path, of info, is a spiffa: this
// one, or one whose file says that it was built from the same module. It is
// not started.
func (in *installer) isSpiffa(path string, info fs.FileInfo) bool {
	if this, err := os.Stat(in.env.Server.Layout.Exe); err == nil && os.SameFile(this, info) {
		return true
	}
	this, ok := debug.ReadBuildInfo()
	built, err := buildinfo.ReadFile(path)
	// spiffa's main package is the module's root
	return ok && err == nil && this.Main.Path != "" && built.Path == this.Main.Path
}

// sameSpiffa tells whether a spiffa that is started with vars is this one:
// of the same home and, where that matters, the same port. One that vars
// does not name is the default, or the port that the home's settings file
// has, unless the client's own environment has it.
func (in *installer) sameSpiffa(vars map[string]string, port bool) verdict {
	server := in.env.Server
	home := vars["SPIFFA_HOME"]
	switch {
	case hasVariable(home):
		return unsure("has a variable for its SPIFFA_HOME")
	case home == "" && !links.Same(config.DefaultHome(in.env.Home), server.Home):
		return unsure("lacks SPIFFA_HOME=%s", server.Home)
	case home != "" && !links.Same(home, server.Home):
		return fails("is for the Spiffa of %s", home)
	case !port:
		return leads()
	}
	ours := strconv.Itoa(server.Port)
	switch named := vars["SPIFFA_PORT"]; {
	case named == ours:
	case hasVariable(named):
		return unsure("has a variable for its SPIFFA_PORT")
	case named != "":
		return fails("is for a Spiffa at port %s", named)
	case cmp.Or(portSetting(server.Home), strconv.Itoa(config.DefaultPort)) != ours:
		return unsure("lacks SPIFFA_PORT=%s", ours)
	}
	return leads()
}

// portSetting is the port in the settings file of a Spiffa's home, "" for
// none, and for a file Spiffa would not read either.
func portSetting(home string) string {
	kept, err := config.Settings(home, func(string) string { return "" })
	if err != nil {
		return ""
	}
	return kept("SPIFFA_PORT")
}

// hasVariable tells whether a client may put something else in a text's
// place: $NAME, ${NAME}, {env:NAME}, %NAME% or ~.
func hasVariable(text string) bool {
	return strings.ContainsAny(text, "${}%") || strings.HasPrefix(text, "~")
}

// texts are the texts of a value that is one, or a list of them; plain is
// false when something else is in it.
func texts(value any) (all []string, plain bool) {
	switch value := value.(type) {
	case nil:
		return nil, true
	case string:
		return []string{value}, true
	case []any:
		for _, v := range value {
			text, ok := v.(string)
			if !ok {
				return nil, false
			}
			all = append(all, text)
		}
		return all, true
	}
	return nil, false
}

// assignment is a word of a command line that sets a variable.
var assignment = regexp.MustCompile(`^([A-Za-z_][A-Za-z0-9_]*)=(?s:(.*))$`)

// assignments puts the variables that the first words set into vars, and is
// the words after them.
func assignments(words []string, vars map[string]string) []string {
	for len(words) > 0 {
		set := assignment.FindStringSubmatch(words[0])
		if set == nil {
			break
		}
		vars[set[1]], words = set[2], words[1:]
	}
	return words
}

// shellWords are the words of a command line, as a shell reads them. It is
// not ok when the line has more in it than words and quotes; on Windows,
// whose shells differ, quotes too.
func shellWords(line string, windows bool) (words []string, ok bool) {
	if windows {
		return strings.Fields(line), !strings.ContainsAny(line, "\"'%^&|<>()`$;\n")
	}
	var word strings.Builder
	begun, quote := false, rune(0)
	runes := []rune(line)
	for i := 0; i < len(runes); i++ {
		r := runes[i]
		switch {
		case quote == '\'' && r != '\'', quote == '"' && !strings.ContainsRune("\"$`\\", r):
			word.WriteRune(r)
		case quote == r && quote != 0:
			quote = 0
		case quote != 0:
			return nil, false
		case r == '\'' || r == '"':
			quote, begun = r, true
		case r == '\\' && i+1 < len(runes) && runes[i+1] != '\n':
			i++
			word.WriteRune(runes[i])
			begun = true
		case r == ' ' || r == '\t':
			if begun {
				words, begun = append(words, word.String()), false
				word.Reset()
			}
		case strings.ContainsRune("$`\\|&;<>()*?[]{}#~!\n", r):
			return nil, false
		default:
			word.WriteRune(r)
			begun = true
		}
	}
	if begun {
		words = append(words, word.String())
	}
	return words, quote == 0
}
