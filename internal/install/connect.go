package install

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/spiffa/spiffa/internal/agents"
	"github.com/spiffa/spiffa/internal/config"
	"github.com/spiffa/spiffa/internal/links"
	"github.com/spiffa/spiffa/internal/proc"
	"github.com/spiffa/spiffa/skills"
)

// Found is whether a client of the table is on this machine, and how that
// shows.
type Found struct {
	Client agents.Client
	Here   bool
	// Windows tells, in WSL, that the client is on the Windows side: its
	// command is only on a Windows drive. It is not here: its config is the
	// Windows user's, and nothing runs its command from Linux.
	Windows bool
	// How is "claude on PATH" or "~/.cursor exists"; the Windows command's
	// path; else what was looked for: "no gemini command, no ~/.gemini".
	How string
}

// Detect looks for every client of the table, in its order: one of its
// commands on env's PATH, else one of its folders, else, in WSL, its command
// on a Windows drive.
func Detect(env Env) []Found {
	var all []Found
	for _, c := range agents.Clients {
		all = append(all, env.find(c))
	}
	return all
}

func (env Env) find(c agents.Client) Found {
	windows := ""
	for _, name := range c.Commands {
		program, there := env.command(name)
		if program != "" {
			return Found{Client: c, Here: true, How: name + " on PATH"}
		}
		if windows == "" {
			windows = there
		}
	}
	// a folder here is of a client here, whose command this PATH lacks
	t := env.target()
	var dirs []string
	for _, d := range c.Dirs {
		dir := t.shown(d)
		if info, err := os.Stat(t.expand(d)); err == nil && info.IsDir() {
			return Found{Client: c, Here: true, How: dir + " exists"}
		}
		dirs = append(dirs, dir)
	}
	if windows != "" {
		return Found{Client: c, Windows: true, How: windows}
	}
	return Found{Client: c, How: "no " + strings.Join(c.Commands, " or ") + " command, no " + strings.Join(dirs, " or ")}
}

// command finds a client's command on env's PATH. In WSL that PATH has
// Windows' programs too: windows is one that only a Windows drive has, which
// is not to run from here.
func (env Env) command(name string) (program, windows string) {
	for _, dir := range filepath.SplitList(env.Path) {
		path, err := proc.LookPathIn(name, dir)
		switch {
		case err != nil:
		case !env.onWindowsDrive(path):
			return path, ""
		case windows == "":
			windows = path
		}
	}
	return "", windows
}

// Has tells whether a client's command is here to run (command).
func (env Env) Has(name string) bool {
	program, _ := env.command(name)
	return program != ""
}

// onWindowsDrive tells whether path, or what it leads to, is on a drive of
// the Windows beside WSL.
func (env Env) onWindowsDrive(path string) bool {
	return slices.ContainsFunc(env.WindowsDrives, func(drive string) bool { return links.Holds(drive, path) })
}

// LocalTarget is the target of the clients beside the Spiffa of env.
func LocalTarget(env Env) (Target, error) {
	in, err := open(context.Background(), env)
	if err != nil {
		return Target{}, err
	}
	return in.target()
}

// target is the target of the clients beside spiffa: they start it by the
// path that install gives the service (program), or, before an install put
// one there, this program by its own.
func (in *installer) target() (Target, error) {
	program, err := in.program()
	if err != nil {
		return Target{}, err
	}
	if _, err := os.Stat(program); err != nil {
		program = in.env.Server.Layout.Exe
	}
	t := in.env.target()
	t.Spiffa = program
	return t, nil
}

// target is the target of the clients beside the server of env, without the
// program they start. They run without SPIFFA_HOME and SPIFFA_PORT, so it
// names the ones that are not the defaults.
func (env Env) target() Target {
	t := Target{GOOS: env.OS, Home: env.Home, Getenv: env.Getenv, MCPURL: env.Server.URL() + "/mcp"}
	if home := env.Server.Home; home != config.DefaultHome(env.Home) {
		t.Vars = append(t.Vars, "SPIFFA_HOME="+home)
	}
	if port := env.Server.Port; port != config.DefaultPort {
		t.Vars = append(t.Vars, "SPIFFA_PORT="+strconv.Itoa(port))
	}
	return t
}

