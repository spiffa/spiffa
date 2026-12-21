package cli

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/spiffa/spiffa/internal/api"
	"github.com/spiffa/spiffa/internal/client"
	"github.com/spiffa/spiffa/internal/git"
	"github.com/spiffa/spiffa/internal/install"
	"github.com/spiffa/spiffa/internal/service"
)

// gitTimeout bounds each git command the CLI runs itself.
const gitTimeout = 30 * time.Second

func (c *command) git(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(ctx, gitTimeout)
}

// repo is the root of the checkout --repo or the working directory is in.
func (c *command) repo(ctx context.Context) (string, error) {
	dir, _ := c.value("repo")
	abs, err := filepath.Abs(dir)
	if err != nil {
		return "", fmt.Errorf("resolving %s: %w", dir, err)
	}
	ctx, cancel := c.git(ctx)
	defer cancel()
	return git.Toplevel(ctx, abs)
}

// project is the project of the checkout --repo or the working directory is
// in: the git directory its worktrees share, as assets record it.
func (c *command) project(ctx context.Context) (string, error) {
	dir, _ := c.value("repo")
	abs, err := filepath.Abs(dir)
	if err != nil {
		return "", fmt.Errorf("resolving %s: %w", dir, err)
	}
	ctx, cancel := c.git(ctx)
	defer cancel()
	return git.CommonDir(ctx, abs)
}

// projectOrNone is the project, or "" when git says the working directory
// is in no repository; a --repo that is in none, and git failing otherwise,
// are errors.
func (c *command) projectOrNone(ctx context.Context) (string, error) {
	project, err := c.project(ctx)
	if _, named := c.value("repo"); !named && git.IsNotRepository(err) {
		return "", nil
	}
	return project, err
}

// codeReviews lists the code reviews query picks.
func (c *command) codeReviews(ctx context.Context, query url.Values) ([]api.AssetSummary, error) {
	query.Set("kind", "code")
	var list []api.AssetSummary
	err := c.client.Do(ctx, http.MethodGet, "/api/assets?"+query.Encode(), nil, &list)
	return list, err
}

// assetPath is the API path of an asset; slugs keep their slashes, and
// each segment is escaped, so that a '?' or '#' in a name is part of it,
// not a query or fragment that cuts it short.
func assetPath(slug string) string {
	segments := strings.Split(slug, "/")
	for i, s := range segments {
		segments[i] = url.PathEscape(s)
	}
	return "/api/assets/" + strings.Join(segments, "/")
}

// ref names asset in the API paths of the requests that follow its read:
// <handle>:<slug>, -:<slug> for one in no project, which is that asset
// whatever project the checkout sends, as a <handle>:<slug> the command was
// given is another project's.
func ref(asset api.AssetSummary) string {
	return cmp.Or(asset.Handle, api.NoProject) + ":" + asset.Slug
}

// argOrReview is the asset the command's first argument names, else
// --review's; "" for neither.
func (c *command) argOrReview() string {
	if len(c.opts.args) > 0 {
		return c.opts.args[0]
	}
	review, _ := c.value("review")
	return review
}

// assetNamed is the asset with that slug, or for "" the code review of this
// checkout that was opened or written on last. A review opened in another
// worktree of the repository is not this checkout's.
func (c *command) assetNamed(ctx context.Context, slug string) (api.AssetDetail, error) {
	if slug == "" {
		repo, err := c.repo(ctx)
		if err != nil {
			return api.AssetDetail{}, err
		}
		list, err := c.codeReviews(ctx, url.Values{"repo": {repo}, "sort": {"active"}})
		if err != nil {
			return api.AssetDetail{}, err
		}
		if len(list) == 0 {
			return api.AssetDetail{}, fmt.Errorf("no review for %s; run spiffa open first", repo)
		}
		slug = list[0].Slug
	}
	var asset api.AssetDetail
	err := c.client.Do(ctx, http.MethodGet, assetPath(slug), nil, &asset)
	return asset, err
}

// latestReview is the code review --review names, else the review of this
// checkout that was opened or written on last (assetNamed), with its latest
// version.
func (c *command) latestReview(ctx context.Context) (api.AssetDetail, api.VersionDetail, error) {
	slug, _ := c.value("review")
	review, err := c.assetNamed(ctx, slug)
	if err != nil {
		return api.AssetDetail{}, api.VersionDetail{}, err
	}
	if review.Kind != "code" || review.Latest == nil {
		return api.AssetDetail{}, api.VersionDetail{}, fmt.Errorf("%s is not a code review", review.Slug)
	}
	latest, err := c.version(ctx, ref(review.AssetSummary), review.Latest.Number)
	return review, latest, err
}

// version reads version n of an asset.
func (c *command) version(ctx context.Context, slug string, n int) (api.VersionDetail, error) {
	var v api.VersionDetail
	err := c.client.Do(ctx, http.MethodGet, assetPath(slug)+"/-/versions/"+strconv.Itoa(n), nil, &v)
	return v, err
}

