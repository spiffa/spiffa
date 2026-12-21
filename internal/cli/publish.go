package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/spiffa/spiffa/internal/api"
	"github.com/spiffa/spiffa/internal/client"
	"github.com/spiffa/spiffa/internal/git"
	"github.com/spiffa/spiffa/internal/links"
	"github.com/spiffa/spiffa/internal/service"
)

var (
	errPublishUsage = errors.New("usage: spiffa publish ASSET --file ROLE=PATH [--file ROLE=PATH]... [--file-meta NAME=JSON]... [--kind KIND] [--name NAME] [--note TEXT] [--label LABEL] [--draft] [--answers ID,ID] [--link TYPE=ASSET]... [--source-json JSON] [--profile ID[:BUILD] [--copy NAME] [--arg NAME=VALUE]...] [--lod KEY=FILE[:NODES][@FROM|%SIZE]]... [--lod-json FILE|-] [--category CATEGORY] [--scene-style NAME] | spiffa publish ASSET --git FILE [--branch BRANCH] [--name NAME] [--category CATEGORY]")
	errPromoteUsage = errors.New("usage: spiffa promote ASSET N")
	errLinkUsage    = errors.New("usage: spiffa link FROM TYPE TO")
)

// publish adds the next version of an asset, made when it is new, from
// local files, which the server reads, in the project of this
// checkout, so that the project's waits and inboxes see it; the version
// records the checkout's folder (folder). It answers the
// threads --answers names and links the asset as --link says;
// --file-meta gives a file its meta (fileMeta); --source-json, a JSON
// object, says where the version came from; --lod and --lod-json give a
// model's LOD levels (levelsGiven); --category the asset's category, which
// it writes into the asset's entry in the checkout's assets.json;
// --scene-style the scene style, one the project allows, a scene is drawn
// with. It
// records the render profile build --profile asks for (profileAsked): with
// no done build of the arguments, once one is (publishBuilt). With --git
// it registers a text in git instead (publishGit).
func (c *command) publish(ctx context.Context) error {
	files := c.opts.values["file"]
	if _, ok := c.value("git"); ok {
		if _, levels := c.value("lod-json"); len(c.opts.args) != 1 || len(files) > 0 || len(c.opts.values["lod"]) > 0 || levels {
			return errPublishUsage
		}
		// a text in git takes its versions, notes and sources from its
		// commits, as the server says when it is given these
		if c.has("draft") {
			return fmt.Errorf("--git takes no --draft: %w", errPublishUsage)
		}
		for _, flag := range []string{"note", "label", "answers", "link", "source-json", "profile", "file-meta"} {
			if len(c.opts.values[flag]) > 0 {
				return fmt.Errorf("--git takes no --%s: %w", flag, errPublishUsage)
			}
		}
		return c.publishGit(ctx, c.opts.args[0])
	}
	if len(c.opts.args) != 1 || len(files) == 0 {
		return errPublishUsage
	}
	slug := c.opts.args[0]
	kind, _ := c.value("kind")
	name, _ := c.value("name")
	note, _ := c.value("note")
	label, _ := c.value("label")
	session, _ := c.value("session")
	category, _ := c.value("category")
	style, _ := c.value("scene-style")
	in := service.PublishInput{Kind: kind, Name: name, Note: note, Label: label, Draft: c.has("draft"), Session: session, Category: category,
		SceneStyle: style}
	for _, f := range files {
		role, path, ok := strings.Cut(f, "=")
		if !ok || role == "" || path == "" {
			return fmt.Errorf("--file needs ROLE=PATH: %s", f)
		}
		// the server reads the file from its own folder
		abs, err := filepath.Abs(path)
		if err != nil {
			return fmt.Errorf("resolving %s: %w", path, err)
		}
		in.Files = append(in.Files, service.FileInput{Path: abs, Role: role})
	}
	if err := fileMeta(in.Files, c.opts.values["file-meta"]); err != nil {
		return err
	}
	levels, err := c.levelsGiven()
	if err != nil {
		return err
	}
	in.LOD = levels
	for _, l := range c.opts.values["link"] {
		typ, to, ok := strings.Cut(l, "=")
		if !ok || typ == "" || to == "" {
			return fmt.Errorf("--link needs TYPE=ASSET: %s", l)
		}
		in.Links = append(in.Links, service.PublishLink{To: to, Type: typ})
	}
	if answers, ok := c.value("answers"); ok {
		for id := range strings.SplitSeq(answers, ",") {
			if id = strings.TrimSpace(id); id != "" {
				in.Answers = append(in.Answers, id)
			}
		}
	}
	if source, ok := c.value("source-json"); ok {
		var object map[string]json.RawMessage
		if json.Unmarshal([]byte(source), &object) != nil || object == nil {
			return errors.New("give --source-json a JSON object")
		}
		in.Source = json.RawMessage(source)
	}
	asked, err := c.profileAsked()
	if err != nil {
		return err
	}
	if asked != nil {
		if in.Profile, err = json.Marshal(asked); err != nil {
			return err
		}
	}
	project, err := c.projectOrNone(ctx)
	if err != nil {
		return err
	}
	in.Project = project
	if in.Folder, err = c.folder(ctx); err != nil {
		return err
	}
	if err := c.connect(ctx); err != nil {
		return err
	}
	v, err := c.publishVersion(ctx, slug, in)
	// only a refusal for want of a done build waits for one; any other,
	// such as a slug taken, is printed as it is
	if he, ok := errors.AsType[*client.HTTPError](err); ok && he.Status == http.StatusConflict && asked != nil && asked.Build == "" &&
		strings.HasPrefix(he.Message, service.NoDoneBuild(asked.ID)) && !strings.HasSuffix(he.Message, service.BuildLaneOff) {
		v, err = c.publishBuilt(ctx, slug, in, *asked)
	}
	if err != nil {
		return err
	}
	url := c.withRemote(ctx, slug, v.Number)
	if v.Draft {
		c.println(fmt.Sprintf("Published %s v%d as a draft: %s", slug, v.Number, url))
	} else {
		c.println(fmt.Sprintf("Published %s v%d: %s", slug, v.Number, url))
	}
	if v.CategoryWrite != nil {
		c.println(v.CategoryWrite.Message)
	}
	return nil
}

