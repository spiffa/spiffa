package projectfile

import (
	"cmp"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strings"

	"github.com/spiffa/spiffa/internal/config"
	"github.com/spiffa/spiffa/internal/links"
)

// Relative are the roots and profile paths of s that are relative to the
// checkout they resolve against (Resolve): neither absolute nor in ~.
func (s Settings) Relative() []string {
	var out []string
	relative := func(p string) bool { return p != "" && p != "~" && !strings.HasPrefix(p, "~/") && !filepath.IsAbs(p) }
	for _, r := range s.Roots {
		if relative(r) {
			out = append(out, r)
		}
	}
	for _, id := range slices.Sorted(maps.Keys(s.Profiles)) {
		if p := s.Profiles[id].Path; relative(p) {
			out = append(out, p)
		}
	}
	return out
}

// CheckRoots refuses settings a root of which, resolved against main and
// home (Resolve), is spiffaHome, Spiffa's home, holds it or is inside it
// (config.Overlaps): Spiffa's home is never publishable. A root that
// cannot be resolved is left to the callers that resolve it. One on the
// network that Spiffa may not look at (mayLook) is judged by its name alone,
// until the owner allows the settings (allowed).
func (s Settings) CheckRoots(main, home, spiffaHome string, allowed bool) error {
	for _, r := range s.Roots {
		root, err := Resolve(main, home, r)
		if err != nil {
			continue
		}
		overlaps := links.Inside(root, spiffaHome) || links.Inside(spiffaHome, root)
		if !overlaps && (allowed || mayLook(root, main, home)) {
			overlaps = config.Overlaps(root, spiffaHome)
		}
		if overlaps {
			return fmt.Errorf("%s: roots: %s is Spiffa's home %s, holds it or is inside it, and Spiffa's home is never publishable: "+
				"give a folder beside it", FileName, r, spiffaHome)
		}
	}
	return nil
}

// Widening is an effect of a change of settings that widens what agents
// can do: a new root (Kind "root", Change "new"), or a profile (Kind
// "profile") that is new, whose command changed or whose folder moved
// (Change "new", "command" or "folder").
type Widening struct {
	Kind    string `json:"kind"`    // "root" or "profile"
	Root    string `json:"root"`    // resolved, for a root
	Profile string `json:"profile"` // id, for a profile
	Change  string `json:"change"`  // "new", "command" or "folder"
}

// Widens lists what after widens over before: each resolved root after has
// and before has not, each new profile, each profile whose build, args or
// form changed (command) and each whose resolved path changed (folder).
// Roots come first, by path, then profiles, by id.
func Widens(before, after Settings, main, home string) ([]Widening, error) {
	had := map[string]bool{}
	for _, r := range before.Roots {
		root, err := Resolve(main, home, r)
		if err != nil {
			return nil, err
		}
		had[root] = true
	}
	var roots []Widening
	for _, r := range after.Roots {
		root, err := Resolve(main, home, r)
		if err != nil {
			return nil, err
		}
		if !had[root] {
			had[root] = true
			roots = append(roots, Widening{Kind: "root", Root: root, Change: "new"})
		}
	}
	slices.SortFunc(roots, func(a, b Widening) int { return cmp.Compare(a.Root, b.Root) })

	var profiles []Widening
	for _, id := range slices.Sorted(maps.Keys(after.Profiles)) {
		p := after.Profiles[id]
		old, ok := before.Profiles[id]
		if !ok {
			profiles = append(profiles, Widening{Kind: "profile", Profile: id, Change: "new"})
			continue
		}
		if !slices.Equal(old.Build, p.Build) || !maps.Equal(old.Args, p.Args) || old.Form != p.Form {
			profiles = append(profiles, Widening{Kind: "profile", Profile: id, Change: "command"})
		}
		oldPath, err := Resolve(main, home, old.Path)
		if err != nil {
			return nil, err
		}
		path, err := Resolve(main, home, p.Path)
		if err != nil {
			return nil, err
		}
		if oldPath != path {
			profiles = append(profiles, Widening{Kind: "profile", Profile: id, Change: "folder"})
		}
	}
	return append(roots, profiles...), nil
}
