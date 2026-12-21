package install

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/spiffa/spiffa/internal/config"
	"github.com/spiffa/spiffa/internal/links"
	"github.com/spiffa/spiffa/internal/proc"
	"github.com/spiffa/spiffa/internal/store"
	"github.com/spiffa/spiffa/internal/svc"
	"github.com/spiffa/spiffa/skills"
)

// The install.json of a home that was copied, as for a backup, lists what the
// first one's install wrote; that of a home that was moved, what its own did,
// for the folder it was in. So what install.json lists is this home's only
// while no other Spiffa's is: what each item leads to tells whose it is, and
// whether a Spiffa is there (lives).
//
// One case nothing tells from a move: a home was copied, and the first one
// was then moved, so that no Spiffa is where the copy's items lead. The copy
// takes them for its own, as the first one would, whichever is there first.

// theirItem is an item of install.json that is another Spiffa's.
type theirItem struct {
	Item
	// home is that one's.
	home string
	// shared tells that the item names no home: the other one uses it too.
	shared bool
}

func (it theirItem) String() string {
	what := it.Path
	switch it.Kind {
	case kindTask:
		what = fmt.Sprintf("the Windows task %q", it.Path)
	case kindUserPath:
		what = it.Content + " on your PATH"
	case kindWSLConfig:
		what = "[" + it.Section + "] of " + it.Path
	case kindAgentMCP, kindAgentTOML:
		what = "the MCP server spiffa in " + it.Path
	case kindAgentHook:
		what = "the SessionStart hook in " + it.Path
	}
	if it.shared {
		return what + ": the Spiffa of " + it.home + " uses it too"
	}
	return what + ": it is the one of the Spiffa of " + it.home
}

// setTheirsApart takes the items that are another Spiffa's out of the record
// into in.theirs, where nothing but save and who tells of them looks: to
// everything else they were there before this Spiffa.
func (in *installer) setTheirsApart() {
	var ours []Item
	for _, it := range in.rec.Items {
		if home, shared := in.whose(it); home != "" {
			in.theirs = append(in.theirs, theirItem{it, home, shared})
		} else {
			ours = append(ours, it)
		}
	}
	in.rec.Items = ours
}

// unlisted is the service of this home's by its job's name, the server's or
// the quick tunnel's, where install.json does not list it, as where a backup of
// the home was restored, or the file was lost: the one in the file that install
// writes, or with ask in the one that the manager has. The tunnel's is known by
// this home's settings file in its command, which nobody else writes; the
// server's by its home, and by what it runs, as the user may have written one.
// Any other of the name is somebody else's.
func (in *installer) unlisted(job string, ask bool) (Item, bool) {
	units, agents := in.env.ConfigHome, in.env.LaunchAgents
	if user, err := os.UserHomeDir(); err == nil {
		units = cmp.Or(units, os.Getenv("XDG_CONFIG_HOME"), filepath.Join(user, ".config"))
		agents = cmp.Or(agents, filepath.Join(user, "Library", "LaunchAgents"))
	}
	label := launchdLabel
	if job == tunnelJobName {
		label = launchdTunnelLabel
	}
	for _, it := range []Item{
		{Kind: kindUnit, Path: filepath.Join(units, "systemd", "user", job+".service")},
		{Kind: kindLaunchd, Path: filepath.Join(agents, label+".plist")},
	} {
		files := []string{it.Path}
		if ask {
			if file := in.unmoved(it).ManagersFile(in.ctx); file != "" && file != it.Path {
				files = append(files, file)
			}
		}
		for _, file := range files {
			it.Path = file
			s := in.unmoved(it)
			text, err := os.ReadFile(file)
			args, _ := s.Kind.Arguments(file)
			if err != nil || len(args) == 0 {
				continue
			}
			if job == tunnelJobName && s.HasConfig(file) ||
				job == serverJobName && slices.Contains(args[1:], "serve") && links.Same(s.Named(), in.env.Server.Home) {
				it.Content = string(text)
				if job == serverJobName {
					it.Program = args[0]
				}
				return it, true
			}
		}
	}
	return Item{}, false
}