func (c *command) open(ctx context.Context) error {
	repo, err := c.repo(ctx)
	if err != nil {
		return err
	}
	gctx, cancel := c.git(ctx)
	defer cancel()
	base, _ := c.value("base")
	items, err := service.CodeItems(gctx, repo, c.opts.args, base)
	if err != nil {
		return err
	}
	if err := c.connect(ctx); err != nil {
		return err
	}
	title, _ := c.value("title")
	note, _ := c.value("note")
	var review api.AssetSummary
	body := service.OpenCodeInput{Repo: repo, Items: items, Title: title, Note: note}
	if err := c.client.Do(ctx, http.MethodPost, "/api/code", body, &review); err != nil {
		return err
	}
	if !c.has("no-browser") {
		c.openLink(ctx, review.URL)
	}
	c.println(review.Name, c.withRemote(ctx, review.Slug, 0), fmt.Sprintf("review %s, %d open threads", review.Slug, review.Open))
	return nil
}

func (c *command) list(ctx context.Context) error {
	if err := c.connect(ctx); err != nil {
		return err
	}
	query := url.Values{}
	if _, ofRepo := c.value("repo"); ofRepo {
		project, err := c.project(ctx)
		if err != nil {
			return err
		}
		query.Set("project", project)
	}
	list, err := c.codeReviews(ctx, query)
	if err != nil {
		return err
	}
	for _, r := range list {
		c.println(fmt.Sprintf("%s  %d open  %s  %s", r.Slug, r.Open, r.Name, r.Repo))
	}
	return nil
}

// start starts this home's server as a command that needs it does
// (client.Ensure): in the background, or through spiffa install's service, and
// in place of one of an older version; one of this version or a newer that
// runs already is left as it is. The desktop app's start is startForApp.
func (c *command) start(ctx context.Context) error {
	if c.has("unless-stopped") {
		return errors.New("--unless-stopped is for spiffa start --app")
	}
	if err := c.client.Ensure(ctx); err != nil {
		return err
	}
	version := c.cfg.Version
	if h, err := c.client.Running(ctx); err == nil && h != nil {
		version = h.Version // a newer one's, which start leaves
	}
	c.println(fmt.Sprintf("running on %s (version %s)", c.cfg.URL(), version))
	return nil
}

func (c *command) status(ctx context.Context) error {
	h, err := c.client.Running(ctx)
	if err != nil {
		return err
	}
	if h == nil {
		c.println("not running")
		return nil
	}
	home := h.Home
	if home == "" {
		home = c.cfg.Home
	}
	// the server's log: the journal under systemd
	logs := h.Log
	if logs == "" {
		logs = filepath.Join(home, "server.log")
	}
	is := "running"
	if h.Starting {
		is = "starting"
	}
	lines := []string{fmt.Sprintf("%s on %s (%sversion %s, reviews in %s)", is, c.cfg.URL(), client.Pid(h, ", "), h.Version, home),
		"log: " + logs}
	if h.Starting { // it tells nothing of remote access yet
		c.println(lines...)
		return nil
	}
	lines = append(lines, c.remoteLines(ctx, h, logs)...)
	c.println(lines...)
	return nil
}

// running is this home's server, nil when none runs, or where nothing tells on
// which port one would: the settings name none, and no server noted its own
// (client.Where).
func (c *command) running(ctx context.Context) (*api.Health, error) {
	if c.cfg.Port == 0 {
		return nil, nil
	}
	return c.client.Running(ctx)
}

// stop stops this home's server: its service, when spiffa install set one
// up, which a command that needs the server starts again, and a server no
// service runs, one that is still starting too (client.Client.EndStart), and
// returns once it has ended. The quick tunnel goes with the server that ran
// it; one that a service runs stays, and stop says so (install.StopTunnel).
// Ctrl+C ends the wait alone: what was asked to stop goes on ending. That the
// user stopped it is kept (client.WasStopped).
func (c *command) stop(ctx context.Context) error {
	err := c.stopAll(ctx)
	if ctx.Err() != nil {
		return errors.New("stopped waiting: a Spiffa that was asked to stop goes on ending; spiffa status tells how it is")
	}
	return err
}

func (c *command) stopAll(ctx context.Context) error {
	stopped, err := c.stopServer(ctx)
	if err != nil {
		return err
	}
	if c.has("keep-tunnel") { // which the next server goes on with
		if install.QuickTunnelRuns(ctx, c.cfg) {
			c.println("the quick tunnel runs on, at the same address, for the next server")
		}
		return nil
	}
	says, err := install.StopTunnel(ctx, c.cfg, func() error {
		// a server that is ending may start the tunnel once more
		err := c.client.Ended(ctx, stopped.Found)
		if err != nil && stopped.Found {
			return fmt.Errorf("the quick tunnel still runs: %w", err)
		}
		return err
	})
	if says != "" {
		c.println(says)
	}
	return err
}

