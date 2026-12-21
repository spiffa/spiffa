package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/spiffa/spiffa/internal/api"
	"github.com/spiffa/spiffa/internal/files"
	"github.com/spiffa/spiffa/internal/mcp"
	"github.com/spiffa/spiffa/internal/proc"
	"github.com/spiffa/spiffa/internal/service"
	"github.com/spiffa/spiffa/internal/store"
)

// localRoutes are the local listener's: MCP for agents at /mcp and the
// wait for feedback, on this listener only, and behind door the API and the
// page (routes). A wait may last an hour, so like MCP it is not under
// door's bound on a request: it bounds itself.
func (s *Server) localRoutes() http.Handler {
	mux := http.NewServeMux()
	mux.Handle("/mcp", guard(s.admitLocal, agentDoor(mcp.Handler(s.svc, s.cfg, s.remoteHost))))
	mux.Handle("GET /api/wait", guard(s.admitLocal, s.identify(handle(s.wait))))
	mux.Handle("/", door(s.admitLocal, s.routes()))
	return mux
}

// routes are the local listener's API and page; docs/http-api.md lists
// every route. Health and shutdown answer without asking who calls,
// which may read the database, so that a server whose database fails can
// still be found and stopped; every other route knows its caller
// (identify). The owner's routes for remote access, pairing links, devices, tokens,
// recording profile builds and collecting garbage, agents' requests, and the
// changes of projects, are on this listener only.
func (s *Server) routes() http.Handler {
	open := http.NewServeMux()
	open.Handle("GET /api/health", handle(s.health))
	open.Handle("POST /api/shutdown", handle(s.shutdown))

	routes := s.callerRoutes()
	routes.Handle("GET /api/remote", handle(s.getRemote))
	routes.Handle("POST /api/remote", handle(s.setRemote))
	routes.Handle("POST /api/pairing", handle(s.newPairing))
	routes.Handle("GET /api/devices", handle(s.listDevices))
	routes.Handle("DELETE /api/devices/{id}", handle(s.revokeDevice))
	routes.Handle("GET /api/tokens", handle(s.listTokens))
	routes.Handle("POST /api/tokens", handle(s.newToken))
	routes.Handle("DELETE /api/tokens/{id}", handle(s.revokeToken))
	routes.Handle("POST /api/profiles/{id}/builds/record", handle(s.recordBuild))
	routes.Handle("POST /api/profiles/{id}/retire", handle(s.retireProfile))
	routes.Handle("POST /api/gc", handle(s.gc))
	routes.Handle("POST /api/requests", handle(s.ask))
	routes.Handle("GET /devices", handle(s.index))
	routes.Handle("GET /api/derivatives", handle(s.making))
	routes.Handle("GET /docs/remote-access", handle(s.index))
	routes.Handle("POST /api/projects", handle(s.addProject))
	routes.Handle("POST /api/projects/check", handle(s.checkProject))
	routes.Handle("POST /api/projects/assets-init", handle(s.initAssets))
	routes.Handle("GET /api/projects/pending", handle(s.pendingAssets))
	routes.Handle("POST /api/projects/pending/pick", handle(s.pickPending))
	routes.Handle("POST /api/projects/assets-adopt", handle(s.adoptAssets))

	mux := http.NewServeMux()
	// whole paths of their own, so another method is a 405
	mux.Handle("/api/health", open)
	mux.Handle("/api/shutdown", open)
	mux.Handle("/", s.identify(routes))
	return mux
}

// callerRoutes are the routes that act for a caller (whoOf), on both
// listeners.
func (s *Server) callerRoutes() *http.ServeMux {
	mux := http.NewServeMux()
	mux.Handle("GET /api/assets", handle(s.listAssets))
	mux.Handle("POST /api/assets", handle(s.ensureAsset))
	// a slug has slashes: what follows /-/ is a route of the asset
	mux.Handle("/api/assets/{rest...}", handle(s.assetRoute(s.assetRoutes())))
	mux.Handle("POST /api/code", handle(s.openCode))
	mux.Handle("POST /api/threads/{id}/comments", handle(s.reply))
	mux.Handle("PATCH /api/threads/{id}", handle(s.setResolved))
	mux.Handle("DELETE /api/threads/{id}", handle(s.deleteThread))
	mux.Handle("GET /api/threads/{id}/preview", handle(s.preview))
	mux.Handle("POST /api/threads/{id}/references", handle(s.markReference))
	mux.Handle("DELETE /api/threads/{id}/references/{hash}", handle(s.unmarkReference))
	mux.Handle("POST /api/threads/{id}/decide", handle(s.askDecision))
	mux.Handle("PATCH /api/comments/{id}", handle(s.editComment))
	mux.Handle("DELETE /api/comments/{id}", handle(s.deleteComment))
	mux.Handle("POST /api/links", handle(s.link))
	mux.Handle("DELETE /api/links/{id}", handle(s.unlink))
	mux.Handle("GET /api/drafts", handle(s.drafts))
	mux.Handle("PUT /api/drafts/{key...}", handle(s.putDraft))
	mux.Handle("DELETE /api/drafts/{key...}", handle(s.deleteDraft))
	mux.Handle("GET /api/blobs/{hash}", handle(s.blob))
	mux.Handle("POST /api/blobs", handle(s.upload))
	mux.Handle("GET /api/events", handle(s.events))
	mux.Handle("GET /api/ws", handle(s.ws))
	mux.Handle("GET /api/inbox", handle(s.inbox))
	mux.Handle("GET /api/link", handle(s.pageLinks))
	mux.Handle("GET /api/derivatives/{recipe}/{hash}", handle(s.derivatives))
	mux.Handle("POST /api/derivatives/{recipe}/{hash}/retry", handle(s.retryDerivatives))
	mux.Handle("GET /api/profiles", handle(s.listProfiles))
	mux.Handle("GET /api/scene-style", handle(s.sceneStyle))
	mux.Handle("GET /api/profiles/{id}/builds", handle(s.profileBuilds))
	mux.Handle("POST /api/profiles/{id}/builds", handle(s.buildProfile))
	mux.Handle("GET /api/profiles/{id}/builds/{build}", handle(s.profileBuild))
	mux.Handle("GET /api/profiles/{id}/builds/{build}/files/{path...}", handle(s.buildFile))
	mux.Handle("POST /api/profiles/{id}/builds/{build}/source", handle(s.reportBuildSource))
	mux.Handle("GET /api/requests", handle(s.listRequests))
	mux.Handle("GET /api/projects", handle(s.listProjects))
	mux.Handle("GET /api/projects/view", handle(s.projectView))
	mux.Handle("POST /api/requests/{id}/allow", handle(decide(s.svc.Allow)))
	mux.Handle("POST /api/requests/{id}/deny", handle(decide(s.svc.Deny)))
	mux.Handle("POST /api/requests/allow", handle(decideAll(s.svc.AllowAll)))
	mux.Handle("POST /api/requests/deny", handle(decideAll(s.svc.DenyAll)))
	mux.Handle("GET /three/examples/jsm/libs/basis/{file}", handle(s.legacyTranscoder))
	s.imageCallerRoutes(mux)
	s.mediaCallerRoutes(mux)
	s.uploadRoutes(mux)

	for _, page := range []string{"GET /{$}", "GET /projects", "GET /assets", "GET /pair", "GET /requests"} {
		mux.Handle(page, handle(s.index))
	}
	mux.Handle("GET /p/{handle}/{rest...}", handle(s.projectPage))
	mux.Handle("GET /a/{slug...}", handle(s.oldAssetPage))
	mux.Handle("/", handle(s.pageFile))
	return mux
}

