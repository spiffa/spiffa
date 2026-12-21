package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/spiffa/spiffa/internal/api"
	"github.com/spiffa/spiffa/internal/lod"
	"github.com/spiffa/spiffa/internal/service"
)

// projectIn is the project of a tool on a project's data: the caller's
// checkout, whose project Spiffa learns (service.ScopeOf).
type projectIn struct {
	Project string `json:"project" jsonschema:"any folder of your checkout: your working directory"`
}

func (p projectIn) projectRef() string { return p.Project }

// scoped is the input of a tool that needs its project (projectIn).
type scoped interface{ projectRef() string }

// errNoProject refuses a call with a blank project.
var errNoProject = refusef("project: give any folder of your checkout: your working directory")

type listAssetsIn struct {
	projectIn
	Kind     string   `json:"kind,omitempty" jsonschema:"code, text, image, model, scene, video or audio; every kind when left out"`
	Query    string   `json:"query,omitempty" jsonschema:"words, or part of a slug or name, to find"`
	Waiting  bool     `json:"waiting,omitempty" jsonschema:"only the assets with something for the owner to do: the latest version without a verdict (an imported one only once an agent replied, or a thread or a version was added, after the import), or a thread an agent wrote on last"`
	Category string   `json:"category,omitempty" jsonschema:"only the assets in this category and those under it, such as environment or environment/trees"`
	Pending  bool     `json:"pending,omitempty" jsonschema:"in place of the assets, the project's assets.json changes waiting for a branch (Spiffa never writes the main checkout): asset, what changed, why and when"`
	Pick     []string `json:"pick,omitempty" jsonschema:"writes these assets' pending assets.json changes (slugs, or [\"all\"]) into the assets.json of the checkout of project, your own worktree, never the main checkout; commit it with your work"`
}

type assetIn struct {
	projectIn
	Asset string `json:"asset" jsonschema:"the asset's slug, such as char-06 or char-06/head"`
}

type fileIn struct {
	Path string         `json:"path" jsonschema:"the file's absolute path on the local machine, in a folder the project allows: its checkouts, its spiffa.json roots, SPIFFA_ROOTS"`
	Role string         `json:"role" jsonschema:"what the file is to the asset: model, image, video, audio, text, scene, data, kit, reference, attachment, flow, source, parts, lineup (a lineup's members, checked at publish), or lod:<name>, variant:<name>, texture:<name>, render:<view>, mix:<name>, situation:<name>, flow:<mesh, lowercase>, scene:<key>, data:<key> (a scene's draw list and the project's data it was made from, the key its seed, or the seed and -rev); mix:<mix> files are named <situation>.<ext>, a listening room's cells"`
	Name string         `json:"name,omitempty" jsonschema:"the file's name in the version; its base name when left out"`
	Meta map[string]any `json:"meta,omitempty" jsonschema:"what the file's row keeps about it, a JSON object of at most 4096 bytes, such as {models: [model]}: the model roles a flow map paints, for a version with several flow maps; or a video's {uiZones: [{name, top, bottom, left, right}]}: the parts of the frame the project's UI covers, each edge 0-1 of the frame from its top left, read from the project's own source, never typed"`
}

type linkIn struct {
	To   string `json:"to" jsonschema:"the slug of the asset linked to"`
	Type string `json:"type" jsonschema:"made_from, implements, plans, part_of, replaces, uses, reference or related"`
}

type profileIn struct {
	ID    string            `json:"id" jsonschema:"the profile's id, such as mygame; three is Spiffa's own Three.js"`
	Args  map[string]string `json:"args,omitempty" jsonschema:"its build's arguments, such as {copy: try-sway}: the newest done build of them; the default arguments when left out"`
	Build string            `json:"build,omitempty" jsonschema:"an exact build, in place of args: its output hash, or the first 12 hex digits of it"`
}

type gitIn struct {
	Path   string `json:"path" jsonschema:"the text file's absolute path in a checkout, in a folder the project allows (its checkouts, its spiffa.json roots, SPIFFA_ROOTS), such as docs/plan.md of your working directory"`
	Branch string `json:"branch,omitempty" jsonschema:"the branch whose commits are the versions; the checkout's own when left out"`
}

type levelIn struct {
	Key   string   `json:"key" jsonschema:"model for the first level, lod:<name> for the others, such as lod:far"`
	Label string   `json:"label,omitempty" jsonschema:"the level's name when not Model, Mid or Far by its key"`
	File  string   `json:"file" jsonschema:"the role of the .glb of the version the level draws, model or lod:<name>"`
	Nodes []string `json:"nodes,omitempty" jsonschema:"the nodes it shows, node names or paths, * a wildcard, each with its subtree; the whole file when left out"`
	From  *float64 `json:"from,omitempty" jsonschema:"the distance in metres from which it is drawn"`
	Size  *float64 `json:"size,omitempty" jsonschema:"the share of the view's height, such as 0.04, below which it is drawn"`
}

