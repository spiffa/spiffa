package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/spiffa/spiffa/internal/api"
	"github.com/spiffa/spiffa/internal/config"
	"github.com/spiffa/spiffa/internal/derive"
	"github.com/spiffa/spiffa/internal/proc"
)

// The longest the checks take when --timeout gives no other, and how long
// after it profile-check.mjs is given to close its browser and end.
const (
	profileCheckTimeout = 600 * time.Second
	profileCheckSlack   = 30 * time.Second
)

// profileCheckPlan is what profile-check.mjs reads on stdin.
type profileCheckPlan struct {
	Base      string           `json:"base"`
	Look      profileCheckLook `json:"look"`
	Run       profileCheckRun  `json:"run"`
	Chromium  string           `json:"chromium"`
	TimeoutMs int64            `json:"timeoutMs"`
}

// profileCheckLook is the look checked: its build's entry module (nil for
// Spiffa's own Three.js), the owner's export map and the presentation
// config, left out for Spiffa's own Three.js, which has none.
type profileCheckLook struct {
	EntryURL *string          `json:"entryUrl"`
	Names    json.RawMessage  `json:"names,omitempty"`
	UI       *json.RawMessage `json:"ui,omitempty"`
}

// profileCheckRun is the model and the cases checked besides the standard
// ones.
type profileCheckRun struct {
	Model         string               `json:"model,omitempty"`
	Files         map[string]string    `json:"files,omitempty"`
	Same          []json.RawMessage    `json:"same,omitempty"`
	Differ        [][2]json.RawMessage `json:"differ,omitempty"`
	CameraDiffers json.RawMessage      `json:"cameraDiffers,omitempty"`
	LodAt         string               `json:"lodAt,omitempty"`
}

// profileCheckResult is what profile-check.mjs answers.
type profileCheckResult struct {
	Checks []struct {
		Name   string `json:"name"`
		Status string `json:"status"`
		Words  string `json:"words"`
	} `json:"checks"`
	Features []struct {
		Words string `json:"words"`
	} `json:"features"`
	Model string `json:"model"`
	Size  struct {
		Width  int `json:"width"`
		Height int `json:"height"`
	} `json:"size"`
}

// profileCheck runs the render-profile conformance checks
// (render-profiles.md, "Checking a profile") on a build of profile id, on
// the Spiffa this command reaches, through profile-check.mjs in the derive
// tools' folder and the check page the page build serves: the profile's
// current build, the build --build names, or the newest done build of the
// copy --copy names; "three" checks Spiffa's own Three.js. It reads the
// profile and its builds and nothing more: it never asks for a build, and
// the model (Spiffa's test figure, or --model with its --file ROLE=PATH
// files) is served to the check page locally, never uploaded. It
// prints each check, pass, fail or skip with its words, or with --json the
// whole answer, and fails when a check fails.
func (c *command) profileCheck(ctx context.Context, id string) error {
	run, err := c.profileCheckRun()
	if err != nil {
		return err
	}
	timeout := profileCheckTimeout
	if secs, err := c.seconds(); err != nil {
		return err
	} else if secs != nil {
		if *secs < 1 {
			return errors.New("--timeout: give a whole number of seconds above 0")
		}
		timeout = time.Duration(*secs) * time.Second
	}
	buildID, byBuild := c.value("build")
	copyName, byCopy := c.value("copy")
	if byBuild && byCopy {
		return errors.New("give --build or --copy, not both")
	}
	if byCopy && !copyNamePattern.MatchString(copyName) {
		return fmt.Errorf("--copy %s: give a copy's name of 1 to 40 lowercase letters, digits and '-', a letter or digit first", copyName)
	}
	if err := c.connect(ctx); err != nil {
		return err
	}

	plan := profileCheckPlan{Base: c.cfg.URL(), Run: run, Chromium: derive.Chromium(c.cfg), TimeoutMs: timeout.Milliseconds()}
	what := "Spiffa's own Three.js"
	var build *api.ProfileBuild
	if id == "three" {
		if byBuild || byCopy {
			return errors.New("Spiffa's own Three.js has no builds: --build and --copy go with a profile's id")
		}
	} else {
		p, err := c.profileNamed(ctx, id)
		if err != nil {
			return err
		}
		if build, err = c.checkedBuild(ctx, p, buildID, copyName); err != nil {
			return err
		}
		entry := build.EntryURL
		ui := p.UI
		if len(ui) == 0 {
			ui = json.RawMessage("null")
		}
		plan.Look = profileCheckLook{EntryURL: &entry, Names: p.Names, UI: &ui}
		what = buildName(id, *build)
	}

	said, err := c.runProfileCheck(ctx, plan, timeout)
	if err != nil {
		return err
	}
	var result profileCheckResult
	if err := json.Unmarshal(said, &result); err != nil {
		return fmt.Errorf("profile-check.mjs answered %s: %w", said, err)
	}
	counts := map[string]int{}
	for _, check := range result.Checks {
		counts[check.Status]++
	}
	failed := counts["fail"]
	if c.has("json") {
		answer := map[string]any{"profile": id, "spiffa": plan.Base, "ok": failed == 0}
		if build != nil {
			answer["build"] = build.Build
			answer["buildId"] = build.ID
			answer["args"] = build.Args
			answer["entryUrl"] = build.EntryURL
		}
		var whole map[string]json.RawMessage
		if err := json.Unmarshal(said, &whole); err != nil {
			return err
		}
		for key, value := range whole {
			answer[key] = value
		}
		if err := c.printJSON(answer); err != nil {
			return err
		}
	} else {
		c.println(fmt.Sprintf("%s on %s, with %s at %dx%d", what, plan.Base, filepath.Base(result.Model), result.Size.Width, result.Size.Height))
		for _, check := range result.Checks {
			c.println(fmt.Sprintf("  %-4s  %s: %s", check.Status, check.Name, check.Words))
		}
		if len(result.Features) > 0 {
			c.println("The look as the profile popover tells of it:")
			for _, row := range result.Features {
				c.println("  " + row.Words)
			}
		}
		line := fmt.Sprintf("%d checks: %d passed", len(result.Checks), counts["pass"])
		if counts["skip"] > 0 {
			line += fmt.Sprintf(", %d skipped", counts["skip"])
		}
		if failed > 0 {
			line += fmt.Sprintf(", %d failed", failed)
		}
		c.println(line)
	}
	if failed > 0 {
		return fmt.Errorf("%s fails %d of %d checks", what, failed, len(result.Checks))
	}
	return nil
}

