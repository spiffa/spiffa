package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/spiffa/spiffa/internal/api"
	"github.com/spiffa/spiffa/internal/service"
)

var errProfileUsage = errors.New("usage: spiffa profile list | spiffa profile record ID --dir DIR --entry FILE [--source JSON] " +
	"| spiffa profile retire ID " +
	"| spiffa profile build ID [--copy NAME] [--arg NAME=VALUE]... | spiffa profile builds ID " +
	"| spiffa profile check ID [--build B | --copy NAME] [--model PATH [--file ROLE=PATH]...] [--same JSON]... [--differ JSON]... " +
	"[--camera-differs JSON] [--lod-at D=ROLE,...] [--timeout S] [--json]")

// profile works with the render profiles a project's spiffa.json gives.
// It records a build Spiffa did not make, which only the owner may: an
// agent is refused before it asks the server anything. Anyone lists the
// profiles, asks for a build, lists a profile's builds and checks one
// (profileCheck), and retires a profile of no project (retire), one
// registered before projects had profiles.
func (c *command) profile(ctx context.Context) error {
	args := c.opts.args
	if len(args) == 0 {
		return errProfileUsage
	}
	sub := args[0]
	if c.agent != "" && sub == "record" {
		return errors.New("builds are recorded by the owner: run spiffa profile record in your own terminal")
	}
	switch {
	case sub == "list" && len(args) == 1:
		return c.listProfiles(ctx)
	case sub == "record" && len(args) == 2:
		return c.recordBuild(ctx, args[1])
	case sub == "build" && len(args) == 2:
		return c.buildProfile(ctx, args[1])
	case sub == "retire" && len(args) == 2:
		return c.retireProfile(ctx, args[1])
	case sub == "builds" && len(args) == 2:
		return c.listBuilds(ctx, args[1])
	case sub == "check" && len(args) == 2:
		return c.profileCheck(ctx, args[1])
	}
	return errProfileUsage
}

// retireProfile retires the profile id of no project: no longer listed,
// while its builds and the versions pinned to them stay. The server
// refuses a project's profile: its spiffa.json retires it.
func (c *command) retireProfile(ctx context.Context, id string) error {
	if err := c.connect(ctx); err != nil {
		return err
	}
	if err := c.client.Do(ctx, http.MethodPost, "/api/profiles/"+url.PathEscape(id)+"/retire", nil, nil); err != nil {
		return err
	}
	c.println("Retired profile " + id + ": no longer listed; its builds stay")
	return nil
}

// listBuilds lists a profile's builds, the newest first, each with its
// state (buildState).
func (c *command) listBuilds(ctx context.Context, id string) error {
	if err := c.connect(ctx); err != nil {
		return err
	}
	var builds []api.ProfileBuild
	if err := c.client.Do(ctx, http.MethodGet, "/api/profiles/"+url.PathEscape(id)+"/builds", nil, &builds); err != nil {
		return err
	}
	if len(builds) == 0 {
		c.println(id + " has no builds yet")
		return nil
	}
	now := time.Now()
	for _, b := range builds {
		c.println(buildName(id, b) + ": " + buildState(b, now))
	}
	return nil
}

// buildProfile asks for a build of a profile with its {NAME} arguments
// (buildArgs).
func (c *command) buildProfile(ctx context.Context, id string) error {
	args, err := c.buildArgs()
	if err != nil {
		return err
	}
	if err := c.connect(ctx); err != nil {
		return err
	}
	b, err := c.askBuild(ctx, id, args)
	if err != nil {
		return err
	}
	c.println(buildName(id, b) + ": " + b.State)
	return nil
}

// buildArgs are the {NAME} arguments of a profile's build: each --arg, and
// --copy NAME, which is --arg copy=NAME; nil for none.
func (c *command) buildArgs() (map[string]string, error) {
	args, err := c.pairs("arg", nil)
	if err != nil {
		return nil, err
	}
	if name, ok := c.value("copy"); ok {
		args = maps.Clone(args)
		if args == nil {
			args = map[string]string{}
		}
		args["copy"] = name
	}
	return args, nil
}