type publishIn struct {
	projectIn
	Asset      string     `json:"asset" jsonschema:"the asset's slug: lowercase letters, digits, '.', '_', '-' and '/', such as char-06/head, with no part v followed by a number (v/2); a new one is made"`
	Kind       string     `json:"kind,omitempty" jsonschema:"the kind of a new asset: text, image, model, scene, video or audio. A code review gets its versions from open_code_review"`
	Name       string     `json:"name,omitempty" jsonschema:"the name of a new asset; its slug when left out"`
	Files      []fileIn   `json:"files,omitempty" jsonschema:"the version's files"`
	Git        *gitIn     `json:"git,omitempty" jsonschema:"in place of files, a text in git, such as a plan or a spec: each commit of the branch that changes the file becomes the next version on its own, with the commit's subject as its note. Give the asset's slug, and a new one's name; registering it again answers the same asset"`
	Note       string     `json:"note,omitempty" jsonschema:"what changed and what to look at"`
	Label      string     `json:"label,omitempty" jsonschema:"a short label, such as a candidate's letter"`
	Draft      bool       `json:"draft,omitempty" jsonschema:"a test build: never the latest version, and no notice to the owner"`
	Answers    []string   `json:"answers,omitempty" jsonschema:"the threads this version answers; each gets 'Answered in v<n>'"`
	Links      []linkIn   `json:"links,omitempty" jsonschema:"links from the asset to others"`
	Profile    *profileIn `json:"profile,omitempty" jsonschema:"the render profile the version is seen in: {id}, its newest done build of the default arguments, {id, args} or {id, build}; the version records the exact build. With no done build of the arguments, the refusal says whether one is running (publish again once it is done), the last one failed (with the end of its log), or how to ask for one"`
	Session    string     `json:"session,omitempty" jsonschema:"your session, such as your session id; 'default' when left out. A session that never looked starts here: its first wait waits for feedback from this version on"`
	LOD        []levelIn  `json:"lod,omitempty" jsonschema:"the version's LOD levels, nearest first: [{key: model | lod:<name>, file: the role of a .glb of the version, nodes?: node names or paths, * a wildcard, from?: metres, size?: share of the view}]; nodes no level names always show. With version and no files: change that version's levels (yours, or any as the owner)"`
	Version    int        `json:"version,omitempty" jsonschema:"with lod and no files: the version whose levels to change, in place of publishing one"`
	Category   string     `json:"category,omitempty" jsonschema:"the asset's category, lowercase words joined by '/', such as environment/trees; a part shows its asset's. With no files, no git and no version: set only the category"`
	SceneStyle string     `json:"scene_style,omitempty" jsonschema:"the scene style a scene is drawn with: the name of one the project's spiffa.json allows (sceneStyles); with one style allowed it is used without a name"`
}

type versionIn struct {
	projectIn
	Asset   string `json:"asset" jsonschema:"the asset's slug"`
	Version int    `json:"version" jsonschema:"the draft's version number"`
}

type openCodeIn struct {
	projectIn
	Repo     string   `json:"repo" jsonschema:"an absolute folder of the checkout"`
	Branches []string `json:"branches,omitempty" jsonschema:"the branches under review, each against the one before it, the first against base; the checked-out branch when left out"`
	Range    string   `json:"range,omitempty" jsonschema:"a range such as main..feat, in place of branches"`
	Base     string   `json:"base,omitempty" jsonschema:"the branch the first one is compared with; when left out, the default branch (origin's, else main or master), local or origin's, whichever contains the other"`
	Title    string   `json:"title,omitempty" jsonschema:"the review's name; a review opened again is renamed"`
	Note     string   `json:"note,omitempty" jsonschema:"your note on the newest code, such as what changed and what to look at: the version recorded now has it when a branch moved, else the newest version gets it unless it has a note"`
}

type listThreadsIn struct {
	projectIn
	Asset        string `json:"asset,omitempty" jsonschema:"the asset's slug; every asset's threads in the project when left out"`
	Version      int    `json:"version,omitempty" jsonschema:"only the threads written on this version of the asset"`
	Status       string `json:"status,omitempty" jsonschema:"open (when left out), resolved or all"`
	AwaitingOnly bool   `json:"awaiting_only,omitempty" jsonschema:"only the threads awaiting an agent's answer: the owner wrote last"`
	SinceCursor  bool   `json:"since_cursor,omitempty" jsonschema:"only the threads new to your session: changed since it last looked, or passed over by a look or wait before. Looking moves its cursor; the owner's feedback it does not list stays new to your waits"`
	Session      string `json:"session,omitempty" jsonschema:"your session, such as your session id; 'default' when left out"`
	On           int    `json:"on,omitempty" jsonschema:"with asset: the version each note on a model, a scene, a picture or a passage is placed on, Current, Moved or Outdated; each asset's latest when left out"`
}

type threadIn struct {
	ID string `json:"id" jsonschema:"the thread's id, or a unique prefix of it of 4 or more characters"`
	On int    `json:"on,omitempty" jsonschema:"the version a note on a model, a scene, a picture or a passage is placed on, Current, Moved or Outdated; its asset's latest when left out"`
}

type attachmentIn struct {
	Path string `json:"path" jsonschema:"the file's absolute path on the local machine, in a folder the thread's project allows: its checkouts, its spiffa.json roots, SPIFFA_ROOTS"`
	Role string `json:"role,omitempty" jsonschema:"screenshot, preview or attachment; attachment when left out"`
	Name string `json:"name,omitempty" jsonschema:"the name the owner sees; the file's base name when left out"`
}

type replyIn struct {
	Thread      string         `json:"thread" jsonschema:"the thread's id, or a unique prefix of it of 4 or more characters"`
	Text        string         `json:"text" jsonschema:"the reply, in Markdown"`
	Resolve     bool           `json:"resolve,omitempty" jsonschema:"resolve the thread with the reply"`
	FixedIn     int            `json:"fixed_in,omitempty" jsonschema:"with resolve: the version that fixed it"`
	Attachments []attachmentIn `json:"attachments,omitempty" jsonschema:"local files attached to the reply, such as a render or a log"`
}