// ConnectOptions are the choices of one Connect.
type ConnectOptions struct {
	// Hook adds the session-start hook of a client that has one, or leaves
	// it out and takes back one that spiffa added. nil adds it where it is
	// the client's default (agents.Client.HookOn), or was added before.
	Hook *bool
	// Skill links the agents' skill where the client reads it; false leaves
	// the link out, and takes back the client's own.
	Skill bool
}

// Choice is what the user left out of a client. install.json keeps it, and
// install and a connect that names no client keep to it; a connect that names
// the client ends it.
type Choice struct {
	// Disconnected is spiffa disconnect's.
	Disconnected bool `json:"disconnected,omitempty"`
	// NoHook and NoSkill are --no-hook's and --no-skill's.
	NoHook  bool `json:"no_hook,omitempty"`
	NoSkill bool `json:"no_skill,omitempty"`
}

// What Connect gives a client, as Report names it.
const (
	partMCP   = "MCP server"
	partSkill = "skill"
	partHook  = "session-start hook"
)

// Failure is a part of a client's connection that did not work. The next
// install tries it again.
type Failure struct {
	Part string
	Err  error
}

// Report is what Connect did for one client.
type Report struct {
	Client agents.Client
	Found  Found
	// Done are the parts that are in place: "MCP server", "skill",
	// "session-start hook".
	Done []string
	// Print tells that the user is to add the MCP server, as spiffa connect
	// --print shows it.
	Print bool
	// Left is what keeps an MCP server named spiffa, which is not as Spiffa
	// wants it, from connecting the client, and what to do; "" when none is
	// there.
	Left string
	// Unsure tells that the client may be connected by that entry, in a way
	// that Spiffa does not know.
	Unsure bool
	// Yours is what the entry is by which the client is connected, when it is
	// the user's and not as Spiffa writes it: "an entry you changed", or "an
	// entry of your own"; else "".
	Yours string
	// Failed are the parts that did not work.
	Failed []Failure
	// Skill says whose the client's skill is, where it is another Spiffa's.
	Skill string
	// Choice is what the user left out.
	Choice Choice
	// file is the client's config, with ~, and asked that it was named.
	file  string
	asked bool
}

// Connected tells whether the client has an MCP entry that leads to this
// Spiffa: the one that Spiffa wants, or the user's.
func (r Report) Connected() bool { return slices.Contains(r.Done, partMCP) }

// Line is the report as one line.
func (r Report) Line() string {
	name, how, again := r.Client.Name, r.Found.How, "spiffa connect "+r.Client.ID
	yourself := "add Spiffa to " + r.file + " yourself: " + again + " --print."
	line := ""
	switch {
	case r.Choice.Disconnected:
		return name + ": skipped: you disconnected it. To connect it again: " + again + "."
	case r.Found.Windows:
		return name + ": on the Windows side (" + how + "); add Spiffa there yourself: " + again + " --print --windows."
	case !r.Found.Here && !r.asked:
		return name + ": skipped: not found (" + how + ")."
	case !r.Found.Here:
		return name + ": not found (" + how + "); " + yourself
	case r.Connected() && r.Yours != "":
		line = name + ": connected by " + r.Yours + " (" + strings.Join(r.Done, ", ") + "). " + again + " --print shows Spiffa's."
	case r.Connected():
		line = name + ": connected (" + strings.Join(r.Done, ", ") + ")."
	case len(r.Failed) > 0 && r.Failed[0].Part == partMCP:
		line = name + ": not connected."
	default:
		line = name + ": found (" + how + "); " + yourself
		switch {
		case r.Unsure:
			line = name + ": Spiffa cannot tell whether it is connected: " + r.Left + "."
		case r.Left != "":
			line = name + ": not connected: " + r.Left + "."
		}
		if slices.Contains(r.Done, partSkill) {
			line += " Skill linked."
		}
	}
	if r.Skill != "" {
		line += " " + r.Skill + "."
	}
	for _, f := range r.Failed {
		line += " No " + f.Part + ": " + strings.TrimSuffix(oneLine(f.Err), ".") + "."
	}
	if len(r.Failed) > 0 {
		line += " The next spiffa install tries again."
	}
	if r.Connected() && r.Choice.NoHook && r.Client.HookOn {
		line += " No session-start hook, as you chose; " + again + " --hook adds it."
	}
	if r.Choice.NoSkill {
		line += " No skill, as you chose; " + again + " links it."
	}
	return line
}