// assetRoutes are the routes under /api/assets/<slug>/-/; assetRoute
// passes them the slug as the path value "slug".
func (s *Server) assetRoutes() *http.ServeMux {
	mux := http.NewServeMux()
	mux.Handle("GET /versions/{n}", handle(s.getVersion))
	mux.Handle("POST /versions", handle(s.publish))
	mux.Handle("POST /versions/{n}/promote", handle(s.promote))
	mux.Handle("POST /versions/{n}/purge", handle(s.purge))
	mux.Handle("GET /versions/{n}/diff", handle(s.diff))
	mux.Handle("GET /commits", handle(s.commits))
	mux.Handle("POST /versions/{n}/verdict", handle(s.verdict))
	mux.Handle("POST /versions/{n}/pick", handle(s.pick))
	mux.Handle("GET /threads", handle(s.threads))
	mux.Handle("POST /threads", handle(s.newThread))
	mux.Handle("POST /archive", handle(s.archive))
	mux.Handle("POST /unarchive", handle(s.unarchive))
	mux.Handle("POST /rename", handle(s.rename))
	mux.Handle("PUT /profile", handle(s.setAssetProfile))
	mux.Handle("PUT /views/{key}", handle(s.saveView))
	mux.Handle("DELETE /views/{key}", handle(s.deleteView))
	mux.Handle("PUT /entry", handle(s.setEntry))
	mux.Handle("PUT /category", handle(s.setCategory))
	mux.Handle("GET /decisions", handle(s.decisions))
	mux.Handle("POST /decisions", handle(s.writeDecision))
	mux.Handle("DELETE /decisions/{id}", handle(s.deleteDecision))
	mux.Handle("GET /versions/{n}/stats", handle(s.versionStats))
	mux.Handle("PUT /versions/{n}/lod", handle(s.setLevels))
	s.imageAssetRoutes(mux)
	s.textAssetRoutes(mux)
	s.mediaAssetRoutes(mux)
	mux.Handle("/", handle(func(http.ResponseWriter, *http.Request) error { return notFound("not found") }))
	return mux
}

// projectOf is the project a request names in its query project: a
// project's handle or a folder of a checkout of it, "" for none
// (service.ScopeOf).
func projectOf(r *http.Request) string {
	return r.URL.Query().Get("project")
}

// assetRoute splits /api/assets/<slug>[/-/<route>]: the asset itself, or
// one of the routes of sub for it.
func (s *Server) assetRoute(sub http.Handler) func(w http.ResponseWriter, r *http.Request) error {
	return func(w http.ResponseWriter, r *http.Request) error {
		slug, route, isRoute := strings.Cut(r.PathValue("rest"), "/-/")
		switch {
		case slug == "":
			return notFound("not found")
		case !isRoute && r.Method != http.MethodGet && r.Method != http.MethodHead:
			return notFound("not found")
		case !isRoute:
			return s.getAsset(w, r, slug)
		}
		inner := r.Clone(r.Context())
		inner.URL.Path, inner.URL.RawPath = "/"+route, ""
		inner.SetPathValue("slug", slug)
		sub.ServeHTTP(w, inner)
		return nil
	}
}

// health tells which server answers, and how remote access is
// (remoteStatus), its address as the last read found it: it reads none, so
// it never waits on cloudflared (the SessionStart hook gives it 2 seconds).
// spiffa status asks GET /api/link.
func (s *Server) health(w http.ResponseWriter, _ *http.Request) error {
	git, _ := proc.LookPathIn("git", os.Getenv("PATH"))
	sendJSON(w, http.StatusOK, api.Health{OK: true, Version: s.cfg.Version, PID: os.Getpid(), Home: s.cfg.Home,
		Remote: s.remoteStatus(), Log: service.LogPlace(), Local: true,
		UploadMax: s.cfg.UploadMax,
		Programs: &api.ServerPrograms{Git: git, Node: s.cfg.Node, FFmpeg: s.cfg.FFmpeg, FFprobe: s.cfg.FFprobe, Chromium: s.cfg.Chromium,
			DeriveDir: s.cfg.DeriveDir, BuildPath: s.cfg.BuildPath}})
	return nil
}

// pageLinks answers a page's links (api.LinkAnswer): the local one, and the
// remote one while remote access is up, whose address is read again first
// where it can move, at most once in 5 seconds, else why there is none
// (remoteHost).
func (s *Server) pageLinks(w http.ResponseWriter, r *http.Request) error {
	version, err := queryNumber(r, "version", 1)
	if err != nil {
		return err
	}
	q := r.URL.Query()
	l, err := s.svc.Links(r.Context(), projectOf(r), service.PageInput{Asset: q.Get("asset"), Version: int(version), Thread: q.Get("thread")}, s.remoteHost)
	if err != nil {
		return err
	}
	sendJSON(w, http.StatusOK, l)
	return nil
}

func (s *Server) listAssets(w http.ResponseWriter, r *http.Request) error {
	q := r.URL.Query()
	sort := q.Get("sort")
	if sort != "" && sort != "active" {
		return badRequest("sort: give active, or leave it out")
	}
	list, err := s.svc.ListAssets(r.Context(), service.AssetQuery{Kind: q.Get("kind"), Query: q.Get("q"), Project: q.Get("project"),
		NoProject: q.Get("noProject") == "1", Repo: q.Get("repo"), Waiting: q.Get("waiting") == "1", ByActivity: sort == "active",
		Archived: q.Get("archived") == "1", Category: q.Get("category")})
	if err != nil {
		return err
	}
	sendJSON(w, http.StatusOK, list)
	return nil
}

func (s *Server) ensureAsset(w http.ResponseWriter, r *http.Request) error {
	var in service.AssetInput
	if err := decode(w, r, &in); err != nil {
		return err
	}
	sum, err := s.svc.EnsureAsset(r.Context(), whoOf(r), in)
	if err != nil {
		return err
	}
	sendJSON(w, http.StatusOK, sum)
	return nil
}

