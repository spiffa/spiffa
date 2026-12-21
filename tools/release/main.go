// Command release holds the steps of a Spiffa release that the release
// workflow and a maintainer's local dry run share, run from the repository's
// root as go run ./tools/release <command>. It imports nothing of Spiffa's
// own packages.
//
// It exits 0 when the step succeeds, 1 when it fails and 2 on a usage error,
// with each error on stderr as "release: ...".
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"regexp"
	"strings"
)

const usage = `usage: go run ./tools/release <command> [arguments]

  notes VERSION [--repo OWNER/NAME]
      writes VERSION's release notes to stdout: CHANGELOG.md's "## VERSION"
      section, its relative links made absolute into the repository at the
      tag vVERSION. The repository is --repo, else GITHUB_REPOSITORY, else
      the one git's remote origin names.

  preflight --version V [--github [--publish]] [--output FILE]
      checks that this checkout can release V: the Makefile's VERSION and
      CHANGELOG.md's newest section are V's. With --github it also checks that
      GITHUB_REF is main and that GitHub has no tag vV and no release of it;
      with --publish, for a run that makes the release and not only a draft,
      that nothing is left under "## Unreleased". --output appends
      version=V and prerelease=true or false to FILE.

  verify --version V [--macos] [--dir DIR] [--cli DIR] [--page FILE] [--lock FILE]
      checks the files of a release before anyone gets them, and tells every
      problem. --cli is the folder where make dist wrote the binaries that
      the .dmg and the .exe carry: each must be built for its own system,
      without cgo, and hold --page (web/dist/index.html) and --lock
      (derive/package-lock.json). --dir is a folder that must hold V's .exe
      and SHA256SUMS, with --macos its .dmg too, and nothing else.

  draft --version V [--macos] --commit SHA --dir DIR
      makes the draft release of V at the commit SHA with the files in DIR,
      or turns the draft that is there into it, and prints its address.

  publish --version V [--macos] --commit SHA
      turns that draft into the release, on which GitHub makes the tag vV,
      and prints its address. It refuses a draft of another commit, and one
      without exactly the files that --macos or its absence names.

preflight --github, draft and publish ask GitHub for the repository in
GITHUB_REPOSITORY with the token in GITHUB_TOKEN, as the release workflow
sets them. Nobody but the maintainer runs draft and publish.
`

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

// errUsage is a usage error, already reported.
var errUsage = errors.New("usage")

func run(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprint(stderr, usage)
		return 2
	}
	var err error
	switch args[0] {
	case "notes":
		err = notes(args[1:], stdout, stderr)
	case "preflight":
		err = preflightCommand(args[1:], stderr)
	case "verify":
		err = verifyCommand(args[1:], stderr)
	case "draft":
		err = draftCommand(args[1:], stdout, stderr)
	case "publish":
		err = publishCommand(args[1:], stdout, stderr)
	case "help", "-h", "--help":
		fmt.Fprint(stdout, usage)
		return 0
	default:
		fmt.Fprintf(stderr, "release: unknown command %q\n%s", args[0], usage)
		return 2
	}
	switch {
	case err == nil:
		return 0
	case errors.Is(err, flag.ErrHelp):
		return 0
	case errors.Is(err, errUsage):
		return 2
	}
	problems := []error{err}
	if several, ok := err.(interface{ Unwrap() []error }); ok {
		problems = several.Unwrap()
	}
	for _, err := range problems {
		fmt.Fprintf(stderr, "release: %v\n", err)
	}
	return 1
}

func notes(args []string, stdout, stderr io.Writer) error {
	fs := flags("notes", stderr)
	repoFlag := fs.String("repo", "", "the GitHub repository OWNER/NAME the links point into")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if len(pos) != 1 {
		fmt.Fprintf(stderr, "release: notes takes one VERSION\n%s", usage)
		return errUsage
	}
	version := pos[0]
	if _, err := checkVersion(version); err != nil {
		return err
	}
	changelog, err := fromRoot("CHANGELOG.md")
	if err != nil {
		return err
	}
	repo, err := repository(*repoFlag)
	if err != nil {
		return err
	}
	text, err := releaseNotes(changelog, version, repo)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(stdout, text)
	return err
}

