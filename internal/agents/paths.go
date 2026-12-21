package agents

import (
	"regexp"
	"slices"
	"strings"
)

// Paths is a path template per OS. Expand reads its three forms: a leading
// ~, ${NAME:-default} and %NAME%.
type Paths struct{ Linux, Darwin, Windows string }

// For is the template for goos (a runtime.GOOS); Linux's for any other
// Unix.
func (p Paths) For(goos string) string {
	switch goos {
	case "darwin":
		return p.Darwin
	case "windows":
		return p.Windows
	}
	return p.Linux
}

// same is one template on every OS.
func same(template string) Paths {
	return Paths{Linux: template, Darwin: template, Windows: template}
}

// variable is one of the two forms of a variable in a template:
// ${NAME:-default} (1: NAME, 2: default) or %NAME% (3: NAME).
var variable = regexp.MustCompile(`\$\{([A-Za-z_][A-Za-z0-9_]*):-([^}]*)\}|%([A-Za-z_][A-Za-z0-9_]*)%`)

// Expand fills in a template for the user whose home is home:
//   - a leading ~/ (or ~\), or ~ alone, is home;
//   - ${NAME:-default} is getenv(NAME) when that is not empty, else
//     default, a template of its own;
//   - %NAME% is getenv(NAME); an unset one stays as written, so a Windows
//     template printed from WSL reads as the user's own.
//
// With no home, ~ stays as written too. A variable's value is used as it
// is, never read again for templates.
func Expand(template, home string, getenv func(string) string) string {
	template = tilde(template, home)
	return variable.ReplaceAllStringFunc(template, func(m string) string {
		sub := variable.FindStringSubmatch(m)
		if name := sub[3]; name != "" {
			if v := getenv(name); v != "" {
				return v
			}
			return m
		}
		if v := getenv(sub[1]); v != "" {
			return v
		}
		return Expand(sub[2], home, getenv)
	})
}

// MovedTo is the variable, and its value, by which a client finds its file
// at path, where template starts with ${NAME:-default}: the value is "", for
// a variable that is not to be set, where path is the default's. It is how a
// client's command is run on a file that an earlier environment named. ok is
// false for a template without one, and for a path it cannot lead to.
func MovedTo(template, path, home string, getenv func(string) string) (name, value string, ok bool) {
	m := variable.FindStringSubmatchIndex(template)
	if m == nil || m[0] != 0 || m[2] < 0 {
		return "", "", false
	}
	slashes := func(path string) string { return strings.ReplaceAll(path, `\`, "/") }
	name = template[m[2]:m[3]]
	atHome := Expand(template, home, func(n string) string {
		if n == name {
			return ""
		}
		return getenv(n)
	})
	if slashes(atHome) == slashes(path) {
		return name, "", true
	}
	rest := slashes(template[m[1]:])
	if !strings.HasSuffix(slashes(path), rest) || len(path) == len(rest) {
		return "", "", false
	}
	return name, path[:len(path)-len(rest)], true
}

// tilde puts home in place of a leading ~/ or ~\, or of ~ alone.
func tilde(path, home string) string {
	if home != "" && (path == "~" || strings.HasPrefix(path, "~/") || strings.HasPrefix(path, `~\`)) {
		return home + path[1:]
	}
	return path
}

// paths are every path template of the client.
func (c Client) paths() []Paths {
	return append([]Paths{c.Config, c.SkillDir, c.HookFile}, c.Dirs...)
}

// PathEnv is every variable the path templates read (APPDATA,
// CLAUDE_CONFIG_DIR, CLINE_MCP_SETTINGS_PATH, CODEX_HOME, COPILOT_HOME,
// USERPROFILE, XDG_CONFIG_HOME), sorted, each once: a test
// blanks them, so that a client's home from an outer session never points
// it at a live config.
func PathEnv() []string {
	all := []Paths{AgentsSkills}
	for _, c := range Clients {
		all = append(all, c.paths()...)
	}
	var names []string
	for _, p := range all {
		for _, t := range []string{p.Linux, p.Darwin, p.Windows} {
			for _, sub := range variable.FindAllStringSubmatch(t, -1) {
				names = append(names, sub[1]+sub[3])
				for _, inner := range variable.FindAllStringSubmatch(sub[2], -1) {
					names = append(names, inner[1]+inner[3])
				}
			}
		}
	}
	slices.Sort(names)
	return slices.Compact(names)
}