// takeTunnelIn has the quick tunnel's service among the items where it is this
// home's and install.json does not list it (unlisted). It is that which runs
// the tunnel then, whatever install.json says does.
func (in *installer) takeTunnelIn(ask bool) {
	if it, ok := in.tunnelItem(); ok && it.Kind != kindProcess {
		return
	}
	if it, ok := in.unlisted(tunnelJobName, ask); ok {
		in.rec.Items = append(slices.DeleteFunc(in.rec.Items, isTunnel), it)
		in.found = true
	}
}

// whose is the home of the other Spiffa that it is of, "" for this one's: the
// one it leads to while a Spiffa lives there, or, of an item that names no
// home, one that uses it too (shared).
func (in *installer) whose(it Item) (home string, shared bool) {
	if it.Kind == kindSkillCopy || it.Kind == kindProcess {
		return "", false // in this home, or known by it
	}
	if home := in.leadsTo(it); home != "" {
		if links.Same(home, in.env.Server.Home) || !in.lives(home) {
			return "", false
		}
		return in.called(home), false
	}
	for _, home := range in.others() {
		if in.uses(home, it) {
			return home, true
		}
	}
	return "", false
}

// leadsTo is the home that it leads to, as it was written: the standard one
// for a service or a client's entry that names none, "" for an item that has
// nothing to do with one, such as the program's link.
func (in *installer) leadsTo(it Item) string {
	switch it.Kind {
	case kindUnit, kindLaunchd:
		return in.unmoved(it).Named() // a file that is gone leads nowhere
	case kindLink:
		if home := filepath.Dir(filepath.Dir(it.Content)); skills.Dir(home) == it.Content {
			return home
		}
	case kindAgentMCP, kindAgentHook:
		var entry any
		if json.Unmarshal([]byte(it.Content), &entry) == nil {
			return orStandard(homeNamed(entry), in.standard())
		}
	case kindAgentTOML:
		if entry, found, err := codexEntry(it.Content); err == nil && found {
			return orStandard(homeNamed(entry), in.standard())
		}
	case kindTask:
		if it.Path == nativeTaskName && in.env.userEnv != nil {
			// it starts the Spiffa of the user's own variables
			home, _, _, _ := in.env.userEnv.get("SPIFFA_HOME")
			return orStandard(home, in.standard())
		}
	}
	return ""
}

func orStandard(home, standard string) string {
	if home == "" {
		return standard
	}
	return home
}

// standard is the home of a Spiffa that is told none.
func (in *installer) standard() string {
	user := in.env.Home
	if user == "" {
		user, _ = os.UserHomeDir()
	}
	if user == "" {
		return ""
	}
	return config.DefaultHome(user)
}

// homeNamed is the SPIFFA_HOME that a client's entry gives spiffa, as spiffa
// writes it: a field of the entry's variables, a word of its arguments, or a
// word of a command line; "" for none.
func homeNamed(entry any) string {
	const name = "SPIFFA_HOME"
	switch entry := entry.(type) {
	case string:
		if home, ok := strings.CutPrefix(entry, name+"="); ok {
			return home
		}
		words, ok := shellWords(entry, false)
		if !ok {
			return ""
		}
		for _, word := range words {
			if home, ok := strings.CutPrefix(word, name+"="); ok {
				return home
			}
		}
	case []any:
		for _, e := range entry {
			if home := homeNamed(e); home != "" {
				return home
			}
		}
	case map[string]any:
		if home, _ := entry[name].(string); home != "" {
			return home
		}
		for _, e := range entry {
			if home := homeNamed(e); home != "" {
				return home
			}
		}
	}
	return ""
}

// others are the homes of the other Spiffas that this one knows of: the
// standard one, and those that its items lead to.
func (in *installer) others() []string {
	var homes []string
	add := func(home string) {
		if home != "" && !links.Same(home, in.env.Server.Home) && !slices.ContainsFunc(homes, func(other string) bool { return links.Same(other, home) }) && in.lives(home) {
			homes = append(homes, home)
		}
	}
	add(in.standard())
	for _, it := range in.rec.Items {
		add(in.leadsTo(it))
	}
	for _, it := range in.theirs {
		add(it.home)
	}
	if s, home := in.servedHome(); s.File != "" {
		add(home)
	}
	return homes
}