func (s *Server) getAsset(w http.ResponseWriter, r *http.Request, slug string) error {
	a, err := s.svc.GetAsset(r.Context(), projectOf(r), slug)
	if err != nil {
		return err
	}
	sendJSON(w, http.StatusOK, a)
	return nil
}

// versionOf is the version number in the path value n.
func versionOf(r *http.Request) (int, error) {
	n, err := number("version", r.PathValue("n"), 1)
	return int(n), err
}

func (s *Server) getVersion(w http.ResponseWriter, r *http.Request) error {
	n, err := versionOf(r)
	if err != nil {
		return err
	}
	v, err := s.svc.GetVersion(r.Context(), projectOf(r), r.PathValue("slug"), n)
	if err != nil {
		return err
	}
	sendJSON(w, http.StatusOK, v)
	return nil
}

func (s *Server) publish(w http.ResponseWriter, r *http.Request) error {
	var in service.PublishInput
	if err := decode(w, r, &in); err != nil {
		return err
	}
	v, err := s.svc.Publish(r.Context(), whoOf(r), projectOf(r), r.PathValue("slug"), in)
	if err != nil {
		return err
	}
	sendJSON(w, http.StatusCreated, v)
	return nil
}

func (s *Server) promote(w http.ResponseWriter, r *http.Request) error {
	n, err := versionOf(r)
	if err != nil {
		return err
	}
	v, err := s.svc.Promote(r.Context(), whoOf(r), projectOf(r), r.PathValue("slug"), n)
	if err != nil {
		return err
	}
	sendJSON(w, http.StatusOK, v)
	return nil
}

func (s *Server) purge(w http.ResponseWriter, r *http.Request) error {
	n, err := versionOf(r)
	if err != nil {
		return err
	}
	if err := s.svc.Purge(r.Context(), whoOf(r), projectOf(r), r.PathValue("slug"), n); err != nil {
		return err
	}
	return done(w)
}

// gc collects garbage now, or with a dry run says what it would remove.
func (s *Server) gc(w http.ResponseWriter, r *http.Request) error {
	var in service.GCInput
	if err := decode(w, r, &in); err != nil {
		return err
	}
	report, err := s.svc.GC(r.Context(), whoOf(r), in.DryRun)
	if err != nil {
		return err
	}
	sendJSON(w, http.StatusOK, report)
	return nil
}

// archive archives the asset, or files a request for the owner to allow,
// with an optional {reason, session} (api.Archived).
func (s *Server) archive(w http.ResponseWriter, r *http.Request) error {
	var in service.ArchiveInput
	if err := decode(w, r, &in); err != nil {
		return err
	}
	archived, err := s.svc.Archive(r.Context(), whoOf(r), projectOf(r), r.PathValue("slug"), in)
	if err != nil {
		return err
	}
	sendJSON(w, http.StatusOK, archived)
	return nil
}

// rename renames the asset, as the owner, to {to}, with {entryOf}
// (api.Renamed); an agent files a rename request instead.
func (s *Server) rename(w http.ResponseWriter, r *http.Request) error {
	var in service.RenameInput
	if err := decode(w, r, &in); err != nil {
		return err
	}
	in.Asset = r.PathValue("slug")
	renamed, err := s.svc.Rename(r.Context(), whoOf(r), projectOf(r), in)
	if err != nil {
		return err
	}
	sendJSON(w, http.StatusOK, renamed)
	return nil
}

// unarchive brings the archived asset back to the asset list.
func (s *Server) unarchive(w http.ResponseWriter, r *http.Request) error {
	if err := s.svc.Unarchive(r.Context(), whoOf(r), projectOf(r), r.PathValue("slug")); err != nil {
		return err
	}
	return done(w)
}

// ask files an agent's request for the owner to allow (api.Request).
func (s *Server) ask(w http.ResponseWriter, r *http.Request) error {
	var in service.RequestInput
	if err := decode(w, r, &in); err != nil {
		return err
	}
	req, err := s.svc.Ask(r.Context(), whoOf(r), projectOf(r), in)
	if err != nil {
		return err
	}
	sendJSON(w, http.StatusCreated, req)
	return nil
}

// listRequests answers the requests of ?status=: pending (when left out),
// decided or all.
func (s *Server) listRequests(w http.ResponseWriter, r *http.Request) error {
	list, err := s.svc.Requests(r.Context(), r.URL.Query().Get("status"))
	if err != nil {
		return err
	}
	sendJSON(w, http.StatusOK, list)
	return nil
}

// decide answers a decision on the request {id} (api.Request).
func decide(decision func(context.Context, service.Who, string) (api.Request, error)) func(http.ResponseWriter, *http.Request) error {
	return func(w http.ResponseWriter, r *http.Request) error {
		req, err := decision(r.Context(), whoOf(r), r.PathValue("id"))
		if err != nil {
			return err
		}
		sendJSON(w, http.StatusOK, req)
		return nil
	}
}

// decideAll answers decisions on the requests {ids}, the ones the page
// shows (api.Decisions).
func decideAll(decisions func(context.Context, service.Who, []string) (api.Decisions, error)) func(http.ResponseWriter, *http.Request) error {
	return func(w http.ResponseWriter, r *http.Request) error {
		var in struct {
			IDs []string `json:"ids"`
		}
		if err := decode(w, r, &in); err != nil {
			return err
		}
		d, err := decisions(r.Context(), whoOf(r), in.IDs)
		if err != nil {
			return err
		}
		sendJSON(w, http.StatusOK, d)
		return nil
	}
}

// setAssetProfile sets the look the page draws the asset in when its
// address names none: {profile: "<id>" | "three" | null}.
func (s *Server) setAssetProfile(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Profile *string `json:"profile"`
	}
	if err := decode(w, r, &in); err != nil {
		return err
	}
	if err := s.svc.SetAssetProfile(r.Context(), whoOf(r), projectOf(r), r.PathValue("slug"), in.Profile); err != nil {
		return err
	}
	return done(w)
}

// saveView keeps the body, an api.SavedView, as the asset's saved view
// <key>, 1 to 9, in its meta's views.
func (s *Server) saveView(w http.ResponseWriter, r *http.Request) error {
	var in api.SavedView
	if err := decode(w, r, &in); err != nil {
		return err
	}
	if err := s.svc.SaveView(r.Context(), whoOf(r), projectOf(r), r.PathValue("slug"), r.PathValue("key"), in); err != nil {
		return err
	}
	return done(w)
}

// deleteView takes the asset's saved view <key> away.
func (s *Server) deleteView(w http.ResponseWriter, r *http.Request) error {
	if err := s.svc.DeleteView(r.Context(), whoOf(r), projectOf(r), r.PathValue("slug"), r.PathValue("key")); err != nil {
		return err
	}
	return done(w)
}