// CheckClients refuses an ID that is no client's of the table.
func CheckClients(ids []string) error {
	for _, id := range ids {
		if _, ok := agents.Lookup(id); !ok {
			return fmt.Errorf("unknown client %s (spiffa connect --list)", id)
		}
	}
	return nil
}

// Connect connects the clients ids, else every one found, to the Spiffa of
// env: each gets its MCP entry, the skill and the session-start hook, as the
// table, opts and the user's earlier choices say, and a line that tells what
// became of it. One that fails does not stop the others. install.json records
// each item, as Install's.
func Connect(ctx context.Context, env Env, ids []string, opts ConnectOptions) ([]Report, error) {
	if err := CheckClients(ids); err != nil {
		return nil, err
	}
	in, unlock, err := openLocked(ctx, env)
	if err != nil {
		return nil, err
	}
	defer unlock()
	return in.connect(ids, opts)
}

func (in *installer) connect(ids []string, opts ConnectOptions) ([]Report, error) {
	t, err := in.target()
	if err != nil {
		return nil, err
	}
	// every client's, so written once, when the first is here
	copied := sync.OnceValue(in.skillCopy)
	shared := sync.OnceValue(func() error { return in.sharedSkill(t) })
	var reports []Report
	for _, c := range agents.Clients {
		asked := slices.Contains(ids, c.ID)
		if ids != nil && !asked {
			continue
		}
		r := Report{Client: c, Found: in.env.find(c), file: t.shown(c.Config), asked: asked}
		if !r.Found.Here && in.hasItem(c.ID, kindAgentMCP, kindAgentTOML) {
			// what spiffa wrote for it is spiffa's to keep up
			r.Found = Found{Client: c, Here: true, How: "connected before"}
		}
		if r.Choice, err = in.choose(c.ID, r.Found.Here, asked, opts); err != nil {
			return reports, err
		}
		switch {
		case r.Choice.Disconnected:
		case r.Found.Here:
			in.connectClient(&r, t, opts, copied, shared)
		default:
			r.Print = asked && !r.Found.Windows
		}
		if err := in.ctx.Err(); err != nil {
			return reports, err
		}
		in.say("%s", r.Line())
		reports = append(reports, r)
	}
	return reports, nil
}

// hasItem tells whether install.json lists an item of the client of one of
// kinds.
func (in *installer) hasItem(client string, kinds ...string) bool {
	return slices.ContainsFunc(in.rec.Items, func(it Item) bool { return it.Client == client && slices.Contains(kinds, it.Kind) })
}

// choose is the user's choice for a client, as this connect leaves it: one
// that names the client ends the earlier one, and --hook, --no-hook and
// --no-skill make it anew for a client that is here.
func (in *installer) choose(id string, here, asked bool, opts ConnectOptions) (Choice, error) {
	choice := in.rec.Choices[id]
	if asked {
		choice = Choice{}
	}
	if here && !choice.Disconnected {
		if opts.Hook != nil {
			choice.NoHook = !*opts.Hook
		}
		choice.NoSkill = choice.NoSkill || !opts.Skill
	}
	return choice, in.setChoice(id, choice)
}

// setChoice records the user's choice for a client.
func (in *installer) setChoice(id string, choice Choice) error {
	if in.rec.Choices[id] == choice {
		return nil
	}
	if in.rec.Choices == nil {
		in.rec.Choices = map[string]Choice{}
	}
	in.rec.Choices[id] = choice
	if choice == (Choice{}) {
		delete(in.rec.Choices, id)
	}
	return in.save()
}