func preflightCommand(args []string, stderr io.Writer) error {
	fs := flags("preflight", stderr)
	version := fs.String("version", "", "the version to release")
	onGitHub := fs.Bool("github", false, "also check the ref, the tag and the releases")
	publish := fs.Bool("publish", false, "the run makes the release, not only a draft")
	output := fs.String("output", "", "the file to append the outputs to")
	if err := parseFlags(fs, args, stderr, "version"); err != nil {
		return err
	}
	if *publish && !*onGitHub {
		fmt.Fprintln(stderr, "release: --publish goes with --github")
		return errUsage
	}
	o := preflightOptions{Version: *version, Publish: *publish}
	var err error
	if o.Makefile, err = fromRoot("Makefile"); err != nil {
		return err
	}
	if o.Changelog, err = fromRoot("CHANGELOG.md"); err != nil {
		return err
	}
	if *onGitHub {
		g, err := githubFromEnv()
		if err != nil {
			return err
		}
		o.GitHub, o.Ref = &g, os.Getenv("GITHUB_REF")
	}
	prerelease, err := preflight(context.Background(), o)
	if err != nil || *output == "" {
		return err
	}
	f, err := os.OpenFile(*output, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(f, "version=%s\nprerelease=%t\n", *version, prerelease)
	return errors.Join(err, f.Close())
}

func verifyCommand(args []string, stderr io.Writer) error {
	fs := flags("verify", stderr)
	var o verifyOptions
	fs.StringVar(&o.Version, "version", "", "the version of the files")
	fs.StringVar(&o.Dir, "dir", "", "the folder of a release's files")
	fs.BoolVar(&o.MacOS, "macos", false, "the release has the macOS .dmg")
	fs.StringVar(&o.CLIDir, "cli", "", "the folder of make dist's binaries")
	fs.StringVar(&o.Page, "page", "web/dist/index.html", "the page each binary holds")
	fs.StringVar(&o.Lock, "lock", "derive/package-lock.json", "the lock file each binary holds")
	if err := parseFlags(fs, args, stderr, "version"); err != nil {
		return err
	}
	if o.Dir == "" && o.CLIDir == "" {
		fmt.Fprintf(stderr, "release: verify needs --dir or --cli\n%s", usage)
		return errUsage
	}
	if _, err := checkVersion(o.Version); err != nil {
		return err
	}
	return errors.Join(verify(o)...)
}

func draftCommand(args []string, stdout, stderr io.Writer) error {
	fs := flags("draft", stderr)
	version := fs.String("version", "", "the version of the draft")
	commit := fs.String("commit", "", "the commit its files were built from")
	dir := fs.String("dir", "", "the folder of its files")
	macos := fs.Bool("macos", false, "the release has the macOS .dmg")
	if err := parseFlags(fs, args, stderr, "version", "commit", "dir"); err != nil {
		return err
	}
	if err := checkCommit(*commit); err != nil {
		return err
	}
	changelog, err := fromRoot("CHANGELOG.md")
	if err != nil {
		return err
	}
	g, err := githubFromEnv()
	if err != nil {
		return err
	}
	r, err := draft(context.Background(), draftOptions{Version: *version, Commit: *commit, Dir: *dir, MacOS: *macos, Changelog: changelog, GitHub: &g})
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(stdout, r.HTMLURL)
	return err
}

func publishCommand(args []string, stdout, stderr io.Writer) error {
	fs := flags("publish", stderr)
	version := fs.String("version", "", "the version of the draft")
	commit := fs.String("commit", "", "the commit it must have been built from")
	macos := fs.Bool("macos", false, "the release has the macOS .dmg")
	if err := parseFlags(fs, args, stderr, "version", "commit"); err != nil {
		return err
	}
	if _, err := checkVersion(*version); err != nil {
		return err
	}
	if err := checkCommit(*commit); err != nil {
		return err
	}
	g, err := githubFromEnv()
	if err != nil {
		return err
	}
	r, err := g.publishDraft(context.Background(), "v"+*version, *commit, *macos)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(stdout, r.HTMLURL)
	return err
}

var commitID = regexp.MustCompile(`^[0-9a-f]{40}$`)

// checkCommit takes only a commit's whole id: GitHub would also take a
// branch's name, and make the tag wherever that branch is by then.
func checkCommit(commit string) error {
	if !commitID.MatchString(commit) {
		return fmt.Errorf("%q is not a full commit id", commit)
	}
	return nil
}

// fromRoot reads a file of the repository's root, where the tool runs.
func fromRoot(name string) (string, error) {
	b, err := os.ReadFile(name)
	if err != nil {
		return "", fmt.Errorf("%w (run it from the repository's root)", err)
	}
	return string(b), nil
}

// flags is an empty set of flags for a command, which tells of a wrong one
// on stderr.
func flags(command string, stderr io.Writer) *flag.FlagSet {
	fs := flag.NewFlagSet(command, flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() { fmt.Fprint(stderr, usage) }
	return fs
}

// parseFlags parses the arguments of a command that takes flags alone, and
// needs some of them. What is wrong is already reported on stderr.
func parseFlags(fs *flag.FlagSet, args []string, stderr io.Writer, needs ...string) error {
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if len(pos) > 0 {
		fmt.Fprintf(stderr, "release: %s takes no argument %q\n%s", fs.Name(), pos[0], usage)
		return errUsage
	}
	for _, name := range needs {
		if fs.Lookup(name).Value.String() == "" {
			fmt.Fprintf(stderr, "release: %s needs --%s\n%s", fs.Name(), name, usage)
			return errUsage
		}
	}
	return nil
}

// parse parses fs's flags wherever they stand among the positional
// arguments, which it returns. A flag error is already reported on stderr.
func parse(fs *flag.FlagSet, args []string) ([]string, error) {
	var pos []string
	for {
		if err := fs.Parse(args); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				return nil, err
			}
			return nil, errUsage
		}
		args = fs.Args()
		if len(args) == 0 {
			return pos, nil
		}
		pos = append(pos, args[0])
		args = args[1:]
	}
}

// repository names the GitHub repository OWNER/NAME: repo when given, else
// GITHUB_REPOSITORY (which GitHub Actions sets), else the one git's remote
// origin names.
func repository(repo string) (string, error) {
	if repo == "" {
		repo = os.Getenv("GITHUB_REPOSITORY")
	}
	if repo == "" {
		out, err := exec.Command("git", "remote", "get-url", "origin").Output()
		if err != nil {
			return "", errors.New("no GITHUB_REPOSITORY and no git remote origin: name the repository with --repo OWNER/NAME")
		}
		r, ok := repoFromRemote(strings.TrimSpace(string(out)))
		if !ok {
			return "", errors.New("git's remote origin is not a GitHub repository: name the repository with --repo OWNER/NAME")
		}
		return r, nil
	}
	if !ownerName.MatchString(repo) {
		return "", fmt.Errorf("the repository %q is not OWNER/NAME", repo)
	}
	return repo, nil
}