type newThreadIn struct {
	projectIn
	Asset       string         `json:"asset" jsonschema:"the asset's slug"`
	Version     int            `json:"version,omitempty" jsonschema:"the version the question is on; the latest when left out"`
	Anchor      map[string]any `json:"anchor,omitempty" jsonschema:"the spot, in its medium's shape, such as {kind: code, item, path, side, line}; {kind: image, name, point: [x, y]} or {kind: image, name, rect: [x, y, w, h]} on the picture file name, from 0 to 1 across and down from its top left; or {kind: text, name, quote} on the text file name, quote the passage's exact source (markdown as written, up to 2000 characters), with its start and end in code points when you have them. Spiffa fills the rest of a passage's anchor, and refuses a quote found more than once: send a longer one. A general question when left out"`
	FileRole    string         `json:"file_role,omitempty" jsonschema:"the role of the file the spot is on, such as image or render:front"`
	Text        string         `json:"text" jsonschema:"the question, in Markdown"`
	Attachments []attachmentIn `json:"attachments,omitempty" jsonschema:"local files attached to the question, such as a render or a log"`
}

// attachments are files an agent attaches by path (service.PathAttachment);
// nil for none.
func attachments(in []attachmentIn) []service.AttachmentInput {
	var out []service.AttachmentInput
	for _, a := range in {
		out = append(out, service.PathAttachment(a.Path, a.Role, a.Name))
	}
	return out
}

type resolveIn struct {
	Thread  string `json:"thread" jsonschema:"the thread's id, or a unique prefix of it of 4 or more characters"`
	FixedIn int    `json:"fixed_in,omitempty" jsonschema:"the version that fixed it"`
}

type reopenIn struct {
	Thread string `json:"thread" jsonschema:"the thread's id, or a unique prefix of it of 4 or more characters"`
}

type linkAssetsIn struct {
	projectIn
	From string `json:"from" jsonschema:"the slug of the asset linked from"`
	To   string `json:"to" jsonschema:"the slug of the asset linked to"`
	Type string `json:"type" jsonschema:"made_from, implements, plans, part_of, replaces, uses, reference or related"`
	Note string `json:"note,omitempty" jsonschema:"why"`
}

type writeDecisionIn struct {
	projectIn
	Asset   string   `json:"asset" jsonschema:"the asset's slug"`
	ID      string   `json:"id,omitempty" jsonschema:"the decision to update, its id as list_decisions gives it; a new decision when left out"`
	Text    string   `json:"text" jsonschema:"the decision: one short paragraph of at most 280 characters, quoting no conversation"`
	From    []string `json:"from" jsonschema:"the threads it answers, the owner's Make a decision among them: ids, or unique prefixes of 4 or more characters"`
	Refs    []string `json:"refs,omitempty" jsonschema:"the ids of the reference entries of assets.json it rests on"`
	Retire  []string `json:"retire,omitempty" jsonschema:"the ids of the asset's decisions it replaces, removed in the same write"`
	Session string   `json:"session,omitempty" jsonschema:"your session, such as your session id; 'default' when left out"`
}

type waitIn struct {
	projectIn
	Asset    string `json:"asset,omitempty" jsonschema:"only feedback on this asset (its slug); on the project's assets when left out"`
	Session  string `json:"session,omitempty" jsonschema:"your session, such as your session id; 'default' when left out"`
	TimeoutS int    `json:"timeout_s,omitempty" jsonschema:"how long to wait, in seconds: 55 when left out, at most your client's limit (3600 at most; spiffa whoami shows it); a longer wait is cut to it"`
}

type archiveIn struct {
	projectIn
	Asset   string `json:"asset" jsonschema:"the asset's slug"`
	Reason  string `json:"reason,omitempty" jsonschema:"why, for the owner when it asks: at most 1000 characters"`
	Session string `json:"session,omitempty" jsonschema:"your session, such as your session id; 'default' when left out. Its wait_for_feedback gives the owner's decision"`
}

type cleanupIn struct {
	projectIn
	Asset    string `json:"asset" jsonschema:"the asset's slug"`
	Version  int    `json:"version,omitempty" jsonschema:"the version whose files to remove"`
	RenameTo string `json:"rename_to,omitempty" jsonschema:"the asset's new slug, flat (no '/'): a rename in place of a version's files"`
	EntryOf  string `json:"entry_of,omitempty" jsonschema:"with rename_to: an asset whose assets.json entry the renamed asset takes, such as the older duplicate it replaces"`
	Reason   string `json:"reason,omitempty" jsonschema:"why, for the owner: at most 1000 characters"`
	Session  string `json:"session,omitempty" jsonschema:"your session, such as your session id; 'default' when left out. Its wait_for_feedback gives the owner's decision"`
}

type listRequestsIn struct {
	projectIn
	All bool `json:"all,omitempty" jsonschema:"every request, the decided ones after those waiting; only those waiting for the owner when left out"`
}

type getLinkIn struct {
	Project string `json:"project,omitempty" jsonschema:"any folder of your checkout: your working directory; needed with asset"`
	Asset   string `json:"asset,omitempty" jsonschema:"the asset's slug; the Assets page when left out"`
	Version int    `json:"version,omitempty" jsonschema:"the version; the thread's when a thread is given, else the asset at its newest"`
	Thread  string `json:"thread,omitempty" jsonschema:"a thread on the asset: its id, or a unique prefix of it of 4 or more characters"`
}

type getProjectIn struct {
	projectIn
}

