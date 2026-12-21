package cli

import (
	"bytes"
	"cmp"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/spiffa/spiffa/internal/api"
	"github.com/spiffa/spiffa/internal/config"
	"github.com/spiffa/spiffa/internal/derive"
	"github.com/spiffa/spiffa/internal/proc"
)

var errCaptureUsage = errors.New("usage: spiffa capture ASSET [N] [--role R | --lod LEVEL|auto|game] [--profile P[:BUILD]] [--copy NAME] [--view NAME|1-9] " +
	"[--cam px,py,pz,tx,ty,tz,fov[,height]] [--thread ID] [--query 'k=v&…'] [--shots FILE|-] [--size WxH] [--out PATH] [--cdp WS] " +
	"[--hold] [--no-overlays] [--timeout SEC] [--measure FRAMES] [--json]")

var (
	// copyNamePattern is a copy's name, as a build's copy argument takes one
	copyNamePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,39}$`)
	sizePattern     = regexp.MustCompile(`^[1-9][0-9]{0,4}x[1-9][0-9]{0,4}$`)
	shotNamePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)
	bookmarkPattern = regexp.MustCompile(`^[1-9]$`)
)

// The picture's size and the longest wait when the flags give none.
const (
	captureSize    = "1280x960"
	captureTimeout = 120 * time.Second
	// captureSlack is how long after its own timeout capture.mjs is given
	// to close its browser and end before it is stopped
	captureSlack = 30 * time.Second
)

// captureShot is one shot of capture.mjs's plan: the view patch, camera,
// size and time step it is taken with, each when given, and the file it
// is written to.
type captureShot struct {
	Name string          `json:"name"`
	View json.RawMessage `json:"view,omitempty"`
	Cam  json.RawMessage `json:"cam,omitempty"`
	Size string          `json:"size,omitempty"`
	Step *float64        `json:"step,omitempty"`
	Out  string          `json:"out"`
}

// capturePlan is what capture.mjs reads on stdin.
type capturePlan struct {
	URL       string        `json:"url"`
	Slug      string        `json:"slug"`
	N         int           `json:"n"`
	Shots     []captureShot `json:"shots"`
	TimeoutMs int64         `json:"timeoutMs"`
	CDP       string        `json:"cdp,omitempty"`
	Chromium  string        `json:"chromium"`
	Measure   int           `json:"measure,omitempty"`
	// Overlays false takes the pictures without the SVG layers that are on
	// (--no-overlays); nil takes them with
	Overlays *bool `json:"overlays,omitempty"`
}

// captureAnswer is what capture reads of capture.mjs's answer: the
// backend and GPU that drew, the pictures written and, with a measure, the
// frame time.
type captureAnswer struct {
	Backend string `json:"backend"`
	Adapter *struct {
		Description string `json:"description"`
	} `json:"adapter"`
	Shots []struct {
		Out    string `json:"out"`
		Width  int    `json:"width"`
		Height int    `json:"height"`
	} `json:"shots"`
	Measure *struct {
		MsPerFrame float64 `json:"msPerFrame"`
		Frames     int     `json:"frames"`
		GPUWait    string  `json:"gpuWait"`
	} `json:"measure"`
}

// capture takes pictures of a version in Spiffa's viewer through capture.mjs
// (page/docs/automation.md): of version N, else the newest one, drafts
// included, at the view the flags give as the address's keys, from a
// thread's camera and view (--thread) or a bookmark's (--view 1-9), in the
// newest done build of a copy of the look (--copy), one picture or one per
// shot of a list (--shots), all in one page load, with the clock held from
// the start (--hold) and without the SVG layers (--no-overlays) when asked.
// It prints a line for each picture, or with --json capture.mjs's answer
// (each shot's panels as info() tells of them, and the page's console); a
// capture that fails prints capture.mjs's words and writes no picture.
func (c *command) capture(ctx context.Context) error {
	args := c.opts.args
	if len(args) < 1 || len(args) > 2 {
		return errCaptureUsage
	}
	slug, n := args[0], 0
	if len(args) == 2 {
		var err error
		if n, err = strconv.Atoi(args[1]); err != nil || n < 1 {
			return errCaptureUsage
		}
	}
	flags, err := c.captureFlags()
	if err != nil {
		return err
	}
	shots, err := c.readShots()
	if err != nil {
		return err
	}
	if err := c.connect(ctx); err != nil {
		return err
	}
	asset, err := c.assetNamed(ctx, slug)
	if err != nil {
		return err
	}
	keys := url.Values{}
	if thread, ok := c.value("thread"); ok {
		th, err := c.threadOn(ctx, asset.AssetSummary, thread)
		if err != nil {
			return err
		}
		if n == 0 {
			n = th.Version
		}
		if err := anchorKeys(keys, th.Anchor); err != nil {
			return fmt.Errorf("thread %s: %w", id8(th.ID), err)
		}
	}
	if n == 0 {
		if n, err = newestVersion(asset); err != nil {
			return err
		}
	}
	v, err := c.version(ctx, ref(asset.AssetSummary), n)
	if err != nil {
		return err
	}
	if view, ok := c.value("view"); ok {
		if err := viewKeys(keys, asset, view); err != nil {
			return err
		}
	}
	if err := c.lookKeys(ctx, keys, asset, flags.timeout); err != nil {
		return err
	}
	if role, ok := c.value("role"); ok {
		keys.Set("role", role)
	}
	if level, ok := c.value("lod"); ok {
		if err := levelKeys(keys, v, level); err != nil {
			return err
		}
	}
	if v, ok := c.value("cam"); ok {
		camKeys(keys, v)
	}
	for key, values := range flags.query {
		keys[key] = values
	}
	keys.Set("capture", "1")
	keys.Set("size", flags.size)
	if c.has("hold") {
		keys.Set("hold", "1")
	}

	// the pictures' files: one, or a folder of one per shot
	name := strings.ReplaceAll(asset.Slug, "/", "_") + "-v" + strconv.Itoa(n)
	if shots == nil {
		shots = []captureShot{{Name: name, Out: cmp.Or(flags.out, name+".png")}}
	} else {
		for i := range shots {
			shots[i].Out = filepath.Join(cmp.Or(flags.out, name), shots[i].Name+".png")
		}
	}
	for i := range shots {
		if shots[i].Out, err = filepath.Abs(shots[i].Out); err != nil {
			return err
		}
	}
	undo, err := makeFolders(filepath.Dir(shots[0].Out))
	if err != nil {
		return err
	}
	plan := capturePlan{URL: api.AssetURL(c.cfg.URL(), asset.Handle, asset.Slug, n) + "?" + keys.Encode(), Slug: asset.Slug, N: n, Shots: shots,
		TimeoutMs: flags.timeout.Milliseconds(), CDP: flags.cdp, Chromium: derive.Chromium(c.cfg), Measure: flags.measure}
	if c.has("no-overlays") {
		plan.Overlays = new(bool)
	}
	said, err := c.runCapture(ctx, plan)
	if err != nil {
		undo()
		return err
	}
	if c.has("json") {
		var buf bytes.Buffer
		if err := json.Indent(&buf, said, "", "  "); err != nil {
			return err
		}
		c.println(buf.String())
		return nil
	}
	var answer captureAnswer
	if err := json.Unmarshal(said, &answer); err != nil {
		return fmt.Errorf("capture.mjs answered %s: %w", said, err)
	}
	adapter := ""
	if answer.Adapter != nil {
		adapter = answer.Adapter.Description
	}
	for _, s := range answer.Shots {
		c.println(strings.TrimSpace(fmt.Sprintf("%s %d×%d %s %s", s.Out, s.Width, s.Height, answer.Backend, adapter)))
	}
	if m := answer.Measure; m != nil {
		c.println(fmt.Sprintf("%.2f ms a frame over %d frames (%s)", m.MsPerFrame, m.Frames, m.GPUWait))
	}
	return nil
}

// captureOptions are capture's flags that need no server, checked before
// anything runs.
type captureOptions struct {
	size, out, cdp string
	timeout        time.Duration
	measure        int
	query          url.Values
}

func (c *command) captureFlags() (captureOptions, error) {
	o := captureOptions{size: captureSize, timeout: captureTimeout}
	if size, ok := c.value("size"); ok {
		if !sizePattern.MatchString(size) {
			return o, fmt.Errorf("--size %s: give the picture's size as WxH, such as %s", size, captureSize)
		}
		o.size = size
	}
	if secs, err := c.seconds(); err != nil {
		return o, err
	} else if secs != nil {
		if *secs < 1 {
			return o, errors.New("--timeout: give a whole number of seconds above 0")
		}
		o.timeout = time.Duration(*secs) * time.Second
	}
	if _, role := c.value("role"); role {
		if _, level := c.value("lod"); level {
			return o, errors.New("give --role or --lod, not both")
		}
	}
	if frames, ok := c.value("measure"); ok {
		n, err := strconv.Atoi(frames)
		if err != nil || n < 1 {
			return o, fmt.Errorf("--measure %s: give a number of frames above 0", frames)
		}
		o.measure = n
	}
	if cam, ok := c.value("cam"); ok {
		words := strings.Split(cam, ",")
		ok := len(words) == 7 || len(words) == 8
		for _, w := range words {
			if _, err := strconv.ParseFloat(strings.TrimSpace(w), 64); err != nil {
				ok = false
			}
		}
		if !ok {
			return o, fmt.Errorf("--cam %s: give px,py,pz,tx,ty,tz,fov[,height] in metres and degrees", cam)
		}
	}
	if q, ok := c.value("query"); ok {
		var err error
		if o.query, err = url.ParseQuery(q); err != nil {
			return o, fmt.Errorf("--query: give the address's keys as k=v&k=v: %w", err)
		}
	}
	if name, ok := c.value("copy"); ok {
		if !copyNamePattern.MatchString(name) {
			return o, fmt.Errorf("--copy %s: give a copy's name of 1 to 40 lowercase letters, digits and '-', a letter or digit first", name)
		}
		if profile, _ := c.value("profile"); strings.Contains(profile, ":") {
			return o, errors.New("--copy goes with a look's id (--profile ID), not one of its builds")
		}
	}
	o.out, _ = c.value("out")
	o.cdp, _ = c.value("cdp")
	return o, nil
}

// readShots is the list of shots --shots names (a JSON file, or - for
// stdin), each named with a file's name; nil without --shots.
func (c *command) readShots() ([]captureShot, error) {
	from, ok := c.value("shots")
	if !ok {
		return nil, nil
	}
	var data []byte
	var err error
	if from == "-" {
		data, err = io.ReadAll(c.stdin)
	} else {
		data, err = os.ReadFile(from)
	}
	if err != nil {
		return nil, fmt.Errorf("--shots: %w", err)
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	var shots []captureShot
	if err := dec.Decode(&shots); err != nil {
		return nil, fmt.Errorf("--shots: give a JSON array of shots, each {name, view?, cam?, size?, step?}: %w", err)
	}
	if len(shots) == 0 {
		return nil, errors.New("--shots: give one shot or more")
	}
	seen := map[string]bool{}
	for _, s := range shots {
		switch {
		case !shotNamePattern.MatchString(s.Name):
			return nil, fmt.Errorf("--shots: shot %q: give a name of letters, digits, '.', '_' and '-'", s.Name)
		case seen[s.Name]:
			return nil, fmt.Errorf("--shots: two shots are named %q", s.Name)
		}
		seen[s.Name] = true
	}
	return shots, nil
}

// threadOn is the thread of the asset whose id starts with prefix, by
// Spiffa's rule: at least 4 characters, and one thread only.
func (c *command) threadOn(ctx context.Context, asset api.AssetSummary, prefix string) (api.Thread, error) {
	if len(prefix) < 4 {
		return api.Thread{}, fmt.Errorf("--thread %s: give at least 4 characters of its id", prefix)
	}
	var list []api.Thread
	if err := c.client.Do(ctx, http.MethodGet, assetPath(ref(asset))+"/-/threads", nil, &list); err != nil {
		return api.Thread{}, err
	}
	list = slices.DeleteFunc(list, func(th api.Thread) bool { return !strings.HasPrefix(th.ID, prefix) })
	switch len(list) {
	case 0:
		return api.Thread{}, fmt.Errorf("no thread %s on %s", prefix, asset.Slug)
	case 1:
		return list[0], nil
	}
	return api.Thread{}, fmt.Errorf("ambiguous id: %s", prefix)
}

// newestVersion is the number of an asset's newest version that is not
// withdrawn, a draft too.
func newestVersion(asset api.AssetDetail) (int, error) {
	for _, v := range asset.Versions { // newest first
		if !v.Withdrawn {
			return v.Number, nil
		}
	}
	return 0, fmt.Errorf("%s has no version", asset.Slug)
}

// assetMeta is what capture reads of an asset's meta: its own look and the
// owner's bookmarks by their keys, 1 to 9 (api.SavedView).
type assetMeta struct {
	Profile string                     `json:"profile"`
	Views   map[string]json.RawMessage `json:"views"`
}

func metaOf(asset api.AssetDetail) assetMeta {
	var m assetMeta
	_ = json.Unmarshal(asset.Meta, &m) // none, or another shape: no look or bookmark of its own
	return m
}

// viewKeys sets the keys of --view: for 1 to 9 a bookmark's camera and
// view (as Go to view takes them), in place of a thread's; else the named
// view, which takes the place of a thread's camera.
func viewKeys(keys url.Values, asset api.AssetDetail, view string) error {
	if !bookmarkPattern.MatchString(view) {
		// the thread's camera goes, and its projection with it
		keys.Del("cam")
		keys.Del("ortho")
		keys.Set("preset", view)
		return nil
	}
	saved, ok := metaOf(asset).Views[view]
	if !ok {
		return fmt.Errorf("%s has no bookmark %s", asset.Slug, view)
	}
	clear(keys)
	if err := anchorKeys(keys, saved); err != nil {
		return fmt.Errorf("bookmark %s: %w", view, err)
	}
	return nil
}

// viewAnchor is what a model note's anchor (modelanchor.Anchor), or a
// bookmark (api.SavedView, its pose in its view), keeps of the view it was
// made at.
type viewAnchor struct {
	Camera *struct {
		Position   []float64 `json:"position"`
		Target     []float64 `json:"target"`
		FOV        *float64  `json:"fov"`
		Projection string    `json:"projection"`
		Height     *float64  `json:"height"`
	} `json:"camera"`
	View *struct {
		Role     string `json:"role"`
		Level    string `json:"level"`
		Override string `json:"override"`
		Profile  *struct {
			ID       string          `json:"id"`
			Build    string          `json:"build"`
			Settings json.RawMessage `json:"settings"`
		} `json:"profile"`
		Preset  string          `json:"preset"`
		XRay    bool            `json:"xray"`
		Concept *float64        `json:"concept"`
		Fit     string          `json:"fit"`
		Figure  bool            `json:"figure"`
		Line    json.RawMessage `json:"line"`
		Stand   json.RawMessage `json:"stand"`
		Pose    *anchorPose     `json:"pose"`
	} `json:"view"`
	Pose *anchorPose `json:"pose"`
}

// anchorPose is a note's pose (modelanchor.Pose).
type anchorPose struct {
	Clip   string             `json:"clip"`
	Time   *float64           `json:"time"`
	Shapes string             `json:"shapes"`
	Morphs map[string]float64 `json:"morphs"`
}

// anchorKeys sets the address's keys of a note's or a bookmark's view, as
// Go to view shows it (the page's model content goTo): its camera and
// projection, file, override view, look with its settings (Three.js when
// the view names none), Rig X-ray, concept picture, Size, figure, lineup,
// stand and pose; its named view only when it keeps no camera.
func anchorKeys(keys url.Values, raw json.RawMessage) error {
	var a viewAnchor
	if err := json.Unmarshal(raw, &a); err != nil {
		return fmt.Errorf("its view cannot be read: %w", err)
	}
	if a.Camera == nil && a.View == nil {
		return errors.New("it keeps no view to look from")
	}
	if cam := a.Camera; cam != nil && len(cam.Position) == 3 && len(cam.Target) == 3 && cam.FOV != nil {
		values := append(append(slices.Clone(cam.Position), cam.Target...), *cam.FOV)
		if cam.Height != nil {
			values = append(values, *cam.Height)
		}
		words := make([]string, len(values))
		for i, v := range values {
			words[i] = strconv.FormatFloat(v, 'f', 3, 64)
		}
		keys.Set("cam", strings.Join(words, ","))
		if cam.Projection == "orthographic" {
			keys.Set("ortho", "1")
		}
	}
	pose := a.Pose
	if v := a.View; v != nil {
		set := func(key, value string) {
			if value != "" {
				keys.Set(key, value)
			}
		}
		// a note made at a level is seen at it, which names its file
		set("role", cmp.Or(v.Level, v.Role))
		if v.Override != "none" {
			set("o", v.Override)
		}
		keys.Set("profile", "three")
		if p := v.Profile; p != nil {
			look := p.ID
			if p.Build != "" {
				look += ":" + p.Build
			}
			keys.Set("profile", look)
			set("ps", base64JSON(p.Settings))
		}
		if v.XRay {
			keys.Set("xray", "1")
		}
		if v.Concept != nil {
			keys.Set("concept", strconv.FormatFloat(*v.Concept, 'f', -1, 64))
		}
		set("fit", v.Fit)
		if v.Figure {
			keys.Set("figure", "1")
		}
		set("line", base64JSON(v.Line))
		set("stand", base64JSON(v.Stand))
		if a.Camera == nil {
			set("preset", v.Preset)
		}
		if pose == nil {
			pose = v.Pose
		}
	}
	if pose != nil && pose.Clip != "" {
		keys.Set("clip", pose.Clip)
		if pose.Time != nil {
			keys.Set("t", strconv.FormatFloat(*pose.Time, 'f', 3, 64))
		}
		if pose.Shapes == "manual" {
			keys.Set("shapes", "manual")
		}
		if len(pose.Morphs) > 0 {
			data, err := json.Marshal(pose.Morphs)
			if err != nil {
				return err
			}
			keys.Set("mo", base64.RawURLEncoding.EncodeToString(data))
		}
	}
	return nil
}

// base64JSON is a JSON value as the address keeps one (ps, line, stand):
// its compact bytes in unpadded base64url; "" for none, null or {}.
func base64JSON(raw json.RawMessage) string {
	var buf bytes.Buffer
	if json.Compact(&buf, raw) != nil || buf.String() == "null" || buf.String() == "{}" {
		return ""
	}
	return base64.RawURLEncoding.EncodeToString(buf.Bytes())
}

// lookKeys sets the look of --profile, and with --copy NAME the newest
// done build of that copy of it (the asset's own look without --profile),
// which it asks for and waits for up to limit when there is none
// (copyBuild).
func (c *command) lookKeys(ctx context.Context, keys url.Values, asset api.AssetDetail, limit time.Duration) error {
	profile, named := c.value("profile")
	copyName, ok := c.value("copy")
	if !ok {
		if named {
			setLook(keys, profile)
		}
		return nil
	}
	if !named {
		var err error
		if profile, err = c.ownLook(ctx, asset); err != nil {
			return err
		}
	}
	build, err := c.copyBuild(ctx, profile, copyName, limit)
	if err != nil {
		return err
	}
	setLook(keys, profile+":"+build)
	return nil
}

// camKeys sets --cam's camera, in place of a thread's or a bookmark's: a
// perspective one, so the orthographic projection only their own camera
// may carry goes.
func camKeys(keys url.Values, cam string) {
	keys.Set("cam", cam)
	keys.Del("ortho")
}

// setLook sets the look (a profile's id, or id:build), in place of a
// thread's or a bookmark's: their look's settings (ps) go with it when the
// look is another one, as they belong to the look that named them (another
// build of the same look keeps them).
func setLook(keys url.Values, profile string) {
	if keys.Has("ps") && lookID(keys.Get("profile")) != lookID(profile) {
		keys.Del("ps")
	}
	keys.Set("profile", profile)
}

// lookID is the profile's id of a look as the address names it (id or
// id:build).
func lookID(profile string) string {
	id, _, _ := strings.Cut(profile, ":")
	return id
}

// ownLook is the id of an asset's own look, as the viewer chooses it with
// no look in the address (profile-choice.js): the asset's choice, else the
// first profile that draws its kind and is the default for its slug.
func (c *command) ownLook(ctx context.Context, asset api.AssetDetail) (string, error) {
	own := metaOf(asset).Profile
	if own == "" {
		list, err := c.profiles(ctx)
		if err != nil {
			return "", err
		}
		for _, p := range list {
			if slices.Contains(p.Kinds, asset.Kind) && slices.ContainsFunc(p.DefaultFor, func(glob string) bool {
				ok, _ := path.Match(glob, asset.Slug)
				return ok
			}) {
				own = p.ID
				break
			}
		}
	}
	if own == "" || own == "three" {
		return "", fmt.Errorf("--copy: %s is drawn in Three.js; name the look with --profile", asset.Slug)
	}
	return own, nil
}

// copyBuild is the output hash of the newest done build of profile id's
// copy name; with none it waits up to limit for one of that copy queued or
// running, else for one it asks for, and fails naming the state the look
// is then in, building or build-failed.
func (c *command) copyBuild(ctx context.Context, id, name string, limit time.Duration) (string, error) {
	builds := "/api/profiles/" + url.PathEscape(id) + "/builds"
	var list []api.ProfileBuild // newest first
	if err := c.client.Do(ctx, http.MethodGet, builds, nil, &list); err != nil {
		return "", err
	}
	ofCopy := func(states ...string) func(api.ProfileBuild) bool {
		return func(b api.ProfileBuild) bool { return b.Args["copy"] == name && slices.Contains(states, b.State) }
	}
	if i := slices.IndexFunc(list, ofCopy("done")); i >= 0 {
		return list[i].Build, nil
	}
	var b api.ProfileBuild
	if i := slices.IndexFunc(list, ofCopy("queued", "running")); i >= 0 {
		b = list[i]
	} else {
		var err error
		if b, err = c.askBuild(ctx, id, map[string]string{"copy": name}); err != nil {
			return "", err
		}
	}
	fmt.Fprintln(c.stderr, buildName(id, b)+" is "+buildState(b, time.Now())+": waiting for it")
	until := time.Now().Add(limit)
	for b.State == "queued" || b.State == "running" {
		if !time.Now().Before(until) {
			return "", fmt.Errorf("no done build of %s (copy %s) after %d s: building (Build %s is %s)", id, name, int(limit.Seconds()), id8(b.ID),
				buildState(b, time.Now()))
		}
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-time.After(min(buildPoll, time.Until(until))):
		}
		if err := c.client.Do(ctx, http.MethodGet, builds+"/"+url.PathEscape(b.ID), nil, &b); err != nil {
			return "", err
		}
	}
	if b.State != "done" {
		return "", fmt.Errorf("no done build of %s (copy %s): build-failed (Build %s: %s)", id, name, id8(b.ID), b.Error)
	}
	return b.Build, nil
}

// makeFolders makes the folder dir and those above it that are missing,
// and answers what removes the ones it made.
func makeFolders(dir string) (undo func(), err error) {
	top := ""
	for d := dir; ; d = filepath.Dir(d) {
		if _, err := os.Stat(d); err == nil {
			break
		}
		top = d
		if filepath.Dir(d) == d {
			break
		}
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	return func() {
		if top != "" {
			_ = os.RemoveAll(top)
		}
	}, nil
}

// runCapture runs capture.mjs with plan, and answers what it printed; when
// it fails, its words.
func (c *command) runCapture(ctx context.Context, plan capturePlan) (json.RawMessage, error) {
	if c.cfg.Node == "" {
		return nil, config.ErrNoNode
	}
	data, err := json.Marshal(plan)
	if err != nil {
		return nil, err
	}
	// capture.mjs keeps to plan.TimeoutMs itself; past that and its slack
	// it is stopped as Ctrl-C stops it, and closes its browser
	run, cancel := context.WithTimeout(ctx, time.Duration(plan.TimeoutMs)*time.Millisecond+captureSlack)
	defer cancel()
	cmd := exec.CommandContext(run, c.cfg.Node, filepath.Join(c.cfg.DeriveDir, "capture.mjs"))
	// a tree, so that on Windows its browser ends with it
	tree, err := proc.Prepare(cmd, proc.Options{})
	if err != nil {
		return nil, fmt.Errorf("capture.mjs: %w", err)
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
			if strings.HasPrefix(line, "capture: ") {
				return nil, errors.New(strings.TrimSpace(line))
			}
		}
		if run.Err() != nil && ctx.Err() == nil {
			return nil, fmt.Errorf("capture.mjs did not end within %s of its timeout", captureSlack)
		}
		if said != "" {
			return nil, fmt.Errorf("capture.mjs: %w\n%s", err, said)
		}
		return nil, fmt.Errorf("capture.mjs: %w", err)
	}
	return stdout.Bytes(), nil
}