// connectClient connects the client of r, which is here. Each part that
// fails is in r.Failed, and the others go on; the hook is only for a client
// that has the MCP server.
func (in *installer) connectClient(r *Report, t Target, opts ConnectOptions, copied, shared func() error) {
	c := r.Client
	did := func(part string, there bool, err error) {
		switch {
		case err != nil:
			r.Failed = append(r.Failed, Failure{part, err})
		case there:
			r.Done = append(r.Done, part)
		}
	}
	var state mcpState
	var err error
	switch c.Method {
	case agents.OwnCommand:
		state, err = in.ownCommandMCP(c, t)
	case agents.TOMLTable:
		state, err = in.tomlTable(c, t)
	default:
		state, err = in.hasEntry(c, t)
	}
	did(partMCP, state.there, err)
	r.Left, r.Unsure, r.Yours = state.left, state.unsure, state.yours
	r.Print = err == nil && !state.there && state.left == ""
	if r.Choice.NoSkill {
		if err := in.takeBack(c.ID, kindLink); err != nil {
			r.Failed = append(r.Failed, Failure{partSkill, err})
		}
	} else {
		err := in.skill(c, t, copied, shared)
		if their, ok := errors.AsType[anothersLink](err); ok {
			r.Skill = their.Error() // it has the skill, by that one's link
		} else {
			did(partSkill, true, err)
		}
	}
	switch {
	case c.Hook == agents.NoHook || !t.runsSpiffa():
	case r.Choice.NoHook:
		if err := in.takeBack(c.ID, kindAgentHook); err != nil {
			r.Failed = append(r.Failed, Failure{partHook, err})
		}
	case r.Connected() && (c.HookOn || opts.Hook != nil || in.hasItem(c.ID, kindAgentHook)):
		// one that names the client asks for the hook anew
		there, err := in.hook(c, t, r.asked && opts.Hook != nil || in.anew)
		did(partHook, there, err)
	}
}

// takeBack removes the items of a client of kind, while they are as spiffa
// wrote them.
func (in *installer) takeBack(client, kind string) error {
	var failed []error
	for _, it := range slices.Backward(slices.Clone(in.rec.Items)) {
		if it.Client != client || it.Kind != kind {
			continue
		}
		err := in.remove(it)
		if err == nil {
			err = in.forget(it)
		}
		failed = append(failed, err)
	}
	return errors.Join(failed...)
}

// hasEntry tells whether the client's config has the entry that spiffa
// wants, or one that leads here all the same (judge), whoever wrote it, also
// where the table says it may be besides; else what keeps the first one
// named spiffa from that.
func (in *installer) hasEntry(c agents.Client, t Target) (state mcpState, err error) {
	entry, program, args, env := t.entry(c)
	for _, place := range append([]agents.Place{{Config: c.Config, Entry: c.Entry}}, c.Also...) {
		path, err := t.path(place.Config)
		if err != nil {
			return mcpState{}, err
		}
		if place.Entry == "" {
			// YAML, which spiffa only writes: the entry as --print has it
			_, block, _ := strings.Cut(gooseYAML(program, args, env), "\n")
			data, _ := os.ReadFile(path) // without a file it is not there
			if strings.Contains(strings.ReplaceAll(string(data), "\r\n", "\n"), "\n"+block) {
				return mcpState{there: true}, nil
			}
			continue
		}
		current, _, err := in.mcpEntry(path, place.Entry)
		if _, left := errors.AsType[leave](err); err != nil && !left {
			return mcpState{}, err
		}
		if current == nil {
			continue
		}
		if holds(current, entry) {
			return mcpState{there: true}, nil
		}
		found := in.yours(c, "its MCP server spiffa in "+t.shown(place.Config), mcpData(current), false)
		if found.there {
			return mcpState{there: true}, nil
		}
		if state.left == "" {
			state = found
		}
	}
	return state, nil
}

// skill has the client find the agents' skill: in the folder that most
// clients read, and in its own when it does not read that one.
func (in *installer) skill(c agents.Client, t Target, copied, shared func() error) error {
	if err := copied(); err != nil {
		return err
	}
	err := shared()
	if c.SkillDir == (agents.Paths{}) {
		return err
	}
	if their, ok := errors.AsType[anothersLink](err); ok {
		in.say("Left %s.", their)
	} else if err != nil {
		in.say("warning: %s", oneLine(err))
	}
	return in.linkSkill(c.ID, t, c.SkillDir)
}