func (s *Server) openCode(w http.ResponseWriter, r *http.Request) error {
	var in service.OpenCodeInput
	if err := decode(w, r, &in); err != nil {
		return err
	}
	sum, err := s.svc.OpenCode(r.Context(), whoOf(r), in)
	if err != nil {
		return err
	}
	sendJSON(w, http.StatusOK, sum)
	return nil
}

// diff answers Spiffa's diff of an item of a code version (api.Diff), or,
// with from, a comparison (api.Comparison).
func (s *Server) diff(w http.ResponseWriter, r *http.Request) error {
	n, err := versionOf(r)
	if err != nil {
		return err
	}
	item, err := queryNumber(r, "item", 0)
	if err != nil {
		return err
	}
	q := r.URL.Query()
	c, err := s.svc.CodeDiff(r.Context(), projectOf(r), r.PathValue("slug"), n, int(item), q.Get("from"), q.Get("to"))
	if err != nil {
		return err
	}
	if q.Get("from") == "" {
		sendJSON(w, http.StatusOK, api.Diff{SHA: c.SHA, Diff: c.Diff, Commits: c.Commits, TooBig: c.TooBig})
		return nil
	}
	sendJSON(w, http.StatusOK, c)
	return nil
}

// commits answers every version of a code review with what it saw of each
// item, newest first.
func (s *Server) commits(w http.ResponseWriter, r *http.Request) error {
	versions, err := s.svc.CodeVersions(r.Context(), projectOf(r), r.PathValue("slug"))
	if err != nil {
		return err
	}
	sendJSON(w, http.StatusOK, versions)
	return nil
}

func (s *Server) threads(w http.ResponseWriter, r *http.Request) error {
	version, err := queryNumber(r, "version", 1)
	if err != nil {
		return err
	}
	since, err := queryNumber(r, "since", 0)
	if err != nil {
		return err
	}
	on, err := queryNumber(r, "on", 1)
	if err != nil {
		return err
	}
	q := r.URL.Query()
	threads, err := s.svc.Threads(r.Context(), projectOf(r), r.PathValue("slug"), service.ThreadQuery{Version: int(version), Status: q.Get("status"), Since: since,
		AwaitingAgent: q.Get("awaiting") == "1", On: int(on)})
	if err != nil {
		return err
	}
	sendJSON(w, http.StatusOK, threads)
	return nil
}

func (s *Server) newThread(w http.ResponseWriter, r *http.Request) error {
	var in service.NewThreadInput
	if err := decode(w, r, &in); err != nil {
		return err
	}
	th, err := s.svc.NewThread(r.Context(), whoOf(r), projectOf(r), r.PathValue("slug"), in)
	if err != nil {
		return err
	}
	sendJSON(w, http.StatusCreated, th)
	return nil
}

func (s *Server) reply(w http.ResponseWriter, r *http.Request) error {
	var in service.ReplyInput
	if err := decode(w, r, &in); err != nil {
		return err
	}
	c, err := s.svc.Reply(r.Context(), whoOf(r), r.PathValue("id"), in)
	if err != nil {
		return err
	}
	sendJSON(w, http.StatusCreated, c)
	return nil
}

func (s *Server) setResolved(w http.ResponseWriter, r *http.Request) error {
	var in service.ResolveInput
	if err := decode(w, r, &in); err != nil {
		return err
	}
	th, err := s.svc.SetResolved(r.Context(), whoOf(r), r.PathValue("id"), in)
	if err != nil {
		return err
	}
	sendJSON(w, http.StatusOK, th)
	return nil
}

func (s *Server) deleteThread(w http.ResponseWriter, r *http.Request) error {
	if err := s.svc.DeleteThread(r.Context(), whoOf(r), r.PathValue("id")); err != nil {
		return err
	}
	return done(w)
}

// preview answers the picture of a thread's note (api.Preview), which may
// ask Spiffa to draw one.
func (s *Server) preview(w http.ResponseWriter, r *http.Request) error {
	p, err := s.svc.Preview(r.Context(), r.PathValue("id"))
	if err != nil {
		return err
	}
	sendJSON(w, http.StatusOK, p)
	return nil
}

func (s *Server) editComment(w http.ResponseWriter, r *http.Request) error {
	var in service.EditCommentInput
	if err := decode(w, r, &in); err != nil {
		return err
	}
	c, err := s.svc.EditComment(r.Context(), whoOf(r), r.PathValue("id"), in)
	if err != nil {
		return err
	}
	sendJSON(w, http.StatusOK, c)
	return nil
}

func (s *Server) deleteComment(w http.ResponseWriter, r *http.Request) error {
	if err := s.svc.DeleteComment(r.Context(), whoOf(r), r.PathValue("id")); err != nil {
		return err
	}
	return done(w)
}

func (s *Server) verdict(w http.ResponseWriter, r *http.Request) error {
	n, err := versionOf(r)
	if err != nil {
		return err
	}
	var in service.VerdictInput
	if err := decode(w, r, &in); err != nil {
		return err
	}
	v, err := s.svc.AddVerdict(r.Context(), whoOf(r), projectOf(r), r.PathValue("slug"), n, in)
	if err != nil {
		return err
	}
	sendJSON(w, http.StatusCreated, v)
	return nil
}

// setEntry changes the asset's entry in assets.json: its use
// (api.AssetsWrite).
func (s *Server) setEntry(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Use string `json:"use"`
	}
	if err := decode(w, r, &in); err != nil {
		return err
	}
	written, err := s.svc.SetEntryUse(r.Context(), whoOf(r), projectOf(r), r.PathValue("slug"), in.Use)
	if err != nil {
		return err
	}
	sendJSON(w, http.StatusOK, written)
	return nil
}

// setCategory sets the asset's category, and writes it into the asset's
// entry in the assets.json of folder's checkout, the caller's
// (api.CategorySet).
func (s *Server) setCategory(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Category string `json:"category"`
		Folder   string `json:"folder"`
	}
	if err := decode(w, r, &in); err != nil {
		return err
	}
	set, err := s.svc.SetCategory(r.Context(), whoOf(r), projectOf(r), r.PathValue("slug"), in.Category, in.Folder)
	if err != nil {
		return err
	}
	sendJSON(w, http.StatusOK, set)
	return nil
}

// markReference saves a picture of a thread as a reference asset
// (api.ReferenceMark).
func (s *Server) markReference(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Hash string `json:"hash"`
	}
	if err := decode(w, r, &in); err != nil {
		return err
	}
	m, err := s.svc.MarkReference(r.Context(), whoOf(r), r.PathValue("id"), in.Hash)
	if err != nil {
		return err
	}
	sendJSON(w, http.StatusCreated, m)
	return nil
}