// add adds the tools to srv.
func (t *tools) add(srv *mcp.Server) {
	add(srv, &mcp.Tool{Name: "list_assets", Description: "Lists the assets that are not archived, the one with the newest version first: slug, kind, latest version and its status, open threads and those awaiting an agent. " +
		"With pending, it lists the project's assets.json changes waiting for a branch instead; with pick, it writes them into your worktree's assets.json."},
		reads, t.listAssets)
	add(srv, &mcp.Tool{Name: "get_asset", Description: "An asset in full: its versions in brief, newest first, each with the owner's verdicts and picks and their text (a request for changes says what to change; a decline says why, and asks for no more work on that version) and a model's LOD levels, the approved version, its links, its open threads and those awaiting an agent, and its assets.json change waiting for a branch."},
		reads, t.getAsset)
	add(srv, &mcp.Tool{Name: "publish_version", Description: "Publishes the next version of an asset, made when new, from local files, or registers a text in git (git), whose commits become its versions. Publish every result the owner should review; a test build is a draft. Answers the version's number and its URL, and its remote link while remote access is up."},
		writes, t.publish)
	add(srv, &mcp.Tool{Name: "promote_version", Description: "Makes a draft the asset's newest version. Answers its number and its URL, and its remote link while remote access is up. A version that is no draft and not the newest is refused, naming the newest."},
		writes, t.promote)
	add(srv, &mcp.Tool{Name: "open_code_review", Description: "Opens Spiffa's review of local git branches, or opens it again: one branch, a stack, or a range; its versions are the heads git records, each with a note. Answers its slug and URL, and its remote link while remote access is up."},
		writes, t.openCode)
	add(srv, &mcp.Tool{Name: "list_threads", Description: "Lists threads, newest first, open ones unless told: each with its spot in words, its comments and its pictures, as get_thread gives them. Use awaiting_only with your project to find what awaits your answer. It answers at most 50 threads, and the pictures of at most 10 of them; it says what it left out."},
		reads, t.listThreads)
	add(srv, &mcp.Tool{Name: "get_thread", Description: "One thread in full: its spot in words, its comments and its pictures. A note says whether it is Current, Moved or Outdated on the latest version. A note on a spot of a picture gives Spiffa's crop around it; a note on a passage its quote in full, the passage's source, and where a moved one is now. A note on a model gives a Screenshot's marked picture and a crop around each pin, Spiffa's preview from a note's camera, and an Adjust's move, turn and size to apply in Blender."},
		reads, t.getThread)
	add(srv, &mcp.Tool{Name: "reply", Description: "Replies to a thread, with local files attached when given, which reopens it if it was resolved, or resolves it with the reply, fixed in a version. Answers the comment's id."},
		writes, t.reply)
	add(srv, &mcp.Tool{Name: "new_thread", Description: "Asks the owner a question on a spot of a version, or in general, with local files attached when given. Answers the thread's id and URL, and its remote link while remote access is up."},
		writes, t.newThread)
	add(srv, &mcp.Tool{Name: "resolve", Description: "Resolves a thread that is done, naming the version that fixed it, so the owner checks it there."},
		writes, t.resolve)
	add(srv, &mcp.Tool{Name: "reopen", Description: "Reopens a resolved thread."},
		writes, t.reopen)
	add(srv, &mcp.Tool{Name: "link_assets", Description: "Links an asset to another: made_from, implements, plans, part_of, replaces, uses, reference or related. Answers the link's id."},
		writes, t.linkAssets)
	add(srv, &mcp.Tool{Name: "list_decisions", Description: "Lists an asset's decisions in its project's assets.json, one a line: its id, its text, the threads it came from and how many reference entries it rests on."},
		reads, t.listDecisions)
	add(srv, &mcp.Tool{Name: "write_decision", Description: "Writes a decision on an asset into its project's assets.json, in answer to the owner's Make a decision on a thread (from), and answers that thread. " +
		"Read list_decisions first; when a similar decision exists, update it (id) or retire it (retire) instead of adding an overlapping one. Commit assets.json with your work."},
		writes, t.writeDecision)
	add(srv, &mcp.Tool{Name: "archive_asset", Description: "Archives an asset you made that has nothing of the owner's on it (nothing they did on it, such as a thread, comment, verdict, pick, version, resolve or Bring back; no draft of theirs; no look they chose for it). Any other asks the owner: a request they allow or deny in Spiffa; wait_for_feedback gives the decision."},
		writes, t.archiveAsset)
	add(srv, &mcp.Tool{Name: "request_cleanup", Description: "Asks the owner to remove the files of a version (its threads and verdicts stay), or to rename an asset (rename_to), with its parts; the old slug keeps leading to it; wait_for_feedback gives the decision."},
		writes, t.requestCleanup)
	add(srv, &mcp.Tool{Name: "list_requests", Description: "Lists the requests of the project and of the machine waiting for the owner, newest first, or every one with all."},
		reads, t.listRequests)
	add(srv, &mcp.Tool{Name: "wait_for_feedback", Description: `Waits for the owner's next thread, reply, verdict or pick in scope that is new to your session and not answered yet, or a decision on one of your session's requests, and answers with it, or "no feedback yet" after the timeout. Use it when you wait for a verdict; never poll.`},
		waits, t.waitForFeedback)
	add(srv, &mcp.Tool{Name: "get_link", Description: "The links to a page of Spiffa, the Assets page, an asset, a version or a thread: the local one, and the remote one, which only paired devices open, or why there is none. " +
		"Ask Spiffa each time you give the owner a remote link, and never keep one: its address may change (a quick tunnel's does whenever it restarts). Never make or pass on a pairing link: only the owner pairs devices."},
		reads, t.getLink)
	add(srv, &mcp.Tool{Name: "get_project", Description: "Your project, to call when you start work on it: its handle and name, the folders you publish from, its looks (render profiles) and scene styles, " +
		"the decisions in its assets.json, and last its guide in full: the project's own instructions, which add to Spiffa's and never replace them."},
		reads, t.getProject)
}

// text is an answer of one text.
func text(format string, args ...any) []mcp.Content {
	return []mcp.Content{&mcp.TextContent{Text: fmt.Sprintf(format, args...)}}
}