// profileCheckRun reads the model and cases the flags give: --model PATH
// and --file ROLE=PATH, local files; --same JSON (settings, or a list
// of two lists of poses), --differ JSON (a list of two settings),
// --camera-differs JSON (settings) and --lod-at D=ROLE,...
func (c *command) profileCheckRun() (profileCheckRun, error) {
	var run profileCheckRun
	var err error
	if run.Model, err = c.absValue("model"); err != nil {
		return run, err
	}
	if _, ok := c.value("model"); ok {
		if info, err := os.Stat(run.Model); err != nil || !info.Mode().IsRegular() {
			return run, fmt.Errorf("--model %s: no such file", run.Model)
		}
	}
	for _, pair := range c.opts.values["file"] {
		role, path, ok := strings.Cut(pair, "=")
		if !ok || role == "" || path == "" {
			return run, fmt.Errorf("--file %s: give ROLE=PATH", pair)
		}
		if run.Model == "" {
			return run, errors.New("--file goes with --model: the files are the model's")
		}
		abs, err := filepath.Abs(path)
		if err != nil {
			return run, err
		}
		if info, err := os.Stat(abs); err != nil || !info.Mode().IsRegular() {
			return run, fmt.Errorf("--file %s: no such file", pair)
		}
		if run.Files == nil {
			run.Files = map[string]string{}
		}
		run.Files[role] = abs
	}
	settings := func(flag, value string) (json.RawMessage, error) {
		var v map[string]any
		if json.Unmarshal([]byte(value), &v) != nil || v == nil {
			return nil, fmt.Errorf("--%s %s: give the look's settings as a JSON object", flag, value)
		}
		return json.RawMessage(value), nil
	}
	for _, value := range c.opts.values["same"] {
		var poses [][]json.RawMessage
		if strings.HasPrefix(strings.TrimSpace(value), "[") {
			if json.Unmarshal([]byte(value), &poses) != nil || len(poses) != 2 {
				return run, fmt.Errorf("--same %s: give settings, or a list of two lists of poses", value)
			}
			run.Same = append(run.Same, json.RawMessage(value))
			continue
		}
		s, err := settings("same", value)
		if err != nil {
			return run, err
		}
		run.Same = append(run.Same, s)
	}
	for _, value := range c.opts.values["differ"] {
		var pair []json.RawMessage
		if json.Unmarshal([]byte(value), &pair) != nil || len(pair) != 2 {
			return run, fmt.Errorf("--differ %s: give a list of two settings, such as '[{\"a\":1},{\"a\":2}]'", value)
		}
		var two [2]json.RawMessage
		for i, s := range pair {
			if two[i], err = settings("differ", string(s)); err != nil {
				return run, err
			}
		}
		run.Differ = append(run.Differ, two)
	}
	if value, ok := c.value("camera-differs"); ok {
		if run.CameraDiffers, err = settings("camera-differs", value); err != nil {
			return run, err
		}
	}
	if value, ok := c.value("lod-at"); ok {
		for _, pair := range strings.Split(value, ",") {
			distance, role, ok := strings.Cut(pair, "=")
			if _, err := fmt.Sscanf(distance, "%g", new(float64)); !ok || err != nil || role == "" {
				return run, fmt.Errorf("--lod-at %s: give DISTANCE=ROLE,..., such as 3=model,200=lod:far", value)
			}
		}
		run.LodAt = value
	}
	return run, nil
}