// unmarkReference undoes a reference mark (api.AssetsWrite).
func (s *Server) unmarkReference(w http.ResponseWriter, r *http.Request) error {
	written, err := s.svc.UnmarkReference(r.Context(), whoOf(r), r.PathValue("id"), r.PathValue("hash"))
	if err != nil {
		return err
	}
	sendJSON(w, http.StatusOK, written)
	return nil
}

// askDecision is the owner's Make a decision on a thread (api.Comment).
func (s *Server) askDecision(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Body     string            `json:"body"`
		ClientID string            `json:"clientId"`
		Draft    service.SentDraft `json:"draft"`
	}
	if err := decode(w, r, &in); err != nil {
		return err
	}
	c, err := s.svc.AskDecision(r.Context(), whoOf(r), r.PathValue("id"), in.Body, in.ClientID, in.Draft)
	if err != nil {
		return err
	}
	sendJSON(w, http.StatusCreated, c)
	return nil
}

// decisions answers the asset's decision log (api.DecisionLog).
func (s *Server) decisions(w http.ResponseWriter, r *http.Request) error {
	log, err := s.svc.Decisions(r.Context(), projectOf(r), r.PathValue("slug"))
	if err != nil {
		return err
	}
	sendJSON(w, http.StatusOK, log)
	return nil
}

// writeDecision writes an agent's decision on the asset
// (api.DecisionWrite).
func (s *Server) writeDecision(w http.ResponseWriter, r *http.Request) error {
	var in service.DecisionInput
	if err := decode(w, r, &in); err != nil {
		return err
	}
	in.Asset = r.PathValue("slug")
	written, err := s.svc.WriteDecision(r.Context(), whoOf(r), projectOf(r), in)
	if err != nil {
		return err
	}
	sendJSON(w, http.StatusCreated, written)
	return nil
}

// deleteDecision deletes a decision of the asset (api.AssetsWrite).
func (s *Server) deleteDecision(w http.ResponseWriter, r *http.Request) error {
	written, err := s.svc.DeleteDecision(r.Context(), whoOf(r), projectOf(r), r.PathValue("slug"), r.PathValue("id"), r.URL.Query().Get("for"))
	if err != nil {
		return err
	}
	sendJSON(w, http.StatusOK, written)
	return nil
}

func (s *Server) pick(w http.ResponseWriter, r *http.Request) error {
	n, err := versionOf(r)
	if err != nil {
		return err
	}
	var in service.PickInput
	if err := decode(w, r, &in); err != nil {
		return err
	}
	p, err := s.svc.AddPick(r.Context(), whoOf(r), projectOf(r), r.PathValue("slug"), n, in)
	if err != nil {
		return err
	}
	sendJSON(w, http.StatusCreated, p)
	return nil
}

func (s *Server) link(w http.ResponseWriter, r *http.Request) error {
	var in service.LinkInput
	if err := decode(w, r, &in); err != nil {
		return err
	}
	l, err := s.svc.Link(r.Context(), whoOf(r), projectOf(r), in)
	if err != nil {
		return err
	}
	sendJSON(w, http.StatusCreated, l)
	return nil
}

func (s *Server) unlink(w http.ResponseWriter, r *http.Request) error {
	id, err := number("link id", r.PathValue("id"), 1)
	if err != nil {
		return err
	}
	if err := s.svc.Unlink(r.Context(), id); err != nil {
		return err
	}
	return done(w)
}

func (s *Server) drafts(w http.ResponseWriter, r *http.Request) error {
	drafts, err := s.svc.Drafts(r.Context(), whoOf(r), projectOf(r), r.URL.Query().Get("asset"))
	if err != nil {
		return err
	}
	sendJSON(w, http.StatusOK, drafts)
	return nil
}

func (s *Server) putDraft(w http.ResponseWriter, r *http.Request) error {
	var in service.DraftInput
	if err := decode(w, r, &in); err != nil {
		return err
	}
	updated, err := s.svc.PutDraft(r.Context(), whoOf(r), projectOf(r), r.PathValue("key"), in)
	if err != nil {
		return err
	}
	sendJSON(w, http.StatusOK, map[string]any{"ok": true, "updated": updated})
	return nil
}

func (s *Server) deleteDraft(w http.ResponseWriter, r *http.Request) error {
	if err := s.svc.DeleteDraft(r.Context(), whoOf(r), r.PathValue("key"), r.URL.Query().Get("updated")); err != nil {
		return err
	}
	return done(w)
}

// blob answers a stored file, named by ?name= for its type and download
// name. Unlike the API's JSON it may be cached: a blob never changes.
func (s *Server) blob(w http.ResponseWriter, r *http.Request) error {
	return s.svc.ServeBlob(w, r, r.PathValue("hash"), r.URL.Query().Get("name"))
}

// upload stores the body as a file named by ?name=, whose extension gives
// its type, and answers its hash, size and type.
func (s *Server) upload(w http.ResponseWriter, r *http.Request) error {
	b, err := s.svc.Upload(r.Context(), whoOf(r), r.Body, r.URL.Query().Get("name"))
	if err != nil {
		return err
	}
	sendJSON(w, http.StatusCreated, b)
	return nil
}

// events lists the events after ?after=, or with ?newest=1 the newest
// alone, where a reader that has seen none starts.
func (s *Server) events(w http.ResponseWriter, r *http.Request) error {
	q := r.URL.Query()
	after, err := queryNumber(r, "after", 0)
	if err != nil {
		return err
	}
	var events []api.Event
	switch q.Get("newest") {
	case "":
		events, err = s.svc.Events(r.Context(), projectOf(r), after, q.Get("asset"))
	case "1":
		if q.Has("after") {
			return badRequest("give after or newest=1, not both")
		}
		events, err = s.svc.NewestEvent(r.Context(), projectOf(r), q.Get("asset"))
	default:
		return badRequest("newest: give 1, or leave it out")
	}
	if err != nil {
		return err
	}
	sendJSON(w, http.StatusOK, events)
	return nil
}

// inbox answers what awaits an agent in a project, or with brief=1 the
// same as at most 10 lines of text, with the project's handle and guide
// (api.Brief, service.ProjectBrief). It moves the caller's
// session cursor, so like a write it needs X-Spiffa.
func (s *Server) inbox(w http.ResponseWriter, r *http.Request) error {
	if err := spiffaHeader(r); err != nil {
		return err
	}
	q := r.URL.Query()
	if q.Get("brief") == "1" {
		brief, err := s.svc.ProjectBrief(r.Context(), whoOf(r), q.Get("project"), q.Get("session"))
		if err != nil {
			return err
		}
		sendJSON(w, http.StatusOK, brief)
		return nil
	}
	in, err := s.svc.Inbox(r.Context(), whoOf(r), q.Get("project"), q.Get("session"))
	if err != nil {
		return err
	}
	sendJSON(w, http.StatusOK, in)
	return nil
}