// askBuild asks for a build of profile id with args, and returns the build
// queued, or the one still queued that it joined.
func (c *command) askBuild(ctx context.Context, id string, args map[string]string) (api.ProfileBuild, error) {
	var b api.ProfileBuild
	err := c.client.Do(ctx, http.MethodPost, "/api/profiles/"+url.PathEscape(id)+"/builds", service.BuildInput{Args: args}, &b)
	return b, err
}

// buildName is a build of profile id in words: its id's start and its
// arguments.
func buildName(id string, b api.ProfileBuild) string {
	name := "Build " + b.ID[:min(8, len(b.ID))] + " of " + id
	if len(b.Args) > 0 {
		var of []string
		for _, arg := range slices.Sorted(maps.Keys(b.Args)) {
			of = append(of, arg+" "+b.Args[arg])
		}
		name += " (" + strings.Join(of, ", ") + ")"
	}
	return name
}

// buildState is a build's state in words at now: queued behind the builds
// the lane runs before it, waiting for disk room (a queued build with an
// error), running for how long, else its state.
func buildState(b api.ProfileBuild, now time.Time) string {
	switch {
	case b.State == "queued" && b.Error != "":
		return "waiting for disk room"
	case b.State == "queued" && b.Ahead == 1:
		return "queued behind 1 build"
	case b.State == "queued" && b.Ahead > 1:
		return fmt.Sprintf("queued behind %d builds", b.Ahead)
	case b.State == "running":
		if started, err := time.Parse(time.RFC3339, b.Started); err == nil {
			return fmt.Sprintf("running for %d s", max(0, int(now.Sub(started).Seconds())))
		}
	}
	return b.State
}

// buildPoll is how often awaitBuild reads the state of the build it waits
// for.
const buildPoll = 500 * time.Millisecond

// buildLineEvery is how often awaitBuild says how the build stands, and
// buildWaitMax how long it waits at most.
var (
	buildLineEvery = 30 * time.Second
	buildWaitMax   = 45 * time.Minute
)

// awaitBuild waits for a build of profile id with args, over the profile's
// argument defaults, to end, and returns it: the newest one of them queued
// or running, else one it asks for, so that it never queues a second one
// behind one that runs; the list is read right before it asks. It says
// which build it waits for, then how it stands every buildLineEvery, and
// stops waiting after buildWaitMax, saying how it stands then.
func (c *command) awaitBuild(ctx context.Context, id string, args map[string]string) (api.ProfileBuild, error) {
	p, err := c.profileNamed(ctx, id)
	if err != nil {
		return api.ProfileBuild{}, err
	}
	filled := maps.Clone(p.ArgDefaults)
	if filled == nil {
		filled = map[string]string{}
	}
	maps.Copy(filled, args)
	path := "/api/profiles/" + url.PathEscape(id) + "/builds"
	var builds []api.ProfileBuild // newest first
	if err := c.client.Do(ctx, http.MethodGet, path, nil, &builds); err != nil {
		return api.ProfileBuild{}, err
	}
	running := func(b api.ProfileBuild) bool { return b.State == "queued" || b.State == "running" }
	var b api.ProfileBuild
	if i := slices.IndexFunc(builds, func(b api.ProfileBuild) bool { return running(b) && maps.Equal(b.Args, filled) }); i >= 0 {
		b = builds[i]
	} else if b, err = c.askBuild(ctx, id, args); err != nil {
		return api.ProfileBuild{}, err
	}
	c.println(buildName(id, b) + " is " + buildState(b, time.Now()) + ": waiting for it")
	waiting, cancel := context.WithTimeout(ctx, buildWaitMax)
	defer cancel()
	poll, line := time.NewTicker(buildPoll), time.NewTicker(buildLineEvery)
	defer poll.Stop()
	defer line.Stop()
	for running(b) {
		select {
		case <-poll.C:
			err := c.client.Do(waiting, http.MethodGet, path+"/"+url.PathEscape(b.ID), nil, &b)
			if err == nil {
				continue
			}
			if waiting.Err() == nil {
				return api.ProfileBuild{}, err
			}
		case <-line.C:
			c.println(buildName(id, b) + " is " + buildState(b, time.Now()))
			continue
		case <-waiting.Done():
		}
		// the command was stopped, or the wait is at its longest
		if err := ctx.Err(); err != nil {
			return api.ProfileBuild{}, err
		}
		return api.ProfileBuild{}, fmt.Errorf("the build is still %s: spiffa publish again once it is done (spiffa profile builds %s)", buildState(b, time.Now()), id)
	}
	return b, nil
}