// checkedBuild is the build of profile p that profile check checks: the
// one buildID names (its output hash or Spiffa's id of it, or the start of
// either), the newest done build of copy copyName, else the current one;
// a build that is not done is refused in words.
func (c *command) checkedBuild(ctx context.Context, p api.Profile, buildID, copyName string) (*api.ProfileBuild, error) {
	if buildID == "" && copyName == "" {
		if p.Current == nil {
			return nil, fmt.Errorf("%s has no build yet: spiffa profile build %s", p.ID, p.ID)
		}
		return p.Current, nil
	}
	var builds []api.ProfileBuild // newest first
	if err := c.client.Do(ctx, http.MethodGet, "/api/profiles/"+url.PathEscape(p.ID)+"/builds", nil, &builds); err != nil {
		return nil, err
	}
	if copyName != "" {
		ofCopy := func(b api.ProfileBuild) bool { return b.Args["copy"] == copyName }
		if i := slices.IndexFunc(builds, func(b api.ProfileBuild) bool { return ofCopy(b) && b.State == "done" }); i >= 0 {
			return &builds[i], nil
		}
		if i := slices.IndexFunc(builds, ofCopy); i >= 0 {
			return nil, fmt.Errorf("%s has no done build of copy %s: the newest is %s (spiffa profile builds %s)", p.ID, copyName, buildState(builds[i], time.Now()), p.ID)
		}
		return nil, fmt.Errorf("%s has no build of copy %s: spiffa profile build %s --copy %s", p.ID, copyName, p.ID, copyName)
	}
	var named []api.ProfileBuild
	for _, b := range builds {
		if (b.Build != "" && strings.HasPrefix(b.Build, buildID)) || strings.HasPrefix(b.ID, buildID) {
			named = append(named, b)
		}
	}
	switch {
	case len(named) == 0:
		return nil, fmt.Errorf("%s has no build %s (spiffa profile builds %s)", p.ID, buildID, p.ID)
	case len(named) > 1:
		return nil, fmt.Errorf("%s names %d builds of %s: give more of it", buildID, len(named), p.ID)
	case named[0].State != "done":
		return nil, fmt.Errorf("%s is %s, not done", buildName(p.ID, named[0]), buildState(named[0], time.Now()))
	}
	return &named[0], nil
}

// runProfileCheck runs profile-check.mjs with plan, and answers what it
// printed; when it fails, its words.
func (c *command) runProfileCheck(ctx context.Context, plan profileCheckPlan, timeout time.Duration) (json.RawMessage, error) {
	if c.cfg.Node == "" {
		return nil, config.ErrNoNode
	}
	data, err := json.Marshal(plan)
	if err != nil {
		return nil, err
	}
	run, cancel := context.WithTimeout(ctx, timeout+profileCheckSlack)
	defer cancel()
	cmd := exec.CommandContext(run, c.cfg.Node, filepath.Join(c.cfg.DeriveDir, "profile-check.mjs"))
	// a tree, so that on Windows its browser ends with it
	tree, err := proc.Prepare(cmd, proc.Options{})
	if err != nil {
		return nil, fmt.Errorf("profile-check.mjs: %w", err)
	}
	defer tree.Close()
	cmd.Cancel = tree.Terminate
	cmd.WaitDelay = 10 * time.Second
	cmd.Stdin = bytes.NewReader(data)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err = tree.Start(); err == nil {
		err = cmd.Wait()
	}
	if err != nil {
		said := strings.TrimSpace(stderr.String())
		for line := range strings.Lines(said) {
			if strings.HasPrefix(line, "profile check: ") {
				return nil, errors.New(strings.TrimSpace(line))
			}
		}
		if run.Err() != nil && ctx.Err() == nil {
			return nil, fmt.Errorf("profile-check.mjs did not end within %s of its timeout", profileCheckSlack)
		}
		if said != "" {
			return nil, fmt.Errorf("profile-check.mjs: %w\n%s", err, said)
		}
		return nil, fmt.Errorf("profile-check.mjs: %w", err)
	}
	return stdout.Bytes(), nil
}