// wait waits for the owner's feedback that is new to the caller's session,
// as MCP's wait_for_feedback does (service.WaitForFeedback), for timeout
// seconds (55 when left out, at most an hour), and answers it, or null when
// none came in time. It moves the session's cursor on, so like a write it
// needs X-Spiffa.
func (s *Server) wait(w http.ResponseWriter, r *http.Request) error {
	if err := spiffaHeader(r); err != nil {
		return err
	}
	seconds, err := queryNumber(r, "timeout", 0)
	if err != nil {
		return err
	}
	q := r.URL.Query()
	// a longer wait is cut to MaxWait; cut before it could overflow
	timeout := time.Duration(min(seconds, int64(service.MaxWait.Seconds()))) * time.Second
	f, found, err := s.svc.WaitForFeedback(r.Context(), whoOf(r), service.WaitInput{Asset: q.Get("asset"), Project: q.Get("project"),
		Session: q.Get("session"), Timeout: timeout})
	if err != nil && r.Context().Err() != nil {
		return nil // the caller stopped waiting: no one to answer, nothing to log
	}
	if err != nil {
		return err
	}
	var answer api.Wait
	if found {
		answer.Feedback = &f
	}
	sendJSON(w, http.StatusOK, answer)
	return nil
}

// making answers what there is to make of thumbnails, previews and the like
// (api.Making).
func (s *Server) making(w http.ResponseWriter, r *http.Request) error {
	now, err := s.svc.Making(r.Context())
	if err != nil {
		return err
	}
	sendJSON(w, http.StatusOK, now)
	return nil
}

// derivatives answers the files of a recipe derived from a blob, with their
// states.
func (s *Server) derivatives(w http.ResponseWriter, r *http.Request) error {
	list, err := s.svc.Derived(r.Context(), r.PathValue("hash"), r.PathValue("recipe"))
	if err != nil {
		return err
	}
	sendJSON(w, http.StatusOK, list)
	return nil
}

// retryDerivatives queues again the files of a recipe derived from a blob
// that failed.
func (s *Server) retryDerivatives(w http.ResponseWriter, r *http.Request) error {
	if err := s.svc.RetryDerived(r.Context(), whoOf(r), r.PathValue("hash"), r.PathValue("recipe")); err != nil {
		return err
	}
	return done(w)
}

// versionStats answers the stats of version n's model of ?role= (model
// when left out), with the change since the version before; with ?level=,
// those of that LOD level (service.LevelStats), whatever the role.
func (s *Server) versionStats(w http.ResponseWriter, r *http.Request) error {
	n, err := versionOf(r)
	if err != nil {
		return err
	}
	var stats api.VersionStats
	if level := r.URL.Query().Get("level"); level != "" {
		stats, err = s.svc.LevelStats(r.Context(), projectOf(r), r.PathValue("slug"), n, level)
	} else {
		stats, err = s.svc.Stats(r.Context(), projectOf(r), r.PathValue("slug"), n, r.URL.Query().Get("role"))
	}
	if err != nil {
		return err
	}
	sendJSON(w, http.StatusOK, stats)
	return nil
}

// setLevels changes version n's LOD levels (service.LevelsChange) and
// answers them (api.Levels).
func (s *Server) setLevels(w http.ResponseWriter, r *http.Request) error {
	n, err := versionOf(r)
	if err != nil {
		return err
	}
	var ch service.LevelsChange
	if err := decode(w, r, &ch); err != nil {
		return err
	}
	levels, err := s.svc.SetLevels(r.Context(), whoOf(r), projectOf(r), r.PathValue("slug"), n, ch)
	if err != nil {
		return err
	}
	sendJSON(w, http.StatusOK, levels)
	return nil
}

// retireProfile retires the profile {id} of no project (204), as the owner
// or an agent asks (service.RetireProfile).
func (s *Server) retireProfile(w http.ResponseWriter, r *http.Request) error {
	if err := s.svc.RetireProfile(r.Context(), whoOf(r), r.PathValue("id")); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// listProjects answers the projects Spiffa knows (api.Project).
func (s *Server) listProjects(w http.ResponseWriter, r *http.Request) error {
	q := r.URL.Query()
	list, err := s.svc.Projects(r.Context(), service.ProjectQuery{Listed: q.Get("listed") == "1", Slug: q.Get("slug")})
	if err != nil {
		return err
	}
	sendJSON(w, http.StatusOK, list)
	return nil
}

// projectView answers the project ?project= names, a handle or a folder of
// its checkout, as an agent starts work on it (api.ProjectView).
func (s *Server) projectView(w http.ResponseWriter, r *http.Request) error {
	v, err := s.svc.ProjectView(r.Context(), whoOf(r), r.URL.Query().Get("project"))
	if err != nil {
		return err
	}
	sendJSON(w, http.StatusOK, v)
	return nil
}

// addProject makes the project of {folder} known (api.Project).
func (s *Server) addProject(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Folder string `json:"folder"`
	}
	if err := decode(w, r, &in); err != nil {
		return err
	}
	p, err := s.svc.AddProject(r.Context(), whoOf(r), in.Folder)
	if err != nil {
		return err
	}
	sendJSON(w, http.StatusOK, p)
	return nil
}

// checkProject reads the settings of the project of {folder} again, and
// answers it (api.Project).
func (s *Server) checkProject(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Folder string `json:"folder"`
	}
	if err := decode(w, r, &in); err != nil {
		return err
	}
	p, err := s.svc.CheckSettings(r.Context(), whoOf(r), in.Folder)
	if err != nil {
		return err
	}
	sendJSON(w, http.StatusOK, p)
	return nil
}

// initAssets plans the first fill of the assets.json of the project in
// {folder} and, with {dryRun}, answers the plan (api.AssetsInitPlan);
// otherwise an agent's asks the owner, with {reason} in {session}, and
// answers the request (api.Request), and the owner's writes the file at
// once and answers the write (api.AssetsWrite).
func (s *Server) initAssets(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Folder  string   `json:"folder"`
		Strip   []string `json:"strip"`
		DryRun  bool     `json:"dryRun"`
		Reason  string   `json:"reason"`
		Session string   `json:"session"`
	}
	if err := decode(w, r, &in); err != nil {
		return err
	}
	who := whoOf(r)
	switch {
	case in.DryRun:
		plan, err := s.svc.PlanAssetsInit(r.Context(), in.Folder, in.Strip)
		if err != nil {
			return err
		}
		sendJSON(w, http.StatusOK, plan)
	case who.Principal.Kind == "agent":
		req, err := s.svc.Ask(r.Context(), who, projectOf(r), service.RequestInput{Kind: "assets", Folder: in.Folder, Strip: in.Strip, Reason: in.Reason, Session: in.Session})
		if err != nil {
			return err
		}
		sendJSON(w, http.StatusCreated, req)
	default:
		written, err := s.svc.InitAssetsFile(r.Context(), who, in.Folder, in.Strip)
		if err != nil {
			return err
		}
		sendJSON(w, http.StatusOK, written)
	}
	return nil
}