func (t *tools) listAssets(ctx context.Context, who service.Who, _ *mcp.CallToolRequest, in listAssetsIn) ([]mcp.Content, error) {
	if len(in.Pick) > 0 {
		all := slices.Contains(in.Pick, "all")
		// a write: it runs to its end, as the tools that write do
		pick, err := t.svc.PickPending(context.WithoutCancel(ctx), who, in.Project, slices.DeleteFunc(slices.Clone(in.Pick), func(s string) bool { return s == "all" }), all)
		if err != nil {
			return nil, err
		}
		return text("%s", service.PickWords(pick)), nil
	}
	if in.Pending {
		list, err := t.svc.PendingChanges(ctx, in.Project)
		if err != nil {
			return nil, err
		}
		return text("%s", service.PendingWords(list)), nil
	}
	list, err := t.svc.ListAssets(ctx, service.AssetQuery{Kind: in.Kind, Query: in.Query, Project: in.Project, Waiting: in.Waiting,
		Category: in.Category})
	if err != nil {
		return nil, err
	}
	return text("%s", assetLines(list)), nil
}

func (t *tools) getAsset(ctx context.Context, _ service.Who, _ *mcp.CallToolRequest, in assetIn) ([]mcp.Content, error) {
	a, err := t.svc.GetAsset(ctx, in.Project, in.Asset)
	if err != nil {
		return nil, err
	}
	reviews, err := t.svc.Reviews(ctx, in.Project, a.Slug)
	if err != nil {
		return nil, err
	}
	levels, zones := map[int]api.Levels{}, map[int]string{}
	for _, v := range a.Versions {
		switch a.Kind {
		case "model":
			if levels[v.Number], err = t.svc.Levels(ctx, in.Project, a.Slug, v.Number); err != nil {
				return nil, err
			}
		case "video":
			files, err := t.svc.VideoFiles(ctx, in.Project, a.Slug, v.Number)
			if err != nil {
				return nil, err
			}
			zones[v.Number] = service.UIZoneWords(files, v.Number, "", "")
		}
	}
	return text("%s", assetText(a, reviews, levels, zones)), nil
}

func (t *tools) publish(ctx context.Context, who service.Who, _ *mcp.CallToolRequest, in publishIn) ([]mcp.Content, error) {
	var levels []lod.Level
	for _, l := range in.LOD {
		levels = append(levels, lod.Level{Key: l.Key, Label: l.Label, File: l.File, Nodes: l.Nodes, From: l.From, Size: l.Size})
	}
	if in.Version != 0 {
		return t.changeLevels(ctx, who, in, levels)
	}
	if in.Category != "" && len(in.Files) == 0 && in.Git == nil {
		return t.setCategory(ctx, who, in)
	}
	// the project is the agent's working directory, the folder the
	// version comes from
	p := service.PublishInput{Kind: in.Kind, Name: in.Name, Folder: in.Project, Note: in.Note, Label: in.Label,
		Draft: in.Draft, Answers: in.Answers, Session: in.Session, LOD: levels, Category: in.Category, SceneStyle: in.SceneStyle}
	for _, f := range in.Files {
		file := service.FileInput{Path: f.Path, Role: f.Role, Name: f.Name}
		if f.Meta != nil {
			var err error
			if file.Meta, err = json.Marshal(f.Meta); err != nil {
				return nil, err
			}
		}
		p.Files = append(p.Files, file)
	}
	for _, l := range in.Links {
		p.Links = append(p.Links, service.PublishLink{To: l.To, Type: l.Type})
	}
	if in.Git != nil {
		p.Git = &service.GitTextInput{Path: in.Git.Path, Branch: in.Git.Branch}
	}
	if in.Profile != nil {
		var err error
		if p.Profile, err = json.Marshal(in.Profile); err != nil {
			return nil, err
		}
	}
	v, err := t.svc.Publish(ctx, who, in.Project, in.Asset, p)
	if err != nil {
		return nil, err
	}
	url := t.versionLinks(ctx, in.Project, in.Asset, v.Number)
	answer := fmt.Sprintf("Published %s v%d: %s", in.Asset, v.Number, url)
	if v.Draft {
		answer = fmt.Sprintf("Published %s v%d as a draft: %s", in.Asset, v.Number, url)
	}
	for _, line := range []string{v.Notice, writeMessage(v.CategoryWrite)} {
		if line != "" {
			answer += "\n" + line
		}
	}
	return text("%s", answer), nil
}

// setCategory sets the category of the asset publish_version names, which
// then gives no files, git, version or lod, and answers it with the write
// of it into the asset's entry in the agent's checkout's assets.json.
func (t *tools) setCategory(ctx context.Context, who service.Who, in publishIn) ([]mcp.Content, error) {
	if len(in.LOD) > 0 {
		return nil, refusef(categoryAlone)
	}
	set, err := t.svc.SetCategory(ctx, who, in.Project, in.Asset, in.Category, in.Project)
	if err != nil {
		return nil, err
	}
	return text("%s", service.CategoryWords(set, in.Category)), nil
}

// categoryAlone refuses a category with what publish_version does without
// files: change a version's levels.
const categoryAlone = "give category with files, or alone"

// writeMessage is the message of a write of assets.json, "" for none.
func writeMessage(w *api.AssetsWrite) string {
	if w == nil {
		return ""
	}
	return w.Message
}

// changeLevels changes the levels of the version publish_version names,
// which then gives no files, and answers them a line each.
func (t *tools) changeLevels(ctx context.Context, who service.Who, in publishIn, levels []lod.Level) ([]mcp.Content, error) {
	switch {
	case len(in.Files) > 0 || in.Git != nil:
		return nil, refusef("give files or version, not both")
	case in.Category != "":
		return nil, refusef(categoryAlone)
	case len(levels) == 0:
		return nil, refusef("give lod with version: the levels to change it to")
	}
	set, err := t.svc.SetLevels(ctx, who, in.Project, in.Asset, in.Version, service.LevelsChange{Levels: levels})
	if err != nil {
		return nil, err
	}
	return text("The levels of %s v%d:\n%s", in.Asset, in.Version, levelLines(set, "", "warning: ")), nil
}

