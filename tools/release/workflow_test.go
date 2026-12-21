package main

import (
	"io"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/rhysd/actionlint"
)

const workflowFile = "../../.github/workflows/release.yml"

// workflow is the release workflow, as actionlint reads it, and its text.
func workflow(t *testing.T) (*actionlint.Workflow, string) {
	t.Helper()
	b, err := os.ReadFile(workflowFile)
	if err != nil {
		t.Fatal(err)
	}
	w, errs := actionlint.Parse(b)
	for _, err := range errs {
		t.Errorf("release.yml:%d: %s", err.Line, err.Message)
	}
	if w == nil || len(errs) > 0 {
		t.FailNow()
	}
	return w, string(b)
}

func job(t *testing.T, w *actionlint.Workflow, id string) *actionlint.Job {
	t.Helper()
	j := w.Jobs[id]
	if j == nil {
		t.Fatalf("release.yml has no job %s", id)
	}
	return j
}

// text is a value that may be left out.
func text(s *actionlint.String) string {
	if s == nil {
		return ""
	}
	return s.Value
}

func texts(all []*actionlint.String) []string {
	var out []string
	for _, s := range all {
		out = append(out, s.Value)
	}
	return out
}

// script is what a step runs, "" for an action.
func script(s *actionlint.Step) string {
	if run, ok := s.Exec.(*actionlint.ExecRun); ok {
		return text(run.Run)
	}
	return ""
}

// action is the name of the GitHub action a step uses, such as checkout, and
// its inputs; "" for a script.
func action(s *actionlint.Step) (name string, with map[string]string) {
	use, ok := s.Exec.(*actionlint.ExecAction)
	if !ok {
		return "", nil
	}
	with = map[string]string{}
	for name, input := range use.Inputs {
		with[name] = text(input.Value)
	}
	name, _, _ = strings.Cut(strings.TrimPrefix(text(use.Uses), "actions/"), "@")
	return name, with
}

// stepAt is where the first step is that found says is the one, which the
// job must have.
func stepAt(t *testing.T, j *actionlint.Job, what string, found func(*actionlint.Step) bool) int {
	t.Helper()
	at := slices.IndexFunc(j.Steps, found)
	if at < 0 {
		t.Fatalf("the job %s has no step that %s", j.ID.Value, what)
	}
	return at
}

func runs(piece string) func(*actionlint.Step) bool {
	return func(s *actionlint.Step) bool { return strings.Contains(script(s), piece) }
}

func eachStep(w *actionlint.Workflow, do func(job string, s *actionlint.Step)) {
	for _, id := range slices.Sorted(maps.Keys(w.Jobs)) {
		for _, s := range w.Jobs[id].Steps {
			do(id, s)
		}
	}
}

// Spiffa has no workflow that starts by itself, and no second one.
func TestWorkflowsFolderHoldsOnlyRelease(t *testing.T) {
	names, err := namesIn(filepath.Dir(workflowFile))
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(names, []string{"release.yml"}) {
		t.Errorf(".github/workflows holds %v, want release.yml alone", names)
	}
}