// pendingAssets lists the pending assets.json changes of the project of
// ?folder= (api.PendingList).
func (s *Server) pendingAssets(w http.ResponseWriter, r *http.Request) error {
	list, err := s.svc.PendingChanges(r.Context(), r.URL.Query().Get("folder"))
	if err != nil {
		return err
	}
	sendJSON(w, http.StatusOK, list)
	return nil
}

// pickPending writes the pending changes of {assets}, or with {all} every
// one, into the assets.json of the checkout of {folder}, never the main
// one (api.PendingPick).
func (s *Server) pickPending(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Folder string   `json:"folder"`
		Assets []string `json:"assets"`
		All    bool     `json:"all"`
	}
	if err := decode(w, r, &in); err != nil {
		return err
	}
	pick, err := s.svc.PickPending(r.Context(), whoOf(r), in.Folder, in.Assets, in.All)
	if err != nil {
		return err
	}
	sendJSON(w, http.StatusOK, pick)
	return nil
}

// adoptAssets turns the main checkout's uncommitted assets.json
// differences of the project of {folder} into pending changes: an agent's
// asks the owner, with {reason} in {session}, and answers the request
// (api.Request); the owner's adopts at once (api.AdoptResult).
func (s *Server) adoptAssets(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Folder  string `json:"folder"`
		Reason  string `json:"reason"`
		Session string `json:"session"`
	}
	if err := decode(w, r, &in); err != nil {
		return err
	}
	who := whoOf(r)
	if who.Principal.Kind == "agent" {
		req, err := s.svc.Ask(r.Context(), who, projectOf(r), service.RequestInput{Kind: "adopt", Folder: in.Folder, Reason: in.Reason, Session: in.Session})
		if err != nil {
			return err
		}
		sendJSON(w, http.StatusCreated, req)
		return nil
	}
	res, err := s.svc.AdoptAssets(r.Context(), who, in.Folder)
	if err != nil {
		return err
	}
	sendJSON(w, http.StatusOK, res)
	return nil
}

// listProfiles answers the render profiles that draw ?kind=, or all.
func (s *Server) listProfiles(w http.ResponseWriter, r *http.Request) error {
	list, err := s.svc.Profiles(r.Context(), projectOf(r), r.URL.Query().Get("kind"))
	if err != nil {
		return err
	}
	sendJSON(w, http.StatusOK, list)
	return nil
}

// profileBuilds answers a profile's builds, the newest first, at most
// ?limit= (every one when left out).
func (s *Server) profileBuilds(w http.ResponseWriter, r *http.Request) error {
	limit, err := queryNumber(r, "limit", 1)
	if err != nil {
		return err
	}
	list, err := s.svc.Builds(r.Context(), projectOf(r), r.PathValue("id"), int(limit))
	if err != nil {
		return err
	}
	sendJSON(w, http.StatusOK, list)
	return nil
}

// buildProfile asks for a build of a profile with {args}, and answers the
// build queued, or the one still queued that it joined, which runs on the
// snapshot taken now, or on a later request's.
func (s *Server) buildProfile(w http.ResponseWriter, r *http.Request) error {
	in := service.BuildInput{Profile: r.PathValue("id")}
	if err := decode(w, r, &in); err != nil {
		return err
	}
	b, err := s.svc.BuildProfile(r.Context(), whoOf(r), projectOf(r), in)
	if err != nil {
		return err
	}
	sendJSON(w, http.StatusAccepted, b)
	return nil
}

// profileBuild answers a build by its id or its output hash.
func (s *Server) profileBuild(w http.ResponseWriter, r *http.Request) error {
	b, err := s.svc.Build(r.Context(), r.PathValue("id"), r.PathValue("build"))
	if err != nil {
		return err
	}
	sendJSON(w, http.StatusOK, b)
	return nil
}

// buildFile answers a file of a done build, under its output hash. Like a
// blob it may be cached: it never changes.
func (s *Server) buildFile(w http.ResponseWriter, r *http.Request) error {
	return s.svc.ServeBuildFile(w, r, r.PathValue("id"), r.PathValue("build"), r.PathValue("path"))
}

func (s *Server) reportBuildSource(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		MetaSource json.RawMessage `json:"metaSource"`
	}
	if err := decode(w, r, &in); err != nil {
		return err
	}
	if err := s.svc.ReportBuildSource(r.Context(), whoOf(r), r.PathValue("id"), r.PathValue("build"), in.MetaSource); err != nil {
		return err
	}
	return done(w)
}

// legacyTranscoder answers recorded legacy builds' bundles that load the
// KTX2 transcoder from three's examples folder on the page's origin: with the page's own transcoder of
// the three they carry, r187.
func (s *Server) legacyTranscoder(w http.ResponseWriter, r *http.Request) error {
	page := r.Clone(r.Context())
	page.URL.Path = "/dist/basis-r187/" + r.PathValue("file")
	if s.sendPageFile(w, page) {
		return nil
	}
	return notFound("not found")
}

func (s *Server) recordBuild(w http.ResponseWriter, r *http.Request) error {
	var in service.RecordBuildInput
	if err := decode(w, r, &in); err != nil {
		return err
	}
	in.Profile = r.PathValue("id")
	b, err := s.svc.RecordBuild(r.Context(), whoOf(r), projectOf(r), in)
	if err != nil {
		return err
	}
	sendJSON(w, http.StatusCreated, b)
	return nil
}

// index is the page: the routes of the page app.
func (s *Server) index(w http.ResponseWriter, _ *http.Request) error {
	send(w, http.StatusOK, s.page.index, "text/html; charset=utf-8")
	return nil
}

// notFoundPage is the page with the status 404: an address of the page
// that leads nowhere.
func (s *Server) notFoundPage(w http.ResponseWriter) {
	send(w, http.StatusNotFound, s.page.index, "text/html; charset=utf-8")
}

// pagePath is an asset's page address after a/: its slug, and /v/<n>
// when it names a version. A slug never has a part v followed by a number,
// so a trailing /v/<n> is always the version.
var pagePath = regexp.MustCompile(`^(.+?)(/v/\d+)?/?$`)