// skillCopy writes the agents' skill, as this binary embeds it, to its one
// copy in the server's home, which every link to the skill names.
func (in *installer) skillCopy() error {
	dir := skills.Dir(in.env.Server.Home)
	if err := in.keep(Item{Kind: kindSkillCopy, Path: dir}); err != nil {
		return err
	}
	if _, err := skills.Write(dir); err != nil {
		return fmt.Errorf("writing the agents' skill to %s: %w", dir, err)
	}
	return nil
}

// removeSkillCopy removes the skill's copy, and its folder when that holds
// nothing else.
func (in *installer) removeSkillCopy() error {
	dir := skills.Dir(in.env.Server.Home)
	if err := os.RemoveAll(dir); err != nil {
		return err
	}
	_ = os.Remove(filepath.Dir(dir)) // not empty: it stays
	in.say("Removed the agents' skill in %s.", dir)
	return nil
}

// sharedSkill links the skill into ~/.agents/skills, and then takes back the
// link in Codex's own folder, which an earlier install made; unless that
// folder is the shared one, by a link of the user's, and the two are one
// link.
func (in *installer) sharedSkill(t Target) error {
	if err := in.linkSkill("", t, agents.AgentsSkills); err != nil {
		return err
	}
	it, ok := in.earlier(Item{Kind: kindLink, Path: filepath.Join(in.env.Home, ".codex", "skills", "spiffa")})
	if !ok {
		return nil
	}
	if current, err := links.Target(it.Path); err == nil && it.wrote(current) && !in.sharesPlace(it) {
		if err := os.Remove(it.Path); err != nil {
			return err
		}
		in.say("Removed ~/.codex/skills/spiffa: Codex reads the skill from ~/.agents/skills now.")
	}
	return in.forget(it)
}

// sharesPlace tells whether another link that install.json lists is the same
// one as it, through a folder that is a link to the other's.
func (in *installer) sharesPlace(it Item) bool {
	_, ok := in.samePlace(it)
	return ok
}

// samePlace is another link item of install.json that is the same link as it.
func (in *installer) samePlace(it Item) (Item, bool) {
	place := func(path string) string {
		if dir, err := links.Resolve(filepath.Dir(path)); err == nil {
			return filepath.Join(dir, filepath.Base(path))
		}
		return path
	}
	i := slices.IndexFunc(in.rec.Items, func(other Item) bool {
		return other.Kind == kindLink && other.Path != it.Path && place(other.Path) == place(it.Path)
	})
	if i < 0 {
		return Item{}, false
	}
	return in.rec.Items[i], true
}

// linkSkill links the skill's copy into the folder dir, for client.
func (in *installer) linkSkill(client string, t Target, dir agents.Paths) error {
	path, err := t.path(dir)
	if err != nil {
		return err
	}
	_, err = in.link(client, filepath.Join(path, "spiffa"), skills.Dir(in.env.Server.Home))
	return err
}

// Disconnect takes what Connect gave the clients ids back, the last written
// first, while it is still as spiffa wrote it, and records that the user wants
// none of it (Choice). The skill's copy and its link in ~/.agents/skills,
// which are every client's, stay until Uninstall. A client that fails does
// not stop the others, and what it has stays recorded.
func Disconnect(ctx context.Context, env Env, ids []string) error {
	if err := CheckClients(ids); err != nil {
		return err
	}
	in, unlock, err := openLocked(ctx, env)
	if err != nil {
		return err
	}
	defer unlock()
	var failed []error
	for _, id := range ids {
		c, _ := agents.Lookup(id)
		if err := in.setChoice(id, Choice{Disconnected: true}); err != nil {
			return err
		}
		in.sayTheirs(func(it Item) bool { return it.Client == id })
		items := slices.DeleteFunc(slices.Clone(in.rec.Items), func(it Item) bool { return it.Client != id })
		var bad error
		for _, it := range slices.Backward(items) {
			err := in.remove(it)
			if err == nil {
				err = in.forget(it)
			}
			if err := ctx.Err(); err != nil {
				return err
			}
			bad = errors.Join(bad, err)
		}
		switch {
		case bad != nil:
			failed = append(failed, fmt.Errorf("%s: %w", c.Name, bad))
		case len(items) == 0:
			in.say("%s: nothing to disconnect. spiffa install leaves it out from now on.", c.Name)
		default:
			in.say("%s: disconnected, and spiffa install leaves it out from now on.", c.Name)
		}
	}
	return errors.Join(failed...)
}