// publishGit registers the text file --git names, in a checkout, as a
// text in git: each commit of the branch, --branch or the checkout's own,
// that changes the file becomes its next version. It says so when the
// file has changes not committed, which Spiffa does not see.
func (c *command) publishGit(ctx context.Context, slug string) error {
	file, _ := c.value("git")
	branch, _ := c.value("branch")
	kind, _ := c.value("kind")
	name, _ := c.value("name")
	session, _ := c.value("session")
	category, _ := c.value("category")
	// the server reads the file from its own folder
	abs, err := filepath.Abs(file)
	if err != nil {
		return fmt.Errorf("resolving %s: %w", file, err)
	}
	in := service.PublishInput{Kind: kind, Name: name, Session: session, Category: category, Git: &service.GitTextInput{Path: abs, Branch: branch}}
	if err := c.connect(ctx); err != nil {
		return err
	}
	v, err := c.publishVersion(ctx, slug, in)
	if err != nil {
		return err
	}
	c.println(fmt.Sprintf("Published %s v%d: %s", slug, v.Number, c.withRemote(ctx, slug, v.Number)))
	if v.Notice != "" {
		c.println(v.Notice)
	}
	return nil
}

// fileMeta gives files their meta as --file-meta NAME=JSON says, each a
// JSON object for the one file whose base name is NAME, such as the model
// roles a flow map paints. A NAME given twice, one no file has or two files
// share, and a value that is not an object are refused.
func fileMeta(files []service.FileInput, metas []string) error {
	given := map[string]bool{}
	for _, m := range metas {
		name, meta, ok := strings.Cut(m, "=")
		if !ok || name == "" || meta == "" {
			return fmt.Errorf("--file-meta needs NAME=JSON: %s", m)
		}
		if given[name] {
			return fmt.Errorf("--file-meta %s is given twice", name)
		}
		given[name] = true
		var object map[string]json.RawMessage
		if json.Unmarshal([]byte(meta), &object) != nil || object == nil {
			return fmt.Errorf("--file-meta %s: give a JSON object", name)
		}
		named := -1
		for i, f := range files {
			if filepath.Base(f.Path) != name {
				continue
			}
			if named >= 0 {
				return fmt.Errorf("--file-meta %s: two files are named %s", name, name)
			}
			named = i
		}
		if named < 0 {
			return fmt.Errorf("--file-meta %s: no --file is named %s", name, name)
		}
		files[named].Meta = json.RawMessage(meta)
	}
	return nil
}