// uses tells whether the Spiffa of home uses it, an item that names no home:
// its install.json lists it, or something that it runs; without one, whose
// install this record is a copy of uses all of it.
func (in *installer) uses(home string, it Item) bool {
	its, err := recordIn(home)
	if err != nil {
		_, served := in.servedHome()
		return served != "" && links.Same(served, home)
	}
	return slices.ContainsFunc(its.Items, func(other Item) bool {
		return other.same(it) && (it.Kind != kindUserPath || sameFolder(other.Content, it.Content)) ||
			it.Kind == kindLink && (other.Program == it.Path || strings.Contains(other.Content, it.Path))
	})
}

// linkedBy is the home of the other Spiffa whose install made the link at path,
// "" for none: the skill's leads into that home, and the program's is in its
// install.json, as it is now.
func (in *installer) linkedBy(path string) string {
	current, err := links.Target(path)
	if err != nil {
		return ""
	}
	it := Item{Kind: kindLink, Path: path, Content: current}
	if home := in.leadsTo(it); home != "" && !links.Same(home, in.env.Server.Home) && in.lives(home) {
		return home
	}
	for _, their := range in.theirs {
		if their.same(it) && their.wrote(current) {
			return their.home
		}
	}
	for _, home := range in.others() {
		its, err := recordIn(home)
		if err == nil && slices.ContainsFunc(its.Items, func(other Item) bool { return other.same(it) && other.wrote(current) }) {
			return home
		}
	}
	return ""
}

// anothersLink is a link of another Spiffa's, of home, where this one would
// have its own.
type anothersLink struct{ path, home string }

func (e anothersLink) Error() string {
	return e.path + " is the one of the Spiffa of " + e.home + ", and stays"
}

// recordIn is the install.json of the Spiffa in home.
func recordIn(home string) (its record, err error) {
	data, err := os.ReadFile(filepath.Join(home, "install.json"))
	if err == nil {
		err = json.Unmarshal(data, &its)
	}
	return its, err
}

// lives tells whether a Spiffa is in the folder home, which is not this one's:
// so it is while the service's server there runs, whatever became of the
// folder's name (servesAnother). An empty one, as the service makes one that
// starts after its home was moved, does not count once the user said so
// (Env.TakeService).
func (in *installer) lives(home string) bool {
	for known, lives := range in.homes {
		if links.Same(known, home) {
			return lives
		}
	}
	lives := spiffaIn(home)
	if lives && in.isEmpty(home) {
		in.empty = home
		lives = !in.env.TakeService
	}
	if !lives {
		lives = in.servesAnother(home)
	}
	if in.homes == nil {
		in.homes = map[string]bool{}
	}
	in.homes[home] = lives
	return lives
}

// called is the name that home was first asked for by (lives), and the user is
// told of it by: the quick tunnel's service has it by the one that the system
// has for it, which is another where a link leads there.
func (in *installer) called(home string) string {
	for known := range in.homes {
		if links.Same(known, home) {
			return known
		}
	}
	return home
}

// empties tells whether home is the one of the empty Spiffa (lives).
func (in *installer) empties(home string) bool { return in.empty != "" && links.Same(home, in.empty) }

// spiffaIn tells whether a Spiffa's files are in the folder home: its
// database, or the record of its install, which comes first. Either may be a
// link that leads nowhere just now, and so may the folder: what cannot be
// looked at is taken to be there.
func spiffaIn(home string) bool {
	if info, err := os.Lstat(home); err == nil && links.Is(info) {
		if _, err := os.Stat(home); err != nil {
			return true
		}
	}
	for _, name := range []string{"spiffa.db", "install.json"} {
		if _, err := os.Lstat(filepath.Join(home, name)); !errors.Is(err, fs.ErrNotExist) {
			return true
		}
	}
	return false
}

