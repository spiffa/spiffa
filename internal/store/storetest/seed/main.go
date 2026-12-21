// Command seed writes the projects and assets of a spec into a fresh Spiffa
// home, before spiffa serve starts on it, for the page's smoke tests
// (harness.mjs startServer's seed). It writes what no publish can: missing
// files, withdrawn versions, imported threads and import requests, which
// Spiffa keeps as history from when it imported, and a project's allowed
// settings and its settings requests without the owner's allow.
//
//	go run ./internal/store/storetest/seed -home DIR -spec FILE
//
// The spec is JSON, its fields as written:
//
//	{"projects"?: [{"id", "main", "name"?, "settings"?: {"file", "files"?}}],
//	 "assets": [{"slug", "kind", "name", "project"?, "versions": [{
//		"label"?, "draft"?, "withdrawn"?, "source"?,
//		"files": [{"role", "name"?, "path"} or {"role", "name", "missing": "<reason>"}],
//		"verdicts"?: ["approved", "changes_requested" or "declined", …],
//		"threads"?: [{"body", "anchor"?, "fileRole"?, "imported"?, "unread"?, "resolved"?}]}]}],
//	 "requests"?: [{"kind", "target", "input"?, "reason"?, "agent", "status"?, "job"?}
//		or {"kind": "settings", "project", "after": {"file", "files"?}, "reason"?, "status"?}]}
//
// A project is the main checkout main's, by its id; its handle is the one
// its name gives (store.HandleFor), else its settings' name, else main's
// folder name. Its settings are a snapshot of its spiffa.json and the files
// it names (projectfile.Snapshot), stored as the owner's allow stores them
// (service.Approve): their fingerprint, assets path, use rules and
// profiles, with no heads read, so that the server reads main's HEAD at its
// first use; the first builds the allow would queue are not queued, nor
// prebuilt modules stored as builds. A
// settings request is Spiffa's, asking for the snapshot after in place of
// the project's stored one, which it names as its before.
//
// A file's path is in the spec's folder, relative to it or absolute; its
// name is the path's last element unless the spec names it. Versions are
// numbered in their order. Verdicts and threads are the owner's: an
// imported thread as the import writes it (store.ImportThread), unread
// when the spec says so; any other as the page starts one. A withdrawn
// version and a resolved thread are so as of now. A request is filed by
// its agent, then allowed or denied by the owner as its status says
// (pending when left out), and an allowed one keeps its job
// (store.Tx.SetRequestJob). The whole spec is
// written in one transaction, so a spec the store refuses leaves nothing.
// Then each version's derived files are queued as a publish queues them
// (derive's QueueVersion), but only the gzip twins of its JSON, JS and CSS
// files, as the seeder runs none of the derive tools; the server makes
// them once it starts. No HTTP route seeds anything.
package main

import (
	"cmp"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"os"
	"path/filepath"

	"github.com/spiffa/spiffa/internal/api"
	"github.com/spiffa/spiffa/internal/config"
	"github.com/spiffa/spiffa/internal/derive"
	"github.com/spiffa/spiffa/internal/files"
	"github.com/spiffa/spiffa/internal/projectfile"
	"github.com/spiffa/spiffa/internal/service"
	"github.com/spiffa/spiffa/internal/store"
)

type spec struct {
	Projects []projectSpec `json:"projects"`
	Assets   []struct {
		Slug     string        `json:"slug"`
		Kind     string        `json:"kind"`
		Name     string        `json:"name"`
		Project  string        `json:"project"`
		Versions []versionSpec `json:"versions"`
	} `json:"assets"`
	Requests []requestSpec `json:"requests"`
}

type projectSpec struct {
	ID       string                `json:"id"`
	Main     string                `json:"main"`
	Name     string                `json:"name"`
	Settings *projectfile.Snapshot `json:"settings"`
}

type requestSpec struct {
	Kind    string                `json:"kind"`
	Target  string                `json:"target"`
	Project string                `json:"project"`
	After   *projectfile.Snapshot `json:"after"`
	Input   json.RawMessage       `json:"input"`
	Reason  string                `json:"reason"`
	Agent   string                `json:"agent"`
	Status  string                `json:"status"`
	Job     string                `json:"job"`
}

type versionSpec struct {
	Label     string          `json:"label"`
	Draft     bool            `json:"draft"`
	Withdrawn bool            `json:"withdrawn"`
	Source    json.RawMessage `json:"source"`
	Files     []fileSpec      `json:"files"`
	Verdicts  []string        `json:"verdicts"`
	Threads   []threadSpec    `json:"threads"`
}

type fileSpec struct {
	Role    string `json:"role"`
	Name    string `json:"name"`
	Path    string `json:"path"`
	Missing string `json:"missing"`
	// blob is the file's, once ingested; none for a missing one
	blob files.Blob
}