// folder is the root of the checkout --repo or the working directory is
// in, which a version records, else the working directory when git says it
// is in no repository.
func (c *command) folder(ctx context.Context) (string, error) {
	folder, err := c.repo(ctx)
	if _, named := c.value("repo"); !named && git.IsNotRepository(err) {
		here, err := filepath.Abs(".")
		if err != nil {
			return "", err
		}
		// as the server records it, and git names a checkout's
		return links.Resolve(here)
	}
	return folder, err
}

// publishVersion sends a publish of the next version of slug.
func (c *command) publishVersion(ctx context.Context, slug string, in service.PublishInput) (api.VersionDetail, error) {
	var v api.VersionDetail
	// the server reads the files for up to service.IngestTimeout, past a
	// request's usual bound
	err := c.client.DoWithin(ctx, service.PublishTimeout+time.Minute, http.MethodPost, assetPath(slug)+"/-/versions", in, &v)
	return v, err
}

// publishBuilt publishes in, which the server refused as no done build of
// the profile asked for has its arguments: once a build of them has ended
// (awaitBuild), with that build when it is done; when it failed, as it
// is, which the server refuses with the build's error and the end of its
// log.
func (c *command) publishBuilt(ctx context.Context, slug string, in service.PublishInput, asked profileRequest) (api.VersionDetail, error) {
	b, err := c.awaitBuild(ctx, asked.ID, asked.Args)
	if err != nil {
		return api.VersionDetail{}, err
	}
	if b.State == "done" {
		if in.Profile, err = json.Marshal(profileRequest{ID: asked.ID, Build: b.Build}); err != nil {
			return api.VersionDetail{}, err
		}
	}
	return c.publishVersion(ctx, slug, in)
}

// profileRequest is the render profile a version is published with:
// {id}, {id, args} or {id, build}.
type profileRequest struct {
	ID    string            `json:"id"`
	Args  map[string]string `json:"args,omitempty"`
	Build string            `json:"build,omitempty"`
}

// profileAsked is the render profile --profile ID[:BUILD] asks for, with
// the arguments --copy NAME (--arg copy=NAME) and --arg NAME=VALUE give;
// nil without --profile.
func (c *command) profileAsked() (*profileRequest, error) {
	args, err := c.buildArgs()
	if err != nil {
		return nil, err
	}
	named, ok := c.value("profile")
	if !ok {
		if args != nil {
			return nil, errors.New("--copy and --arg go with --profile")
		}
		return nil, nil
	}
	id, build, _ := strings.Cut(named, ":")
	return &profileRequest{ID: id, Args: args, Build: build}, nil
}

// promote makes draft N of an asset its newest version.
func (c *command) promote(ctx context.Context) error {
	if len(c.opts.args) != 2 {
		return errPromoteUsage
	}
	slug := c.opts.args[0]
	n, err := strconv.Atoi(c.opts.args[1])
	if err != nil || n < 1 {
		return errPromoteUsage
	}
	if err := c.connect(ctx); err != nil {
		return err
	}
	var v api.VersionBrief
	if err := c.client.Do(ctx, http.MethodPost, assetPath(slug)+"/-/versions/"+strconv.Itoa(n)+"/promote", nil, &v); err != nil {
		return err
	}
	c.println(fmt.Sprintf("%s v%d is the newest version: %s", slug, v.Number, c.withRemote(ctx, slug, v.Number)))
	return nil
}

// link links an asset to another: made_from, implements, plans, part_of,
// replaces, uses, reference or related, with --note saying why.
func (c *command) link(ctx context.Context) error {
	if len(c.opts.args) != 3 {
		return errLinkUsage
	}
	note, _ := c.value("note")
	in := service.LinkInput{From: c.opts.args[0], Type: c.opts.args[1], To: c.opts.args[2], Note: note}
	if err := c.connect(ctx); err != nil {
		return err
	}
	var l api.Link
	if err := c.client.Do(ctx, http.MethodPost, "/api/links", in, &l); err != nil {
		return err
	}
	c.println(fmt.Sprintf("Link %d: %s %s %s.", l.ID, l.From, l.Type, l.To))
	return nil
}