// isEmpty tells whether the Spiffa in home is one that this home's service
// made, and nobody used: that service's file, which this home's install
// wrote, names the folder, where no install was and the database holds
// nothing of a user's (store.Unused).
func (in *installer) isEmpty(home string) bool {
	if s, served := in.servedHome(); s.File == "" || !in.wroteFile(s) || !links.Same(served, home) {
		return false
	}
	if _, err := os.Lstat(filepath.Join(home, "install.json")); !errors.Is(err, fs.ErrNotExist) {
		return false
	}
	unused, err := store.Unused(in.ctx, home)
	return err == nil && unused
}

// servesAnother tells whether the service whose file names home runs a server
// now that is not this home's. A server holds the lock of its home, also when
// the folder has another name by now than it was started with; so it is this
// one's only while it holds this home's lock, or that of an empty one which
// is to make way (lives).
func (in *installer) servesAnother(home string) bool {
	s, served := in.servedHome()
	if s.File == "" || !links.Same(served, home) {
		return false
	}
	pid, err := s.PID(in.ctx)
	if err != nil {
		// the manager is out of reach from here: whoever answers tells
		if in.env.ServerPID == nil {
			return true
		}
		pid = in.env.ServerPID(in.ctx)
	}
	if pid == 0 {
		return false
	}
	return !proc.HasOpen(pid, filepath.Join(in.env.Server.Home, "lock")) &&
		(!in.empties(home) || !proc.HasOpen(pid, filepath.Join(home, "lock")))
}

// servedHome is the service that runs a Spiffa's server for this user, as
// install.json lists it, else where install writes it, and the home that its
// file names; the zero ones without such a file.
func (in *installer) servedHome() (s svc.Service, home string) {
	items := slices.Clone(in.rec.Items)
	for _, it := range in.theirs {
		items = append(items, it.Item)
	}
	if in.env.ConfigHome != "" {
		items = append(items, Item{Kind: kindUnit, Path: filepath.Join(in.env.ConfigHome, "systemd", "user", serverUnit)})
	}
	if in.env.LaunchAgents != "" {
		items = append(items, Item{Kind: kindLaunchd, Path: filepath.Join(in.env.LaunchAgents, launchdLabel+".plist")})
	}
	for _, it := range items {
		if it.Kind != kindUnit && it.Kind != kindLaunchd {
			continue
		}
		s := in.unmoved(it)
		if s.Name != serverUnit && s.Name != launchdLabel {
			continue
		}
		if variables, err := s.Kind.Variables(s.File); err == nil {
			return s, orStandard(variables["SPIFFA_HOME"], s.Standard)
		}
	}
	return svc.Service{}, ""
}

// wroteFile tells whether a file that tells whose s is, its own or for the
// quick tunnel's the server's beside it, is as this home's install wrote it,
// as install.json has it.
func (in *installer) wroteFile(s svc.Service) bool {
	kind := kindUnit
	if s.Kind == svc.Launchd {
		kind = kindLaunchd
	}
	return slices.ContainsFunc([]string{s.File, s.NamedIn}, func(file string) bool {
		text, err := os.ReadFile(file)
		if err != nil {
			return false
		}
		wrote := func(it Item) bool { return it.Kind == kind && it.Path == file && it.wrote(string(text)) }
		return slices.ContainsFunc(in.rec.Items, wrote) || slices.ContainsFunc(in.theirs, func(it theirItem) bool { return wrote(it.Item) })
	})
}

// sayTheirs says of the items of theirs that which picks that they stay, and
// whose they are.
func (in *installer) sayTheirs(which func(Item) bool) {
	empty := false
	for _, it := range in.theirs {
		if which(it.Item) {
			in.say("Left %s.", it)
			empty = empty || in.empties(it.home)
		}
	}
	if empty {
		in.say("%s", in.emptyWords())
	}
}

// emptyWords say what there is to know of the empty Spiffa where this home was.
func (in *installer) emptyWords() string {
	return "The Spiffa of " + in.empty + " is empty, as one is that the service makes when it starts after its home was moved: " +
		"spiffa install --take-service has the service run this one instead, and leaves that folder as it is."
}