// noProjectPage is the page at an address of the assets in no project,
// /p/-/… (service.NoProjectRef, a handle no project takes): an asset's
// pages there are those of the one in no project, even when a project's
// asset has its slug too, and by a slug it had before a rename lead (308)
// to its slug now; a slug no asset in no project has leads (302) to the
// address of the one project's asset that has it, or to the project list
// of the slug when several have it; its assets and requests lead (302) to /assets and
// /requests, and anything else is the 404 page.
func (s *Server) noProjectPage(w http.ResponseWriter, r *http.Request, rest string) error {
	switch rest {
	case "":
		http.Redirect(w, r, withQuery(r, "/assets"), http.StatusFound)
		return nil
	case "requests":
		http.Redirect(w, r, withQuery(r, "/requests"), http.StatusFound)
		return nil
	}
	slug, isAsset := strings.CutPrefix(rest, "a/")
	m := pagePath.FindStringSubmatch(slug)
	if !isAsset || m == nil {
		s.notFoundPage(w)
		return nil
	}
	_, current, err := s.svc.AssetAt(r.Context(), service.NoProjectRef, m[1])
	if errors.Is(err, store.ErrNotFound) {
		// no asset in no project has it: the one a project has, or the
		// project list of the slug when several have it
		handle, current, err := s.svc.AssetAt(r.Context(), "", m[1])
		switch {
		case errors.As(err, new(*store.AmbiguousError)):
			http.Redirect(w, r, "/projects?"+url.Values{"slug": {m[1]}}.Encode(), http.StatusFound)
			return nil
		case err == nil:
			http.Redirect(w, r, withQuery(r, api.AssetURL("", handle, current, 0)+m[2]), http.StatusFound)
			return nil
		case !errors.Is(err, store.ErrNotFound):
			return err
		}
		return s.index(w, r) // the page says there is no such asset
	}
	if err != nil {
		return err
	}
	if current != m[1] {
		http.Redirect(w, r, withQuery(r, noProjectURL(current)+m[2]), http.StatusPermanentRedirect)
		return nil
	}
	return s.index(w, r)
}

// noProjectURL is the page address of the asset in no project with that
// slug, /p/-/a/<slug> (noProjectPage).
func noProjectURL(slug string) string {
	return api.AssetURL("", "", slug, 0)
}

// projectPage is the page at an address in a project, /p/<handle>/…. One
// on a handle the project had before leads (302) to its handle now, and
// one of its asset by a slug the asset had before a rename (308) to its
// slug now, the version and query kept (a fragment stays with the
// browser). An unknown handle is the 404 page; an unknown slug gets the
// page, which says so. Only a handle names the project here: anything
// else, such as a folder escaped into the path, is the 404 page, so that a
// page's GET never runs git on a folder or learns a project (ScopeOf).
func (s *Server) projectPage(w http.ResponseWriter, r *http.Request) error {
	handle, rest := r.PathValue("handle"), r.PathValue("rest")
	if handle == service.NoProjectRef {
		return s.noProjectPage(w, r, rest)
	}
	if store.HandleFor(handle, "") != handle {
		s.notFoundPage(w)
		return nil
	}
	sc, err := s.svc.ScopeOf(r.Context(), handle)
	switch {
	case errors.Is(err, store.ErrNotFound) || errors.Is(err, store.ErrInvalid):
		s.notFoundPage(w)
		return nil
	case err != nil:
		return err
	case sc.Handle != handle:
		http.Redirect(w, r, withQuery(r, "/p/"+sc.Handle+"/"+rest), http.StatusFound)
		return nil
	}
	slug, isAsset := strings.CutPrefix(rest, "a/")
	if m := pagePath.FindStringSubmatch(slug); isAsset && m != nil {
		at, current, err := s.svc.AssetAt(r.Context(), handle, m[1])
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			return err
		}
		if err == nil && at == handle && current != m[1] {
			http.Redirect(w, r, withQuery(r, "/p/"+handle+"/a/"+current+m[2]), http.StatusPermanentRedirect)
			return nil
		}
	}
	return s.index(w, r)
}

// oldAssetPage leads an asset's old address, /a/<slug>[/v/<n>], to its
// address in the one project that has the slug or an alias of it (302),
// its version and query kept. When several have it (an asset in no project
// counts), one asset created before the projects migration is the one the
// address named, which it leads to (302), /p/-/a/<slug> for one in no
// project (noProjectPage); with none or more, it leads to the project list
// of the slug (302). None is the 404 page. An asset in no project that
// alone has the slug leads (302) to its address, /p/-/a/<slug>, and by a
// slug it had before a rename (308) to that address at its slug now, so the
// page has the one address every link names.
func (s *Server) oldAssetPage(w http.ResponseWriter, r *http.Request) error {
	m := pagePath.FindStringSubmatch(r.PathValue("slug"))
	if m == nil {
		s.notFoundPage(w)
		return nil
	}
	handle, current, err := s.svc.AssetAt(r.Context(), "", m[1])
	if errors.As(err, new(*store.AmbiguousError)) {
		var found bool
		if handle, current, found, err = s.svc.OldAssetAt(r.Context(), m[1]); err == nil && !found {
			http.Redirect(w, r, "/projects?"+url.Values{"slug": {m[1]}}.Encode(), http.StatusFound)
			return nil
		}
		if err == nil && handle == "" {
			http.Redirect(w, r, withQuery(r, noProjectURL(current)+m[2]), http.StatusFound)
			return nil
		}
	}
	switch {
	case errors.Is(err, store.ErrNotFound):
		s.notFoundPage(w)
	case err != nil:
		return err
	case handle != "":
		http.Redirect(w, r, withQuery(r, api.AssetURL("", handle, current, 0)+m[2]), http.StatusFound)
	case current != m[1]:
		http.Redirect(w, r, withQuery(r, noProjectURL(current)+m[2]), http.StatusPermanentRedirect)
	default:
		http.Redirect(w, r, withQuery(r, noProjectURL(current)+m[2]), http.StatusFound)
	}
	return nil
}

// withQuery is the address to with r's query, when it has one.
func withQuery(r *http.Request, to string) string {
	if r.URL.RawQuery != "" {
		return to + "?" + r.URL.RawQuery
	}
	return to
}

// pageFile is a file of the page build or of the installable app, and the
// answer to any other path.
func (s *Server) pageFile(w http.ResponseWriter, r *http.Request) error {
	if s.sendPageFile(w, r) {
		return nil
	}
	return notFound("not found")
}

// sendPageFile answers a GET or HEAD of a file of the page build or of the
// installable app, and tells whether it did. An immutable file may be kept
// for a year; any other keeps guard's no-store. JS and CSS go gzipped to a
// client that takes it.
func (s *Server) sendPageFile(w http.ResponseWriter, r *http.Request) bool {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		return false
	}
	f, ok := s.page.file(r.URL.Path)
	if !ok {
		return false
	}
	h := w.Header()
	if f.immutable {
		h.Set("Cache-Control", "public, max-age=31536000, immutable")
	}
	body := f.body
	if f.gzipped != nil {
		h.Add("Vary", "Accept-Encoding")
		if files.AcceptsGzip(r.Header.Get("Accept-Encoding")) {
			h.Set("Content-Encoding", "gzip")
			body = f.gzipped()
		}
	}
	send(w, http.StatusOK, body, f.contentType)
	return true
}