func (c *command) listProfiles(ctx context.Context) error {
	if err := c.connect(ctx); err != nil {
		return err
	}
	list, err := c.profiles(ctx)
	if err != nil {
		return err
	}
	for _, p := range list {
		c.println(profileLine(p))
	}
	return nil
}

func (c *command) profiles(ctx context.Context) ([]api.Profile, error) {
	var list []api.Profile
	err := c.client.Do(ctx, http.MethodGet, "/api/profiles", nil, &list)
	return list, err
}

// profileNamed is the registered profile id.
func (c *command) profileNamed(ctx context.Context, id string) (api.Profile, error) {
	list, err := c.profiles(ctx)
	if err != nil {
		return api.Profile{}, err
	}
	for _, p := range list {
		if p.ID == id {
			return p, nil
		}
	}
	return api.Profile{}, fmt.Errorf("no profile %s", id)
}

// recordBuild records the files of a folder as a build of a profile.
func (c *command) recordBuild(ctx context.Context, id string) error {
	in := service.RecordBuildInput{}
	in.Entry, _ = c.value("entry")
	if source, ok := c.value("source"); ok {
		in.Source = json.RawMessage(source)
		if !json.Valid(in.Source) {
			return errors.New("--source: give a JSON object")
		}
	}
	var err error
	if in.Dir, err = c.absValue("dir"); err != nil {
		return err
	}
	if in.Dir == "" || in.Entry == "" {
		return errProfileUsage
	}
	if err := c.connect(ctx); err != nil {
		return err
	}
	var b api.ProfileBuild
	if err := c.client.Do(ctx, http.MethodPost, "/api/profiles/"+url.PathEscape(id)+"/builds/record", in, &b); err != nil {
		return err
	}
	c.println(fmt.Sprintf("Recorded %s build %s", id, b.Build[:min(12, len(b.Build))]))
	return nil
}

// profileLine is a profile in one line: its id, title and current build.
func profileLine(p api.Profile) string {
	current := "no build yet"
	if b := p.Current; b != nil {
		current = "build " + b.Build[:min(12, len(b.Build))] + " made " + stamp(b.Finished)
	}
	return p.ID + "  " + p.Title + "  " + current
}

// absValue is a path flag's value as an absolute path, for the server
// reads it from its own folder; "" when it is not given.
func (c *command) absValue(name string) (string, error) {
	v, ok := c.value(name)
	if !ok {
		return "", nil
	}
	abs, err := filepath.Abs(v)
	if err != nil {
		return "", fmt.Errorf("resolving %s: %w", v, err)
	}
	return abs, nil
}

// commaList is a flag's value split at its commas.
func (c *command) commaList(name string) []string {
	v, ok := c.value(name)
	if !ok {
		return nil
	}
	var out []string
	for item := range strings.SplitSeq(v, ",") {
		if item = strings.TrimSpace(item); item != "" {
			out = append(out, item)
		}
	}
	return out
}

// pairs adds each NAME=VALUE of a repeated flag to into (a new map when
// nil), in order; a NAME= without a value drops the name.
func (c *command) pairs(flag string, into map[string]string) (map[string]string, error) {
	values := c.opts.values[flag]
	if len(values) == 0 {
		return into, nil
	}
	out := maps.Clone(into)
	if out == nil {
		out = map[string]string{}
	}
	for _, pair := range values {
		name, value, ok := strings.Cut(pair, "=")
		if !ok || name == "" {
			return nil, fmt.Errorf("--%s needs NAME=VALUE: %s", flag, pair)
		}
		if value == "" {
			delete(out, name)
			continue
		}
		out[name] = value
	}
	return out, nil
}

// seconds is --timeout as a whole number of seconds, nil when it is not
// given; the server refuses one out of its range, 0 too.
func (c *command) seconds() (*int, error) {
	v, ok := c.value("timeout")
	if !ok {
		return nil, nil
	}
	n, err := strconv.Atoi(strings.TrimSpace(v))
	if err != nil {
		return nil, errors.New("--timeout: give a whole number of seconds, such as 900")
	}
	return &n, nil
}