// levelLines are a version's levels a line each (service.LevelLine), each
// after level, then its warnings, each after warning.
func levelLines(set api.Levels, level, warning string) string {
	var lines []string
	for _, l := range set.Levels {
		lines = append(lines, level+service.LevelLine(l, set.Source))
	}
	for _, w := range set.Warnings {
		lines = append(lines, warning+w)
	}
	return strings.Join(lines, "\n")
}

func (t *tools) promote(ctx context.Context, who service.Who, _ *mcp.CallToolRequest, in versionIn) ([]mcp.Content, error) {
	v, err := t.svc.Promote(ctx, who, in.Project, in.Asset, in.Version)
	if err != nil {
		return nil, err
	}
	return text("%s v%d is the newest version: %s", in.Asset, v.Number, t.versionLinks(ctx, in.Project, in.Asset, v.Number)), nil
}

func (t *tools) openCode(ctx context.Context, who service.Who, _ *mcp.CallToolRequest, in openCodeIn) ([]mcp.Content, error) {
	refs := in.Branches
	if in.Range != "" {
		if len(refs) > 0 {
			return nil, refusef("give branches or a range, not both")
		}
		refs = []string{in.Range}
	}
	project, err := t.svc.ScopeOf(ctx, in.Project)
	if err != nil {
		return nil, err
	}
	repo, err := t.svc.ScopeOf(ctx, in.Repo)
	if err != nil {
		return nil, err
	}
	if repo.ID != project.ID {
		return nil, refusef("repo %s is in another project than %s: give a folder of your checkout as both", in.Repo, project.Handle)
	}
	items, err := service.CodeItems(ctx, in.Repo, refs, in.Base)
	if err != nil {
		return nil, err
	}
	sum, err := t.svc.OpenCode(ctx, who, service.OpenCodeInput{Repo: in.Repo, Items: items, Title: in.Title, Note: in.Note})
	if err != nil {
		return nil, err
	}
	return text("Opened %s: %s · %s", sum.Slug, t.links(ctx, sum.Handle, sum.Slug, 0, ""), plural(sum.Open, "open thread")), nil
}

func (t *tools) listThreads(ctx context.Context, who service.Who, _ *mcp.CallToolRequest, in listThreadsIn) ([]mcp.Content, error) {
	q := service.ThreadQuery{Version: in.Version, AwaitingAgent: in.AwaitingOnly, Project: in.Project, On: in.On, OnLatest: true}
	switch in.Status {
	case "", "open":
		q.Status = "open"
	case "resolved":
		q.Status = "resolved"
	case "all":
	default:
		return nil, refusef("status %q: give open, resolved or all", in.Status)
	}
	var threads []api.Thread
	var total int
	var err error
	if in.SinceCursor {
		// the cut before the look, so that only the threads answered with
		// count as shown to the session
		threads, total, err = t.svc.NewThreads(ctx, who, in.Project, in.Session, in.Asset, q, maxListThreads)
	} else {
		threads, err = t.svc.Threads(ctx, in.Project, in.Asset, q)
		total = len(threads)
		threads = threads[max(0, total-maxListThreads):]
	}
	if err != nil {
		return nil, err
	}
	if len(threads) == 0 {
		return text("No threads."), nil
	}
	return t.threadList(ctx, threads, total, in.SinceCursor), nil
}

const (
	// maxListThreads is the most threads list_threads answers with.
	maxListThreads = 50
	// maxListPictureThreads is the most threads whose pictures list_threads
	// sends.
	maxListPictureThreads = 10
)

// maxListPictureBytes is the most bytes of pictures list_threads sends, as
// they are sent (before base64): clients cut an answer much larger.
var maxListPictureBytes = 8 << 20

// threadList is threads, oldest first, the newest of total (at most
// maxListThreads), as list_threads answers with them: newest first, and
// the pictures of the first maxListPictureThreads of them that have
// pictures, within maxListPictureBytes. A first text says how many threads
// were left out, which a list of the threads new to the session (since)
// gives next time, and which threads' pictures were not sent.
func (t *tools) threadList(ctx context.Context, threads []api.Thread, total int, since bool) []mcp.Content {
	threads = slices.Clone(threads)
	slices.Reverse(threads)
	var out []mcp.Content
	var unsent []string
	sent, bytes := 0, 0
	for _, th := range threads {
		if !pictured(th) {
			out = append(out, t.threadContent(ctx, th)...)
			continue
		}
		if sent < maxListPictureThreads {
			content := t.threadContent(ctx, th)
			n := 0
			for _, c := range content {
				if picture, ok := c.(*mcp.ImageContent); ok {
					n += len(picture.Data)
				}
			}
			if bytes+n <= maxListPictureBytes {
				out = append(out, content...)
				if n > 0 {
					sent, bytes = sent+1, bytes+n
				}
				continue
			}
		}
		out = append(out, t.threadWith(ctx, th, false)...)
		unsent = append(unsent, id8(th.ID)+" on "+th.Asset)
	}
	var head []string
	switch {
	case total > len(threads) && since:
		head = append(head, fmt.Sprintf("These are the newest %d of %d threads; %d more, which stay new to the session: the next list_threads with since_cursor lists them. Or narrow the list with asset or awaiting_only.",
			len(threads), total, total-len(threads)))
	case total > len(threads):
		head = append(head, fmt.Sprintf("These are the newest %d of %d threads; %d more. Narrow the list with asset or awaiting_only.",
			len(threads), total, total-len(threads)))
	}
	if len(unsent) > 0 {
		head = append(head, fmt.Sprintf("Pictures not sent here, to keep this answer small, of threads %s: list_threads with that asset sends them, as get_thread does a thread's.",
			strings.Join(unsent, ", ")))
	}
	if len(head) > 0 {
		out = append([]mcp.Content{&mcp.TextContent{Text: strings.Join(head, "\n")}}, out...)
	}
	return out
}