// stopServer stops the server, says so once it has ended, and tells what it
// was.
func (c *command) stopServer(ctx context.Context) (stopped client.Stopped, err error) {
	stopped, err = c.client.Stop(ctx)
	if err == nil && stopped.Found && stopped.Service == "" {
		err = c.client.Gone(ctx, stopped)
	}
	// "stopped" is true once no server holds the home: who goes by it may
	// open the database
	if err == nil && stopped.Found {
		err = c.client.Ended(ctx, true)
	}
	switch {
	case err != nil:
	case stopped.Killed:
		c.println("stopped; it did not end by itself, and was killed")
	case stopped.Service != "":
		c.println("stopped " + stopped.Service)
	case stopped.Found:
		c.println("stopped")
	default:
		c.println("not running")
	}
	return stopped, err
}

// changeThread answers a thread, given by its id or a prefix of it, and
// resolves it, fixed in the version --fixed-in names, or reopens it.
func (c *command) changeThread(ctx context.Context, id string, text string, setResolved bool, resolved bool) error {
	if id == "" {
		return errThreadID
	}
	fixedIn, err := c.fixedIn(setResolved && resolved)
	if err != nil {
		return err
	}
	if err := c.connect(ctx); err != nil {
		return err
	}
	path := "/api/threads/" + url.PathEscape(id)
	var thread string
	if text != "" {
		var reply api.Comment
		if err := c.client.Do(ctx, http.MethodPost, path+"/comments", service.ReplyInput{Body: text, Resolve: setResolved && resolved, FixedIn: fixedIn}, &reply); err != nil {
			return err
		}
		thread = reply.Thread
	}
	if setResolved && text == "" {
		var th api.Thread
		if err := c.client.Do(ctx, http.MethodPatch, path, service.ResolveInput{Resolved: &resolved, FixedIn: fixedIn}, &th); err != nil {
			return err
		}
		thread = th.ID
	}
	c.println("thread " + thread[:min(8, len(thread))] + " updated")
	return nil
}

// errCommentUsage is spiffa comment's usage.
var errCommentUsage = errors.New("usage: spiffa comment ID TEXT [--attach PATH]... [--role ROLE]")

// comment answers a thread with local files attached
// (service.PathAttachment): each --attach in the role --role, under its own
// name; --role without --attach is refused. Its text is the arguments after
// the thread's id, or stdin for -.
func (c *command) comment(ctx context.Context) error {
	args := c.opts.args
	if len(args) < 2 {
		return errCommentUsage
	}
	role, hasRole := c.value("role")
	if hasRole && len(c.opts.values["attach"]) == 0 {
		return errors.New("--role goes with --attach: give the files to attach")
	}
	text := strings.Join(args[1:], " ")
	if text == "-" {
		data, err := io.ReadAll(c.stdin)
		if err != nil {
			return fmt.Errorf("reading the text from stdin: %w", err)
		}
		text = strings.TrimRight(string(data), "\n")
	}
	if strings.TrimSpace(text) == "" {
		return errCommentUsage
	}
	in := service.ReplyInput{Body: text}
	for _, path := range c.opts.values["attach"] {
		// the server reads the file from its own folder
		abs, err := filepath.Abs(path)
		if err != nil {
			return fmt.Errorf("resolving %s: %w", path, err)
		}
		in.Attachments = append(in.Attachments, service.PathAttachment(abs, role, ""))
	}
	if err := c.connect(ctx); err != nil {
		return err
	}
	var reply api.Comment
	// the server reads the files for up to service.IngestTimeout, as a publish does
	if err := c.client.DoWithin(ctx, service.PublishTimeout+time.Minute, http.MethodPost, "/api/threads/"+url.PathEscape(args[0])+"/comments", in, &reply); err != nil {
		return err
	}
	c.println("thread " + id8(reply.Thread) + " updated")
	return nil
}

// fixedIn is the version --fixed-in names, 0 without it; it goes with
// resolving a thread only.
func (c *command) fixedIn(resolving bool) (int, error) {
	v, given := c.value("fixed-in")
	if !given {
		return 0, nil
	}
	if !resolving {
		return 0, errors.New("--fixed-in goes with resolving the thread: give --resolve, or spiffa resolve ID --fixed-in N")
	}
	n, err := strconv.Atoi(strings.TrimSpace(v))
	if err != nil || n < 1 {
		return 0, errors.New("--fixed-in: give a version number, such as 2")
	}
	return n, nil
}

// errThreadID refuses an empty thread id, which every id starts with.
var errThreadID = errors.New("thread id required")

// itemNumber reads --item as a whole number.
func itemNumber(v string) (int, error) {
	return strconv.Atoi(strings.TrimSpace(v))
}