// State is what Spiffa knows of a client without changing anything.
type State struct {
	Found
	// Connected tells that the client has an MCP entry that leads to this
	// Spiffa, or the one an earlier install wrote.
	Connected bool
	// Unsure tells that it has one of which Spiffa cannot tell.
	Unsure bool
	// Disconnected tells that the user disconnected it.
	Disconnected bool
}

// States are every client of the table, in its order.
func States(ctx context.Context, env Env) ([]State, error) {
	in, err := open(ctx, env)
	if err != nil {
		return nil, err
	}
	t, err := in.target()
	if err != nil {
		return nil, err
	}
	var states []State
	for _, f := range Detect(env) {
		s := State{Found: f, Disconnected: in.rec.Choices[f.Client.ID].Disconnected}
		state, err := in.mcpStateOf(f.Client, t)
		if err != nil {
			return nil, err
		}
		s.Connected, s.Unsure = state.there, state.unsure
		states = append(states, s)
	}
	return states, nil
}

// mcpStateOf is the state of a client's MCP entry, as connect finds it.
func (in *installer) mcpStateOf(c agents.Client, t Target) (mcpState, error) {
	path, err := t.path(c.Config)
	if err != nil {
		return mcpState{}, nil // no file of its own here
	}
	if c.Method != agents.TOMLTable {
		state, err := in.hasEntry(c, t)
		if state.there || err != nil || c.Method != agents.OwnCommand {
			return state, err
		}
		current, _, err := in.mcpEntry(path, c.Entry)
		if it, recorded := in.earlier(Item{Kind: kindAgentMCP, Path: path}); err == nil && recorded && it.wroteEntry(current) {
			return mcpState{there: true}, nil
		}
		return state, nil
	}
	s, err := readSettings(in.ctx, path, tomlFormat)
	if err != nil {
		return mcpState{}, nil // a link that leads nowhere, or not to be read
	}
	text := string(s.data)
	current, found, err := codexEntry(text)
	if err != nil || !found {
		return mcpState{}, nil
	}
	it, recorded := in.earlier(Item{Kind: kindAgentTOML, Path: path})
	if holdsTable(current, t.codexTable(t.runsSpiffa())) ||
		recorded && (isCodexTable(text, current, it.Content) || it.Pending != "" && isCodexTable(text, current, it.Pending)) {
		return mcpState{there: true}, nil
	}
	entry, _ := current.(map[string]any)
	return in.yours(c, "its [mcp_servers.spiffa] in "+t.shown(c.Config), entry, recorded), nil
}

// migrateItems gives the items that Spiffa 0.2.4 wrote for Claude Code and
// Codex their kinds and their client. Only what saves install.json next
// writes them so.
func migrateItems(items []Item) []Item {
	for i, it := range items {
		switch it.Kind {
		case "claude-mcp":
			items[i].Kind, items[i].Client = kindAgentMCP, "claude-code"
		case "claude-hook":
			items[i].Kind, items[i].Client = kindAgentHook, "claude-code"
		case "codex-mcp":
			items[i].Kind, items[i].Client = kindAgentTOML, "codex"
		case kindLink:
			path := filepath.ToSlash(it.Path)
			switch {
			case it.Client != "":
			case strings.HasSuffix(path, "/.claude/skills/spiffa"):
				items[i].Client = "claude-code"
			case strings.HasSuffix(path, "/.codex/skills/spiffa"):
				items[i].Client = "codex"
			}
		}
	}
	return items
}