// id8 is the start of a thread's id that finds it.
func id8(id string) string {
	return id[:min(8, len(id))]
}

func (t *tools) getThread(ctx context.Context, _ service.Who, _ *mcp.CallToolRequest, in threadIn) ([]mcp.Content, error) {
	th, err := t.svc.ThreadOn(ctx, in.ID, in.On)
	if err != nil {
		return nil, err
	}
	return t.threadContent(ctx, th), nil
}

func (t *tools) reply(ctx context.Context, who service.Who, _ *mcp.CallToolRequest, in replyIn) ([]mcp.Content, error) {
	c, err := t.svc.Reply(ctx, who, in.Thread, service.ReplyInput{Body: in.Text, Resolve: in.Resolve, FixedIn: in.FixedIn,
		Attachments: attachments(in.Attachments)})
	if err != nil {
		return nil, err
	}
	if in.Resolve {
		return text("Comment %s added to thread %s, which is %s.", c.ID, c.Thread, resolution(in.FixedIn)), nil
	}
	return text("Comment %s added to thread %s.", c.ID, c.Thread), nil
}

func (t *tools) newThread(ctx context.Context, who service.Who, _ *mcp.CallToolRequest, in newThreadIn) ([]mcp.Content, error) {
	var anchor json.RawMessage
	if in.Anchor != nil {
		var err error
		if anchor, err = json.Marshal(in.Anchor); err != nil {
			return nil, refusef("anchor: %v", err)
		}
	}
	th, err := t.svc.NewThread(ctx, who, in.Project, in.Asset, service.NewThreadInput{Version: in.Version, FileRole: in.FileRole, Anchor: anchor, Body: in.Text,
		Attachments: attachments(in.Attachments)})
	if err != nil {
		return nil, err
	}
	return text("Thread %s started on %s v%d: %s", th.ID, th.Asset, th.Version, t.links(ctx, th.Handle, th.Asset, th.Version, th.ID)), nil
}

func (t *tools) resolve(ctx context.Context, who service.Who, _ *mcp.CallToolRequest, in resolveIn) ([]mcp.Content, error) {
	return t.setResolved(ctx, who, in.Thread, true, in.FixedIn)
}

func (t *tools) reopen(ctx context.Context, who service.Who, _ *mcp.CallToolRequest, in reopenIn) ([]mcp.Content, error) {
	return t.setResolved(ctx, who, in.Thread, false, 0)
}

func (t *tools) setResolved(ctx context.Context, who service.Who, thread string, resolved bool, fixedIn int) ([]mcp.Content, error) {
	th, err := t.svc.SetResolved(ctx, who, thread, service.ResolveInput{Resolved: &resolved, FixedIn: fixedIn})
	if err != nil {
		return nil, err
	}
	if th.Status == "resolved" {
		return text("Thread %s is %s.", th.ID, resolution(th.ResolvedIn)), nil
	}
	return text("Thread %s is open.", th.ID), nil
}

// resolution is a resolved thread's state: fixed in version fixedIn when
// that is above 0.
func resolution(fixedIn int) string {
	if fixedIn > 0 {
		return fmt.Sprintf("resolved, fixed in v%d", fixedIn)
	}
	return "resolved"
}

func (t *tools) linkAssets(ctx context.Context, who service.Who, _ *mcp.CallToolRequest, in linkAssetsIn) ([]mcp.Content, error) {
	l, err := t.svc.Link(ctx, who, in.Project, service.LinkInput{From: in.From, To: in.To, Type: in.Type, Note: in.Note})
	if err != nil {
		return nil, err
	}
	return text("Link %d: %s %s %s.", l.ID, l.From, l.Type, l.To), nil
}

func (t *tools) listDecisions(ctx context.Context, _ service.Who, _ *mcp.CallToolRequest, in assetIn) ([]mcp.Content, error) {
	log, err := t.svc.Decisions(ctx, in.Project, in.Asset)
	if err != nil {
		return nil, err
	}
	if len(log.Decisions) == 0 {
		return text("No decisions on %s yet.", in.Asset), nil
	}
	lines := make([]string, len(log.Decisions))
	for i, d := range log.Decisions {
		lines[i] = service.DecisionLine(d)
	}
	return text("%s", strings.Join(lines, "\n")), nil
}

func (t *tools) writeDecision(ctx context.Context, who service.Who, _ *mcp.CallToolRequest, in writeDecisionIn) ([]mcp.Content, error) {
	w, err := t.svc.WriteDecision(ctx, who, in.Project, service.DecisionInput{Asset: in.Asset, ID: in.ID, Text: in.Text, From: in.From, Refs: in.Refs,
		Retire: in.Retire, Session: in.Session})
	if err != nil {
		return nil, err
	}
	return text("%s", service.DecisionWritten(in.Asset, w)), nil
}

func (t *tools) archiveAsset(ctx context.Context, who service.Who, _ *mcp.CallToolRequest, in archiveIn) ([]mcp.Content, error) {
	got, err := t.svc.Archive(ctx, who, in.Project, in.Asset, service.ArchiveInput{Reason: in.Reason, Session: in.Session})
	if err != nil {
		return nil, err
	}
	if got.Request != nil {
		return text("%s", service.AskedWords(*got.Request)), nil
	}
	return text("Archived %s.", in.Asset), nil
}