// Without shellcheck and pyflakes, so that it says the same on every machine.
func TestReleaseWorkflowLints(t *testing.T) {
	l, err := actionlint.NewLinter(io.Discard, &actionlint.LinterOptions{})
	if err != nil {
		t.Fatal(err)
	}
	errs, err := l.LintFile(workflowFile, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, err := range errs {
		t.Errorf("release.yml:%d:%d: %s [%s]", err.Line, err.Column, err.Message, err.Kind)
	}
}

func TestReleaseWorkflowTrigger(t *testing.T) {
	w, _ := workflow(t)
	if len(w.On) != 1 {
		t.Fatalf("release.yml has %d triggers, want workflow_dispatch alone", len(w.On))
	}
	dispatch, ok := w.On[0].(*actionlint.WorkflowDispatchEvent)
	if !ok {
		t.Fatalf("release.yml starts on %s, want workflow_dispatch", w.On[0].EventName())
	}
	if names := slices.Sorted(maps.Keys(dispatch.Inputs)); !slices.Equal(names, []string{"draft", "macos", "version"}) {
		t.Fatalf("release.yml takes %v, want draft, macos and version", names)
	}
	// who leaves it as it is needs no Apple secret, and gets the Windows release
	if m := dispatch.Inputs["macos"]; m.Type != actionlint.WorkflowDispatchEventInputTypeBoolean || text(m.Default) != "false" {
		t.Errorf("the input macos must be a boolean that is false unless changed")
	}
	version, draft := dispatch.Inputs["version"], dispatch.Inputs["draft"]
	if version.Type != actionlint.WorkflowDispatchEventInputTypeString || version.Required == nil || !version.Required.Value || version.Default != nil {
		t.Errorf("the input version must be a string that is required and has no default")
	}
	// who leaves everything as it is gets a draft, never a release
	if draft.Type != actionlint.WorkflowDispatchEventInputTypeBoolean || text(draft.Default) != "true" {
		t.Errorf("the input draft must be a boolean that is true unless changed")
	}
}

func TestReleaseWorkflowPermissions(t *testing.T) {
	w, _ := workflow(t)
	if p := w.Permissions; p == nil || p.All != nil || len(p.Scopes) != 0 {
		t.Error("release.yml must start from permissions: {}")
	}
	for id, j := range w.Jobs {
		want := "read"
		if id == "release" {
			want = "write"
		}
		if p := j.Permissions; p == nil || p.All != nil || len(p.Scopes) != 1 || p.Scopes["contents"] == nil || text(p.Scopes["contents"].Value) != want {
			t.Errorf("the job %s must have the permission contents: %s, and no other", id, want)
		}
	}
}

// Only GitHub's own actions run, each at a commit, which no one can move as
// a tag can be, and no checkout leaves the token in the runner's git config.
func TestReleaseWorkflowActions(t *testing.T) {
	w, source := workflow(t)
	pinned := regexp.MustCompile(`^actions/(checkout|setup-go|setup-node|cache|upload-artifact|download-artifact)@[0-9a-f]{40}$`)
	used := 0
	eachStep(w, func(job string, s *actionlint.Step) {
		use, ok := s.Exec.(*actionlint.ExecAction)
		if !ok {
			return
		}
		used++
		if !pinned.MatchString(text(use.Uses)) {
			t.Errorf("the job %s uses %s, want one of GitHub's actions at a full commit id", job, text(use.Uses))
		}
		if name, with := action(s); name == "checkout" && with["persist-credentials"] != "false" {
			t.Errorf("the job %s checks out without persist-credentials: false", job)
		}
	})
	// the tag of each commit, for who updates it
	if tagged := regexp.MustCompile(`(?m)uses: actions/\S+ # v\d+\.\d+\.\d+$`).FindAllString(source, -1); len(tagged) != used {
		t.Errorf("%d of the %d actions name their tag in a comment", len(tagged), used)
	}
	// one commit for each action
	at := map[string]string{}
	for _, m := range regexp.MustCompile(`uses: actions/([a-z-]+)@(.*)`).FindAllStringSubmatch(source, -1) {
		if old, ok := at[m[1]]; ok && old != m[2] {
			t.Errorf("actions/%s is used at %s and at %s", m[1], old, m[2])
		}
		at[m[1]] = m[2]
	}
}

func TestReleaseWorkflowScripts(t *testing.T) {
	w, _ := workflow(t)
	eachStep(w, func(job string, s *actionlint.Step) {
		// what an expression gives would be read as a part of the script:
		// the scripts take such values from the environment
		for _, never := range []string{"git push", "git tag", "gh workflow", "gh release", "gh api", "${{"} {
			if strings.Contains(script(s), never) {
				t.Errorf("a script of the job %s has %q:\n%s", job, never, script(s))
			}
		}
	})
	if d := w.Defaults; d == nil || d.Run == nil || text(d.Run.Shell) != "bash" {
		t.Error("the scripts must run in bash on every system")
	}
	for id, j := range w.Jobs {
		if m := j.TimeoutMinutes; m == nil || m.Value < 1 || m.Value > 60 {
			t.Errorf("the job %s must have timeout-minutes of at most 60", id)
		}
	}
	if c := w.Concurrency; c == nil || text(c.Group) != "release" || c.CancelInProgress == nil || c.CancelInProgress.Value {
		t.Error("two runs must wait for each other: concurrency group release, cancel-in-progress false")
	}
}

// A variable of the whole workflow that starts with SPIFFA_ is a setting to
// every spiffa a job starts, and one Windows' log-on does not know has
// spiffa install leave its task out.
func TestReleaseWorkflowSetsUpNoSpiffa(t *testing.T) {
	w, _ := workflow(t)
	envs := map[string]*actionlint.Env{"the workflow": w.Env}
	for id, j := range w.Jobs {
		envs["the job "+id] = j.Env
	}
	for where, env := range envs {
		if env == nil {
			continue
		}
		for _, v := range env.Vars {
			if strings.HasPrefix(text(v.Name), "SPIFFA_") {
				t.Errorf("%s sets %s for all its steps", where, text(v.Name))
			}
		}
	}
}

// The secrets are Apple's, and reach only the steps of app-macos that name
// them.
func TestReleaseWorkflowSecretsStayInSteps(t *testing.T) {
	w, source := workflow(t)
	secret := regexp.MustCompile(`\bsecrets\b`)
	inSteps := 0
	eachStep(w, func(job string, s *actionlint.Step) {
		if job != "app-macos" || s.Env == nil {
			return
		}
		for _, v := range s.Env.Vars {
			inSteps += len(secret.FindAllString(text(v.Value), -1))
		}
	})
	// nor does a step of the tests, whose logs are kept, see the run's token
	eachStep(w, func(job string, s *actionlint.Step) {
		if job == "preflight" || job == "release" || s.Env == nil {
			return
		}
		for _, v := range s.Env.Vars {
			if strings.Contains(text(v.Value), "github.token") {
				t.Errorf("a step of the job %s has the run's token", job)
			}
		}
	})
	all := 0
	for line := range strings.Lines(source) {
		code, _, _ := strings.Cut(line, "#")
		all += len(secret.FindAllString(code, -1))
	}
	if all != inSteps {
		t.Errorf("release.yml names secrets %d times, %d of them in the env of a step of app-macos", all, inSteps)
	}
}

func TestReleaseWorkflowPreflight(t *testing.T) {
	w, _ := workflow(t)
	j := job(t, w, "preflight")
	if len(j.Needs) != 0 {
		t.Errorf("preflight waits for %v", texts(j.Needs))
	}
	s := j.Steps[stepAt(t, j, "runs the preflight", runs("./tools/release preflight"))]
	for _, piece := range []string{`--version "$RELEASE_VERSION"`, "--github", "--publish", `--output "$GITHUB_OUTPUT"`} {
		if !strings.Contains(script(s), piece) {
			t.Errorf("preflight runs without %s:\n%s", piece, script(s))
		}
	}
	if token := s.Env; token == nil || token.Vars["github_token"] == nil || text(token.Vars["github_token"].Value) != "${{ github.token }}" {
		t.Error("preflight must have the run's own token, which may only read")
	}
	for _, name := range []string{"version", "prerelease"} {
		if j.Outputs[name] == nil {
			t.Errorf("preflight gives no output %s", name)
		}
	}
}

// The bundles get only the binaries that verify found to hold the page.
func TestReleaseWorkflowVerifiesTheCLI(t *testing.T) {
	w, _ := workflow(t)
	j := job(t, w, "page")
	dist := stepAt(t, j, "runs make dist", runs("make dist"))
	verify := stepAt(t, j, "verifies what make dist built", func(s *actionlint.Step) bool {
		return runs("./tools/release verify")(s) && runs("--cli dist")(s)
	})
	var paths []string
	upload := stepAt(t, j, "uploads the artifact cli", func(s *actionlint.Step) bool {
		name, with := action(s)
		paths = strings.Fields(with["path"])
		return name == "upload-artifact" && with["name"] == "cli"
	})
	if dist >= verify || verify >= upload {
		t.Errorf("make dist is step %d, verify %d and the upload %d, want them in this order", dist, verify, upload)
	}
	var want []string
	for _, target := range cliTargets {
		want = append(want, "dist/"+target.file)
	}
	if !slices.Equal(paths, want) {
		t.Errorf("the artifact cli holds %v, want %v", paths, want)
	}
}

func TestReleaseWorkflowGraph(t *testing.T) {
	w, _ := workflow(t)
	if needs := texts(job(t, w, "page").Needs); !slices.Equal(needs, []string{"preflight"}) {
		t.Errorf("page needs %v, want preflight", needs)
	}
	j := job(t, w, "test")
	if needs := texts(j.Needs); !slices.Equal(needs, []string{"preflight", "page"}) {
		t.Errorf("test needs %v, want preflight and page", needs)
	}
	if j.Strategy == nil || j.Strategy.FailFast == nil || j.Strategy.FailFast.Value {
		t.Error("a system's failed tests must not end the others': fail-fast: false")
	}
	var systems []string
	if j.Strategy != nil && j.Strategy.Matrix != nil && j.Strategy.Matrix.Rows["os"] != nil {
		for _, v := range j.Strategy.Matrix.Rows["os"].Values {
			systems = append(systems, v.String())
		}
	}
	if want := []string{`"ubuntu-24.04"`, `"macos-15"`, `"windows-2025"`}; !slices.Equal(systems, want) {
		t.Errorf("the tests run on %v, want %v", systems, want)
	}
}

// On a system that Spiffa first runs on there, one run is to show everything
// that fails: a failed step stops no other test, and what each said is kept.
func TestReleaseWorkflowShowsEveryFailure(t *testing.T) {
	w, _ := workflow(t)
	j := job(t, w, "test")
	tests := 0
	for _, s := range j.Steps {
		if !regexp.MustCompile(`go test|make check|lipo`).MatchString(script(s)) {
			continue
		}
		tests++
		if !strings.Contains(text(s.If), "!cancelled()") {
			t.Errorf("a step before it that fails skips this one (if: %q):\n%s", text(s.If), script(s))
		}
		if !strings.Contains(script(s), "$LOGS/") {
			t.Errorf("no log is kept of\n%s", script(s))
		}
		if strings.Contains(script(s), "-failfast") {
			t.Errorf("one failed test ends the others:\n%s", script(s))
		}
		if s.TimeoutMinutes == nil || s.TimeoutMinutes.Value >= j.TimeoutMinutes.Value {
			t.Errorf("without timeout-minutes of its own, a test that hangs ends the job, and its logs with it:\n%s", script(s))
		}
	}
	if tests != 4 {
		t.Errorf("the job test runs %d steps of tests, want 4: make check, go test, the universal binary and the built spiffa", tests)
	}
	// the logs alone: nothing of a home, a config or an environment
	at := stepAt(t, j, "uploads the logs", func(s *actionlint.Step) bool { name, _ := action(s); return name == "upload-artifact" })
	if _, with := action(j.Steps[at]); with["path"] != "${{ runner.temp }}/logs" || with["retention-days"] != "7" {
		t.Errorf("the logs' artifact is %v, want the folder logs, for 7 days", with)
	}
	if text(j.Steps[at].If) != "${{ always() }}" || at != len(j.Steps)-1 {
		t.Error("the logs must be uploaded last, whatever failed")
	}
}

func TestReleaseWorkflowAppJobs(t *testing.T) {
	w, _ := workflow(t)
	for id, c := range map[string]struct{ runner, system, file string }{
		"app-macos":   {"macos-15", "macos", "_universal.dmg"},
		"app-windows": {"windows-2025", "windows", "_x64-setup.exe"},
	} {
		j := job(t, w, id)
		if got := texts(j.RunsOn.Labels); !slices.Equal(got, []string{c.runner}) {
			t.Errorf("%s runs on %v, want %s", id, got, c.runner)
		}
		if needs := texts(j.Needs); !slices.Equal(needs, []string{"preflight", "page", "test"}) {
			t.Errorf("%s needs %v: the costly builds wait for the tests", id, needs)
		}
		download := stepAt(t, j, "downloads the cli artifact", func(s *actionlint.Step) bool {
			name, with := action(s)
			return name == "download-artifact" && with["name"] == "cli"
		})
		bundle := stepAt(t, j, "bundles", runs("bash tools/bundle.sh "+c.system+" --with-cli"))
		smoke := stepAt(t, j, "tries the bundle", runs("bash tools/smoke.sh "+c.system))
		upload := stepAt(t, j, "uploads the bundle", func(s *actionlint.Step) bool {
			name, with := action(s)
			return name == "upload-artifact" && with["name"] == id && strings.HasSuffix(with["path"], c.file)
		})
		if !(download < bundle && bundle < smoke && smoke < upload) {
			t.Errorf("%s: the download, the bundle, the smoke test and the upload are steps %d, %d, %d, %d", id, download, bundle, smoke, upload)
		}
		logs := stepAt(t, j, "keeps the smoke test's logs", func(s *actionlint.Step) bool {
			name, with := action(s)
			return name == "upload-artifact" && with["name"] == "smoke-"+c.system
		})
		if text(j.Steps[logs].If) != "${{ always() }}" {
			t.Errorf("%s keeps the smoke test's logs only when it passed", id)
		}
	}
	// the installer carries the one spiffa.exe and nothing else of make dist's
	if s := script(job(t, w, "app-windows").Steps[stepAt(t, job(t, w, "app-windows"), "copies spiffa.exe", runs("cp "))]); !strings.Contains(s, `spiffa-windows-amd64.exe" "$RUNNER_TEMP/cli/spiffa.exe"`) {
		t.Errorf("app-windows hands on more than spiffa.exe:\n%s", s)
	}
}

// A missing secret ends the job before the checkout, the downloads and the
// build bill macOS minutes, and never lets an unsigned .dmg through.
func TestReleaseWorkflowChecksSecretsFirst(t *testing.T) {
	w, _ := workflow(t)
	j := job(t, w, "app-macos")
	first := j.Steps[0]
	for _, name := range []string{"APPLE_CERTIFICATE", "APPLE_CERTIFICATE_PASSWORD", "APPLE_SIGNING_IDENTITY", "APPLE_API_ISSUER", "APPLE_API_KEY", "APPLE_API_PRIVATE_KEY"} {
		if !strings.Contains(script(first), name) || first.Env == nil || first.Env.Vars[strings.ToLower(name)] == nil {
			t.Errorf("the first step of app-macos does not check %s", name)
		}
	}
	if script(first) == "" || strings.Contains(script(first), "--unsigned") {
		t.Error("app-macos must start by checking the secrets")
	}
	for _, s := range j.Steps {
		if strings.Contains(script(s), "--unsigned") {
			t.Error("app-macos builds an unsigned .dmg")
		}
	}
}

func TestReleaseWorkflowReleaseJob(t *testing.T) {
	w, _ := workflow(t)
	j := job(t, w, "release")
	if needs := texts(j.Needs); !slices.Equal(needs, []string{"preflight", "page", "test", "app-macos", "app-windows"}) {
		t.Errorf("release needs %v", needs)
	}
	download := stepAt(t, j, "downloads the bundles", func(s *actionlint.Step) bool {
		name, with := action(s)
		return name == "download-artifact" && with["pattern"] == "app-*" && with["path"] == "dist/release" && with["merge-multiple"] == "true"
	})
	sums := stepAt(t, j, "writes SHA256SUMS", runs("sha256sum -- Spiffa_* > SHA256SUMS"))
	verify := stepAt(t, j, "verifies the folder", runs(`./tools/release verify --version "$RELEASE_VERSION" ${MACOS_FLAG:+"$MACOS_FLAG"} --dir dist/release`))
	draft := stepAt(t, j, "makes the draft", runs("./tools/release draft"))
	publish := stepAt(t, j, "publishes", runs("./tools/release publish"))
	if !(download < sums && sums < verify && verify < draft && draft < publish) {
		t.Errorf("the release job's steps are out of order: %d %d %d %d %d", download, sums, verify, draft, publish)
	}
	for _, at := range []int{draft, publish} {
		if !strings.Contains(script(j.Steps[at]), `${MACOS_FLAG:+"$MACOS_FLAG"}`) {
			t.Errorf("the release job's step %d is not told whether the release has the .dmg", at)
		}
	}
	// the .dmg only when asked for; then app-macos must have passed
	if got := text(job(t, w, "app-macos").If); got != "${{ inputs.macos }}" {
		t.Errorf("app-macos runs if %q, want only with macos", got)
	}
	if got := text(j.If); !strings.Contains(got, "needs.app-windows.result == 'success'") || !strings.Contains(got, "needs.app-macos.result == 'success' || !inputs.macos && needs.app-macos.result == 'skipped'") {
		t.Errorf("release runs if %q", got)
	}
	if got := text(j.Steps[publish].If); got != "${{ inputs.draft == false }}" {
		t.Errorf("publish runs if %q, want only when draft is off", got)
	}
}

// Apple's secrets are the environment release's, whose deployments the owner
// approves: app-macos alone names it.
func TestReleaseWorkflowEnvironment(t *testing.T) {
	w, _ := workflow(t)
	for id, j := range w.Jobs {
		name := ""
		if j.Environment != nil {
			name = text(j.Environment.Name)
		}
		if want := map[bool]string{true: "release", false: ""}[id == "app-macos"]; name != want {
			t.Errorf("the job %s has the environment %q, want %q", id, name, want)
		}
	}
}