type threadSpec struct {
	Body     string          `json:"body"`
	Anchor   json.RawMessage `json:"anchor"`
	FileRole string          `json:"fileRole"`
	Imported bool            `json:"imported"`
	Unread   bool            `json:"unread"`
	Resolved bool            `json:"resolved"`
}

func main() {
	home := flag.String("home", "", "the fresh Spiffa home to seed (SPIFFA_HOME)")
	specPath := flag.String("spec", "", "the spec, a JSON file")
	flag.Parse()
	if *home == "" || *specPath == "" || flag.NArg() > 0 {
		log.Fatal("usage: seed -home DIR -spec FILE")
	}
	if err := seed(context.Background(), *home, *specPath); err != nil {
		log.Fatal(err)
	}
}

// seed writes the spec at specPath into home, which has no database yet.
func seed(ctx context.Context, home, specPath string) error {
	specPath, err := filepath.Abs(specPath)
	if err != nil {
		return err
	}
	raw, err := os.Open(specPath)
	if err != nil {
		return err
	}
	defer raw.Close()
	var sp spec
	decoder := json.NewDecoder(raw)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&sp); err != nil {
		return fmt.Errorf("reading %s: %w", specPath, err)
	}
	if _, err := os.Stat(filepath.Join(home, "spiffa.db")); err == nil {
		return fmt.Errorf("%s has a database already: seed a fresh home", home)
	}

	s, err := store.Open(home)
	if err != nil {
		return err
	}
	defer s.Close()
	blobs, err := files.Open(home)
	if err != nil {
		return err
	}
	roots := []string{filepath.Dir(specPath)}
	for _, a := range sp.Assets {
		for _, v := range a.Versions {
			for i := range v.Files {
				f := &v.Files[i]
				if f.Missing != "" {
					continue
				}
				if f.Path == "" {
					return fmt.Errorf("%s: give %s a path, or the reason it is missing", a.Slug, cmp.Or(f.Name, f.Role))
				}
				path := f.Path
				if !filepath.IsAbs(path) {
					path = filepath.Join(roots[0], path)
				}
				if f.blob, err = blobs.IngestPath(ctx, path, roots); err != nil {
					return fmt.Errorf("%s: %w", a.Slug, err)
				}
			}
		}
	}

	user, _ := os.UserHomeDir()
	var written []string
	err = s.Write(ctx, func(tx *store.Tx) error {
		written = written[:0]
		for _, p := range sp.Projects {
			if err := writeProject(tx, p, user); err != nil {
				return fmt.Errorf("project %s: %w", p.ID, err)
			}
		}
		for _, a := range sp.Assets {
			asset, err := tx.CreateAsset(store.Asset{Slug: a.Slug, Kind: a.Kind, Name: a.Name, Project: a.Project})
			if err != nil {
				return err
			}
			for _, v := range a.Versions {
				id, err := writeVersion(tx, asset, v)
				if err != nil {
					return fmt.Errorf("%s: %w", a.Slug, err)
				}
				written = append(written, id)
			}
		}
		for _, r := range sp.Requests {
			if err := writeRequest(tx, r, user); err != nil {
				return fmt.Errorf("request %s: %w", cmp.Or(r.Target, r.Project), err)
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	queue := derive.New(s, blobs, derive.Tools{}, gzipRecipe()...)
	for _, id := range written {
		if err := queue.QueueVersion(ctx, id); err != nil {
			return err
		}
	}
	return nil
}

// gzipRecipe is derive's recipe of a text file's gzip twin, the one derived
// file the seeder queues: made by the server in Spiffa itself.
func gzipRecipe() []derive.Recipe {
	for _, r := range derive.Recipes(config.Config{}) {
		if r.Name == derive.GzipRecipe {
			return []derive.Recipe{r}
		}
	}
	return nil
}

// writeProject writes the project p, its handle and its allowed settings,
// as the owner's allow writes them (service.Approve); home resolves the
// paths of its profiles.
func writeProject(tx *store.Tx, p projectSpec, home string) error {
	if p.Main == "" {
		return fmt.Errorf("give the project's main checkout")
	}
	kept, err := tx.EnsureProject(store.Project{ID: p.ID, Main: p.Main})
	if err != nil {
		return err
	}
	if p.Settings != nil {
		if _, err := service.Approve(tx, kept, store.OwnerID, *p.Settings, map[string]string{}, projectfile.Settings{}, kept.Main, home); err != nil {
			return err
		}
	}
	if p.Name == "" {
		return nil
	}
	_, err = tx.EnsureHandle(p.ID, store.HandleFor(p.Name, p.Main))
	return err
}

// writeRequest files the agent's request r, or Spiffa's settings request
// (settingsRequest), and decides it as its status says, keeping an allowed
// one's job.
func writeRequest(tx *store.Tx, r requestSpec, home string) error {
	if r.Kind == "settings" {
		var err error
		if r, err = settingsRequest(tx, r, home); err != nil {
			return err
		}
	} else if err := tx.EnsureAgent(r.Agent); err != nil {
		return err
	}
	filed, err := tx.FileRequest(store.Request{Kind: r.Kind, Target: r.Target, Project: r.Project, Input: r.Input, Reason: r.Reason,
		RequestedBy: r.Agent, Session: "default"})
	if err != nil || cmp.Or(r.Status, "pending") == "pending" {
		return err
	}
	if _, err := tx.DecideRequest(filed.ID, r.Status, store.OwnerID); err != nil {
		return err
	}
	if r.Job == "" {
		return nil
	}
	return tx.SetRequestJob(filed.ID, r.Job)
}

// settingsRequest is the settings request r as Spiffa files it: by Spiffa,
// for the settings of its project, asking for the snapshot r.After in
// place of the project's stored one, its before, with what it widens.
func settingsRequest(tx *store.Tx, r requestSpec, home string) (requestSpec, error) {
	if r.After == nil {
		return requestSpec{}, fmt.Errorf("give the settings it asks for, after")
	}
	p, err := tx.Project(r.Project)
	if err != nil {
		return requestSpec{}, err
	}
	var before projectfile.Snapshot
	if p.Settings != nil {
		if err := json.Unmarshal(p.Settings, &before); err != nil {
			return requestSpec{}, err
		}
	}
	was, err := before.Settings()
	if err != nil {
		return requestSpec{}, err
	}
	is, err := r.After.Settings()
	if err != nil {
		return requestSpec{}, err
	}
	widens, err := projectfile.Widens(was, is, p.Main, home)
	if err != nil {
		return requestSpec{}, err
	}
	if widens == nil {
		widens = []projectfile.Widening{}
	}
	if r.Input, err = json.Marshal(api.SettingsAsk{Handle: p.Handle, Fingerprint: r.After.Fingerprint(), Before: before, After: *r.After,
		Widens: widens, Heads: map[string]string{}}); err != nil {
		return requestSpec{}, err
	}
	r.Target, r.Agent, r.Reason = "settings:"+p.ID, store.SpiffaID, cmp.Or(r.Reason, p.Handle+": settings changed")
	return r, nil
}

// writeVersion adds the asset's next version with its files, verdicts and
// threads, and answers its id.
func writeVersion(tx *store.Tx, asset store.Asset, v versionSpec) (string, error) {
	var withdrawn string
	if v.Withdrawn {
		withdrawn = store.Now()
	}
	ver, err := tx.AddVersion(store.Version{AssetID: asset.ID, Label: v.Label, Source: v.Source, Draft: v.Draft, Withdrawn: withdrawn})
	if err != nil {
		return "", err
	}
	for i, f := range v.Files {
		file := store.File{VersionID: ver.ID, Role: f.Role, Name: cmp.Or(f.Name, filepath.Base(f.Path)), Ord: i}
		if f.Missing != "" {
			_, err = tx.AddMissingFile(file, f.Missing)
		} else if err = tx.AddBlob(f.blob); err == nil {
			file.Hash = f.blob.Hash
			_, err = tx.AddFile(file)
		}
		if err != nil {
			return "", fmt.Errorf("v%d: %w", ver.Number, err)
		}
	}
	for _, value := range v.Verdicts {
		if _, err := tx.AddVerdict(store.Verdict{VersionID: ver.ID, ReviewerID: store.OwnerID, Value: value}); err != nil {
			return "", fmt.Errorf("v%d: %w", ver.Number, err)
		}
	}
	for _, t := range v.Threads {
		if err := writeThread(tx, ver, t); err != nil {
			return "", fmt.Errorf("v%d, thread %q: %w", ver.Number, t.Body, err)
		}
	}
	return ver.ID, nil
}

// writeThread starts the owner's thread on version v: an imported one as
// the import writes it, any other as the page does.
func writeThread(tx *store.Tx, v store.Version, t threadSpec) error {
	if t.Imported {
		// resolved at the time it was written: a resolve is never before it
		now, resolvedAt := store.Now(), ""
		if t.Resolved {
			resolvedAt = now
		}
		_, err := tx.ImportThread(store.ImportedThread{AssetID: v.AssetID, VersionID: v.ID, FileRole: t.FileRole, Anchor: t.Anchor,
			Body: t.Body, Created: now, ResolvedAt: resolvedAt, Unread: t.Unread})
		return err
	}
	if t.Unread {
		return fmt.Errorf("only an imported thread is unread")
	}
	th, err := tx.NewThread(store.NewThread{AssetID: v.AssetID, VersionID: v.ID, FileRole: t.FileRole, Anchor: t.Anchor,
		AuthorID: store.OwnerID, Body: t.Body})
	if err == nil && t.Resolved {
		_, err = tx.SetResolved(th.ID, store.OwnerID, true, 0)
	}
	return err
}