func (t *tools) requestCleanup(ctx context.Context, who service.Who, _ *mcp.CallToolRequest, in cleanupIn) ([]mcp.Content, error) {
	if (in.Version == 0) == (in.RenameTo == "") {
		return nil, refusef("give version or rename_to")
	}
	ask := service.RequestInput{Kind: "purge", Asset: in.Asset, Version: in.Version, Reason: in.Reason, Session: in.Session}
	if in.RenameTo != "" {
		ask.Kind, ask.To, ask.EntryOf = "rename", in.RenameTo, in.EntryOf
	}
	r, err := t.svc.Ask(ctx, who, in.Project, ask)
	if err != nil {
		return nil, err
	}
	return text("%s", service.AskedWords(r)), nil
}

func (t *tools) listRequests(ctx context.Context, _ service.Who, _ *mcp.CallToolRequest, in listRequestsIn) ([]mcp.Content, error) {
	status := "pending"
	if in.All {
		status = "all"
	}
	sc, err := t.svc.ScopeOf(ctx, in.Project)
	if err != nil {
		return nil, err
	}
	list, err := t.svc.Requests(ctx, status)
	if err != nil {
		return nil, err
	}
	// the project's requests, and the machine's, which are in none
	list = slices.DeleteFunc(list, func(r api.Request) bool { return r.Project != "" && r.Project != sc.Handle })
	return text("%s", service.RequestsText(list, in.All)), nil
}

func (t *tools) waitForFeedback(ctx context.Context, who service.Who, req *mcp.CallToolRequest, in waitIn) ([]mcp.Content, error) {
	timeout, err := waitTimeout(who.Principal.ID, in.TimeoutS)
	if err != nil {
		return nil, err
	}
	defer t.notifyProgress(ctx, req)()
	f, found, err := t.svc.WaitForFeedback(ctx, who, service.WaitInput{Asset: in.Asset, Project: in.Project, Session: in.Session, Timeout: timeout})
	if err != nil {
		return nil, err
	}
	if !found {
		return text("no feedback yet"), nil
	}
	out := text("%s", service.FeedbackWords(t.base, f))
	if f.Thread != nil {
		out = append(out, t.threadContent(ctx, *f.Thread)...)
	}
	return out, nil
}

// waitTimeout is how long wait_for_feedback waits for the agent agentID
// that asks for seconds: 0 is the default wait, and a longer wait than the
// agent's longest (service.MaxWaitOf, its client's limit) is cut to it, so
// the client is answered before it gives up on the call.
func waitTimeout(agentID string, seconds int) (time.Duration, error) {
	longest := int(service.MaxWaitOf(agentID).Seconds())
	if seconds < 0 {
		return 0, refusef("timeout_s: give the seconds to wait, at most %d", longest)
	}
	// cut before it could overflow
	return time.Duration(min(seconds, longest)) * time.Second, nil
}

// notifyProgress tells a client that asked for progress (a progress token)
// that the wait goes on, every t.progressEvery, until the returned stop is
// called.
func (t *tools) notifyProgress(ctx context.Context, req *mcp.CallToolRequest) (stop func()) {
	token := req.Params.GetProgressToken()
	if token == nil {
		return func() {}
	}
	done := make(chan struct{})
	var wg sync.WaitGroup
	wg.Go(func() {
		ticker := time.NewTicker(t.progressEvery)
		defer ticker.Stop()
		for n := 1; ; n++ {
			select {
			case <-done:
				return
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
			// a client that no longer listens ends the wait itself
			_ = req.Session.NotifyProgress(ctx, &mcp.ProgressNotificationParams{ProgressToken: token, Progress: float64(n),
				Message: "waiting for the owner's feedback"})
		}
	})
	return func() {
		close(done)
		wg.Wait()
	}
}

func (t *tools) getLink(ctx context.Context, _ service.Who, _ *mcp.CallToolRequest, in getLinkIn) ([]mcp.Content, error) {
	if in.Asset != "" && strings.TrimSpace(in.Project) == "" {
		return nil, errNoProject
	}
	l, err := t.svc.Links(ctx, in.Project, service.PageInput{Asset: in.Asset, Version: in.Version, Thread: in.Thread}, t.remoteHost)
	if err != nil {
		return nil, err
	}
	return text("%s", service.LinkLines(l)), nil
}

func (t *tools) getProject(ctx context.Context, who service.Who, _ *mcp.CallToolRequest, in getProjectIn) ([]mcp.Content, error) {
	v, err := t.svc.ProjectView(ctx, who, in.Project)
	if err != nil {
		return nil, err
	}
	return text("%s", service.ProjectWords(v)), nil
}

// links is a page's local link, and its remote link while remote access is up
// (service.WithRemote), as the answers that carry a link give it: of the
// asset slug in the project with that handle ("" for none).
func (t *tools) links(ctx context.Context, handle, slug string, n int, threadID string) string {
	host, _ := t.remoteHost(ctx) // "" while there is none
	return service.WithRemote(api.LinksFor(t.base, host, handle, slug, n, threadID))
}

// versionLinks are the links of version n of the asset slug in the
// project ref names (service.Links), as a publish or a promote that named
// it so found it. Should they fail, it is the old address, /a/<slug>,
// which leads to the asset: the action the link follows is done.
func (t *tools) versionLinks(ctx context.Context, ref, slug string, n int) string {
	l, err := t.svc.Links(ctx, ref, service.PageInput{Asset: slug, Version: n}, t.remoteHost)
	if err != nil {
		return api.OldAssetURL(t.base, slug, n)
	}
	return service.WithRemote(l.Links)
}
