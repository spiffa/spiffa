package install

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/spiffa/spiffa/internal/proc"
)

// serviceProgram is a program the server runs, and the argument that has it
// print its version and end.
type serviceProgram struct{ name, version string }

// servicePrograms are the programs the server and the tools it runs find on
// the PATH.
var servicePrograms = []serviceProgram{{"git", "--version"}, {"node", "--version"}, {"npm", "--version"},
	{"ffmpeg", "-version"}, {"ffprobe", "-version"}, {"cloudflared", "--version"}}

// servicePath is the PATH of the service, whose own is short: the folders
// where install finds servicePrograms, then ~/.local/bin, then the system's
// (Env.SystemFolders). A service outlives the window install ran in, so
// nothing else of install's PATH is in it, and no folder of a session: one
// that is, or leads, under a temporary folder (Env.Temporary) is passed
// over, and one that leads from there to a folder that stays, as a version
// manager makes for each shell, is named by that folder. Each program is
// the one install found: no folder comes before another's program and has
// one of that name too. So the PATH is the same from any shell that finds
// the same programs.
func (in *installer) servicePath() string {
	found := map[string]string{} // a program → its folder
	var folders []string
	for _, p := range servicePrograms {
		if dir := in.programFolder(p.name); dir != "" {
			found[p.name] = dir
			if !slices.Contains(folders, dir) {
				folders = append(folders, dir)
			}
		}
	}
	var path []string
	for len(folders) > 0 {
		// the first folder that hides no program of the others
		i := max(0, slices.IndexFunc(folders, func(dir string) bool {
			for name, its := range found {
				if its != dir && slices.Contains(folders, its) && has(dir, name) {
					return false
				}
			}
			return true
		}))
		path = append(path, folders[i])
		folders = slices.Delete(folders, i, i+1)
	}
	for _, dir := range append([]string{filepath.Join(in.env.Home, ".local", "bin")}, in.env.SystemFolders...) {
		if !slices.Contains(path, dir) {
			path = append(path, dir)
		}
	}
	return strings.Join(path, string(os.PathListSeparator))
}

// programFolder is the folder of the program name on install's PATH that
// the service is to find it in (servicePath), or "".
func (in *installer) programFolder(name string) string {
	for _, dir := range filepath.SplitList(in.env.Path) {
		if !filepath.IsAbs(dir) || !has(dir, name) {
			continue
		}
		real, err := filepath.EvalSymlinks(dir)
		if err != nil || in.temporary(real) {
			continue
		}
		if in.temporary(dir) {
			return real
		}
		return filepath.Clean(dir)
	}
	return ""
}

// has tells whether the folder dir has the program name.
func has(dir, name string) bool {
	_, err := proc.LookPathIn(name, dir)
	return err == nil
}

// temporary tells whether path is in a folder whose files do not stay.
func (in *installer) temporary(path string) bool {
	return isTemporary(path, in.env.Temporary)
}

// isTemporary tells whether path is in one of the folders temporary.
func isTemporary(path string, temporary []string) bool {
	return slices.ContainsFunc(temporary, func(dir string) bool {
		if within(dir, path) {
			return true
		}
		real, err := filepath.EvalSymlinks(dir)
		return err == nil && within(real, path)
	})
}

// within tells whether path is dir or in it, by their names.
func within(dir, path string) bool {
	rel, err := filepath.Rel(dir, path)
	return err == nil && (rel == "." || filepath.IsLocal(rel))
}

// versionTimeout bounds each program checkServicePath runs.
const versionTimeout = 20 * time.Second

// checkServicePath tells of the programs the service will not find, or not
// be able to run, though install's window does: one that only a temporary
// folder has, and one such as a version manager's shim that runs another
// program, which the service's PATH lacks. Install goes on: Spiffa works
// without what they do.
func (in *installer) checkServicePath() error {
	path, local := in.servicePath(), filepath.Join(in.env.Home, ".local", "bin")
	for _, p := range servicePrograms {
		ours, err := proc.LookPathIn(p.name, in.env.Path)
		if err != nil {
			continue
		}
		its, err := proc.LookPathIn(p.name, path)
		if err != nil {
			in.say("The service will not find %s: it is only in %s here, a temporary folder. Install it, or link it into %s, and install again.", p.name, filepath.Dir(ours), local)
			continue
		}
		if err := in.runsOn(path, its, p.version); err != nil && in.runsOn(in.env.Path, its, p.version) == nil {
			in.say("The service will not be able to run %s: it runs another program, which is on your PATH and not on the service's (%s). Link what it runs into %s, and install again.", its, oneLine(err), local)
		}
	}
	return nil
}

// runsOn runs program with arg as a service on path would: with little of
// this window's environment.
func (in *installer) runsOn(path, program, arg string) error {
	ctx, cancel := context.WithTimeout(in.ctx, versionTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, program, arg)
	cmd.Dir = in.env.Home
	for _, name := range []string{"HOME", "USER", "LOGNAME", "SHELL", "LANG"} {
		if value := os.Getenv(name); value != "" {
			cmd.Env = append(cmd.Env, name+"="+value)
		}
	}
	cmd.Env = append(cmd.Env, "PATH="+path)
	out, err := output(cmd)
	if said, _, _ := strings.Cut(strings.TrimSpace(string(out)), "\n"); err != nil && said != "" {
		return fmt.Errorf("%w: %s", err, said)
	}
	return err
}
