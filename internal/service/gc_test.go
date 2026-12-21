package service_test

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/spiffa/spiffa/internal/api"
	"github.com/spiffa/spiffa/internal/derive"
	"github.com/spiffa/spiffa/internal/files"
	"github.com/spiffa/spiffa/internal/logtest"
	"github.com/spiffa/spiffa/internal/profile"
	"github.com/spiffa/spiffa/internal/service"
	"github.com/spiffa/spiffa/internal/store"
	"github.com/spiffa/spiffa/internal/testenv"
)

// onDisk tells whether the file store holds the file of the blob hash.
func (d *deriving) onDisk(t *testing.T, hash string) bool {
	t.Helper()
	_, err := os.Stat(d.fs.Path(hash))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		t.Fatal(err)
	}
	return err == nil
}

// recorded tells whether the blob hash has its row.
func (d *deriving) recorded(t *testing.T, hash string) bool {
	t.Helper()
	ok, err := d.st.HasBlob(t.Context(), hash)
	if err != nil {
		t.Fatal(err)
	}
	return ok
}

// collect runs a garbage collection as if it were after from now.
func (d *deriving) collect(t *testing.T, after time.Duration, dryRun bool) api.GCReport {
	t.Helper()
	r, err := d.svc.CollectGarbage(t.Context(), time.Now().Add(after), dryRun)
	if err != nil {
		t.Fatalf("collecting garbage: %v", err)
	}
	return r
}

// orphan stores data as a blob with no row, as a refused publish leaves
// one, its file last changed age ago, and returns its hash.
func (d *deriving) orphan(t *testing.T, data string, age time.Duration) string {
	t.Helper()
	b, err := d.fs.IngestReader(t.Context(), strings.NewReader(data), "", int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	then := time.Now().Add(-age)
	if err := os.Chtimes(d.fs.Path(b.Hash), then, then); err != nil {
		t.Fatal(err)
	}
	return b.Hash
}

// upload stores data as the owner uploads a file, recorded and used by
// nothing, and returns its hash.
func (d *deriving) upload(t *testing.T, data, name string) string {
	t.Helper()
	b, err := d.svc.Upload(t.Context(), owner, strings.NewReader(data), name)
	if err != nil {
		t.Fatal(err)
	}
	return b.Hash
}

// image publishes a version of the image asset slug, a picture of data, as
// the agent, and returns its file's hash.
func (d *deriving) image(t *testing.T, slug, data string, draft bool) string {
	t.Helper()
	path := writeFile(t, t.TempDir(), "picture.png", data)
	v := publish(t, d.svc, agent, slug, service.PublishInput{Kind: "image", Draft: draft, Files: []service.FileInput{{Path: path, Role: "image"}}})
	return v.Files[0].Hash
}

// A collection a day and an hour on keeps a blob of every kind of
// reference: the files of versions, drafts and withdrawn versions, a
// comment's and a draft's attachments, a build's manifest, the files it
// lists and their gzip twins, a build's log and a derived file; it sweeps
// the blob nothing references.
func TestGCKeepsEveryRoot(t *testing.T) {
	d := newDeriving(t, "20971520")
	ctx := t.Context()
	roots := map[string]string{
		"a version's file": d.image(t, "hero", "a version's picture", false),
		"a draft's file":   d.image(t, "hero", "a draft's picture", true),
	}
	asset, err := d.st.AssetBySlug(ctx, "", "hero")
	if err != nil {
		t.Fatal(err)
	}
	withdrawn, err := d.fs.IngestReader(ctx, strings.NewReader("a withdrawn version's picture"), "w.png", 100)
	if err != nil {
		t.Fatal(err)
	}
	err = d.st.Write(ctx, func(tx *store.Tx) error {
		v, err := tx.AddVersion(store.Version{AssetID: asset.ID, Withdrawn: store.Now()})
		if err == nil {
			err = tx.AddBlob(withdrawn)
		}
		if err == nil {
			_, err = tx.AddFile(store.File{VersionID: v.ID, Role: "image", Name: "w.png", Hash: withdrawn.Hash})
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	roots["a withdrawn version's file"] = withdrawn.Hash

	roots["a comment's attachment"] = d.upload(t, "a comment's picture", "shot.png")
	if _, err := d.svc.NewThread(ctx, owner, "", "hero", service.NewThreadInput{Body: "look", Attachments: []service.AttachmentInput{{Hash: roots["a comment's attachment"]}}}); err != nil {
		t.Fatal(err)
	}
	roots["a draft's attachment"] = d.upload(t, "a draft's picture", "pin.png")
	_, err = d.svc.PutDraft(ctx, owner, "", "new:1", service.DraftInput{Asset: "hero", Body: "half",
		Attachments: []service.AttachmentInput{{Hash: roots["a draft's attachment"], Role: "preview"}}})
	if err != nil {
		t.Fatal(err)
	}

	look := t.TempDir()
	writeFile(t, look, "index.js", "export const renderer = () => null;")
	if err := d.st.Write(ctx, func(tx *store.Tx) error {
		_, err := tx.PutProfile(store.Profile{ID: "look", Title: "Look", Form: "folder", Path: look, Entry: "index.js"})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	b, err := d.svc.RecordBuild(ctx, owner, "", service.RecordBuildInput{Profile: "look", Dir: look, Entry: "index.js"})
	if err != nil {
		t.Fatal(err)
	}
	row, err := d.st.Build(ctx, b.ID)
	if err != nil {
		t.Fatal(err)
	}
	m := readManifest(t, d, row.Manifest)
	roots["a build's manifest"] = row.Manifest
	roots["a build's file"] = m.Files["index.js"].Hash
	roots["a build file's gzip twin"] = m.Files["index.js"].GZ

	log, err := d.fs.IngestReader(ctx, strings.NewReader("the build failed"), "build.log", 100)
	if err != nil {
		t.Fatal(err)
	}
	err = d.st.Write(ctx, func(tx *store.Tx) error {
		queued, _, err := tx.QueueBuild(store.ProfileBuild{ProfileID: "look"})
		if err == nil {
			_, err = tx.ClaimBuild()
		}
		if err == nil {
			err = tx.FailBuild(queued.ID, log, "boom")
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	roots["a failed build's log"] = log.Hash

	thumb, err := d.fs.IngestReader(ctx, strings.NewReader("a thumbnail"), "thumb.webp", 100)
	if err != nil {
		t.Fatal(err)
	}
	err = d.st.Write(ctx, func(tx *store.Tx) error {
		claimed, err := tx.ClaimDerivative("image", store.Now())
		if err != nil || claimed == nil || claimed.Source != roots["a version's file"] {
			return fmt.Errorf("claimed %+v, %v; want the version's thumbnail", claimed, err)
		}
		return tx.FinishDerivative(claimed.DerivativeKey, thumb, "stamp")
	})
	if err != nil {
		t.Fatal(err)
	}
	roots["a thumbnail or preview"] = thumb.Hash
	nobody := d.upload(t, "nobody's file", "nobody.png")

	r := d.collect(t, 25*time.Hour, false)
	if r.Blobs != 1 || r.Bytes != int64(len("nobody's file")) || r.Derivatives != 0 || r.Builds != 0 || r.Files != 0 {
		t.Errorf("the collection's report %+v, want one blob of %d bytes", r, len("nobody's file"))
	}
	for what, hash := range roots {
		if hash == "" || !d.recorded(t, hash) || !d.onDisk(t, hash) {
			t.Errorf("%s (%q) was swept", what, hash)
		}
	}
	if d.recorded(t, nobody) || d.onDisk(t, nobody) {
		t.Error("the blob nothing references was kept")
	}
}

// readManifest is the manifest of a build, read from its blob hash.
func readManifest(t *testing.T, d *deriving, hash string) profile.Manifest {
	t.Helper()
	f, err := d.fs.Open(hash)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var buf bytes.Buffer
	if _, err := buf.ReadFrom(f); err != nil {
		t.Fatal(err)
	}
	m, err := profile.ParseManifest(buf.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	return m
}

// A blob nothing references goes with its file once it was last stored
// over a day ago, not before.
func TestGCSweepsOrphanAfter24h(t *testing.T) {
	d := newDeriving(t, "20971520")
	hash := d.upload(t, "nobody's file", "nobody.png")
	if r := d.collect(t, 23*time.Hour, false); r.Blobs != 0 || !d.recorded(t, hash) || !d.onDisk(t, hash) {
		t.Errorf("a collection 23 hours on: %+v, the blob recorded %v, its file %v; want both kept", r, d.recorded(t, hash), d.onDisk(t, hash))
	}
	if r := d.collect(t, 25*time.Hour, false); r.Blobs != 1 || r.Bytes != 13 || d.recorded(t, hash) || d.onDisk(t, hash) {
		t.Errorf("a collection 25 hours on: %+v, the blob recorded %v, its file %v; want both gone", r, d.recorded(t, hash), d.onDisk(t, hash))
	}
}

// A publish refused at its second file, outside the allowed folders,
// leaves the first file it stored under blobs/ with no row: the disk walk
// removes it once it is over a day old, and a dry run only counts it.
func TestGCSweepsBlobsOfRefusedPublish(t *testing.T) {
	d := newDeriving(t, "20971520")
	first := writeFile(t, t.TempDir(), "first.png", "the first file")
	_, err := d.svc.Publish(t.Context(), agent, "", "hero", service.PublishInput{Kind: "image",
		Files: []service.FileInput{{Path: first, Role: "image"}, {Path: testenv.SystemFile(), Role: "render:front", Name: "front.png"}}})
	if !errors.Is(err, service.ErrForbidden) {
		t.Fatalf("the publish: %v, want it forbidden", err)
	}
	hash := sha("the first file")
	if !d.onDisk(t, hash) || d.recorded(t, hash) {
		t.Fatalf("the first file: on disk %v, recorded %v; want it on disk with no row", d.onDisk(t, hash), d.recorded(t, hash))
	}
	if r := d.collect(t, 25*time.Hour, true); r.Files != 1 || r.Bytes != 14 || !d.onDisk(t, hash) {
		t.Errorf("a dry run 25 hours on: %+v, the file on disk %v; want it counted and kept", r, d.onDisk(t, hash))
	}
	if r := d.collect(t, 23*time.Hour, false); r.Files != 0 || !d.onDisk(t, hash) {
		t.Errorf("a collection 23 hours on: %+v, the file on disk %v; want it kept", r, d.onDisk(t, hash))
	}
	if r := d.collect(t, 25*time.Hour, false); r.Files != 1 || r.Bytes != 14 || d.onDisk(t, hash) {
		t.Errorf("a collection 25 hours on: %+v, the file on disk %v; want it removed", r, d.onDisk(t, hash))
	}
}

// A publish whose file is stored already, as a file over a day old with no
// row, races a collection: whichever comes first, the version's file is
// there once both are done. While a sweep holds the file store, a publish
// stores and records nothing.
func TestDedupeHitSurvivesSweep(t *testing.T) {
	d := newDeriving(t, "20971520")
	ctx := t.Context()
	dir := t.TempDir()

	held := writeFile(t, dir, "held.png", "held back")
	release := d.fs.Exclusive()
	published := make(chan error)
	go func() {
		_, err := d.svc.Publish(ctx, agent, "", "hero", service.PublishInput{Kind: "image", Files: []service.FileInput{{Path: held, Role: "image"}}})
		published <- err
	}()
	time.Sleep(200 * time.Millisecond)
	if d.onDisk(t, sha("held back")) || d.recorded(t, sha("held back")) {
		t.Error("a publish stored its file while a sweep held the store")
	}
	release()
	if err := <-published; err != nil {
		t.Fatal(err)
	}

	for i := range 50 {
		data := fmt.Sprintf("round %d", i)
		path := writeFile(t, dir, fmt.Sprintf("round-%d.png", i), data)
		d.orphan(t, data, 25*time.Hour)
		var wg sync.WaitGroup
		var v api.VersionDetail
		var published, collected error
		wg.Go(func() {
			v, published = d.svc.Publish(ctx, agent, "", "hero", service.PublishInput{Kind: "image", Files: []service.FileInput{{Path: path, Role: "image"}}})
		})
		wg.Go(func() { _, collected = d.svc.CollectGarbage(ctx, time.Now(), false) })
		wg.Wait()
		if published != nil || collected != nil {
			t.Fatalf("round %d: publishing %v, collecting %v", i, published, collected)
		}
		f, err := d.fs.Open(v.Files[0].Hash)
		if err != nil {
			t.Fatalf("round %d: the version's file: %v", i, err)
		}
		f.Close()
	}
}

// A derived file whose bytes are stored already, as a file over a day old
// with no row, is made while collections run: once it is done, its file is
// there. So for a file the job wrote, stored by a rename, and for one the
// recipe stored itself, as the gzip twin is. While a sweep holds the file
// store, a job's end is not recorded.
func TestDeriveFinishSurvivesSweep(t *testing.T) {
	logtest.Capture(t)
	d := newDeriving(t, "20971520")
	ctx := t.Context()
	madeOf := func(j derive.Job) string { return "made of " + j.Derivative.Source }
	for _, c := range []struct {
		name string
		run  func(ctx context.Context, j derive.Job) (derive.Result, error)
	}{
		{"wrote", func(_ context.Context, j derive.Job) (derive.Result, error) {
			path := filepath.Join(j.Dir, "out.txt")
			return derive.Result{Path: path, Name: "out.txt"}, os.WriteFile(path, []byte(madeOf(j)), 0o644)
		}},
		{"stored", func(ctx context.Context, j derive.Job) (derive.Result, error) {
			b, err := j.Files.IngestReader(ctx, strings.NewReader(madeOf(j)), "out.txt", 1<<10)
			return derive.Result{Blob: b}, err
		}},
	} {
		recipe := derive.Recipe{Name: "test-" + c.name, Rev: 1, Lane: "test", Timeout: time.Minute, Run: c.run}
		tools := derive.ToolsFor(d.cfg)
		tools.Lanes = nil
		q := derive.New(d.st, d.fs, tools, recipe)
		running, stop := context.WithCancel(context.Background())
		done := make(chan struct{})
		go func() {
			defer close(done)
			q.Run(running)
		}()
		// a version's file to make a derived file of, and the request of it
		source := func(round string) string {
			t.Helper()
			text := writeFile(t, t.TempDir(), "source.txt", c.name+" source "+round)
			return publish(t, d.svc, agent, "notes", service.PublishInput{Kind: "text", Files: []service.FileInput{{Path: text, Role: "text"}}}).Files[0].Hash
		}
		request := func(source string) store.Derivative {
			t.Helper()
			row, err := q.Request(ctx, derive.Request{Source: source, Recipe: recipe.Name})
			if err != nil {
				t.Fatal(err)
			}
			return row
		}

		held := source("held")
		release := d.fs.Exclusive()
		row := request(held)
		time.Sleep(300 * time.Millisecond)
		if got, err := d.st.Derivative(ctx, row.DerivativeKey); err != nil || got.State == "done" {
			t.Errorf("%s: the job's end was recorded while a sweep held the store: %+v, %v", c.name, got, err)
		}
		release()
		eventually(t, c.name+": the held job's end", func() bool {
			got, err := d.st.Derivative(ctx, row.DerivativeKey)
			return err == nil && got.State == "done"
		})

		for i := range 20 {
			made := source(fmt.Sprint(i))
			want := d.orphan(t, "made of "+made, 25*time.Hour)
			row := request(made)
			var err error
			for until := time.Now().Add(time.Minute); row.State != "done"; {
				if row.State == "failed" || time.Now().After(until) {
					t.Fatalf("%s, round %d: the derived file %+v", c.name, i, row)
				}
				if _, err := d.svc.CollectGarbage(ctx, time.Now(), false); err != nil {
					t.Fatal(err)
				}
				if row, err = d.st.Derivative(ctx, row.DerivativeKey); err != nil {
					t.Fatal(err)
				}
			}
			if row.Output != want || !d.recorded(t, want) || !d.onDisk(t, want) {
				t.Fatalf("%s, round %d: made %s (recorded %v, on disk %v), want %s", c.name, i, row.Output, d.recorded(t, want), d.onDisk(t, want), want)
			}
		}
		stop()
		<-done
	}
}

// Every check a publish's request allows, the threads it answers and the
// assets it links to among them, comes before any file is stored.
func TestPublishChecksBeforeStoring(t *testing.T) {
	d := newDeriving(t, "20971520")
	path := writeFile(t, t.TempDir(), "hero.png", "checked first")
	for what, in := range map[string]service.PublishInput{
		"an unknown thread":                    {Answers: []string{"0123abcd"}},
		"a link to an asset that is not there": {Links: []service.PublishLink{{To: "nope", Type: "related"}}},
	} {
		in.Kind, in.Files = "image", []service.FileInput{{Path: path, Role: "image"}}
		if _, err := d.svc.Publish(t.Context(), agent, "", "hero", in); err == nil {
			t.Errorf("a publish with %s was taken", what)
		}
	}
	if d.onDisk(t, sha("checked first")) {
		t.Error("a refused publish stored its file")
	}
}

// A thread's file role Spiffa does not know is refused before any file it
// attaches by path is read.
func TestNewThreadChecksRoleBeforeStoring(t *testing.T) {
	d := newDeriving(t, "20971520")
	d.image(t, "hero", "a picture", false)
	shot := writeFile(t, t.TempDir(), "shot.png", "never stored")
	_, err := d.svc.NewThread(t.Context(), owner, "", "hero", service.NewThreadInput{Body: "here", FileRole: "nope",
		Attachments: []service.AttachmentInput{{Path: shot}}})
	if !errors.Is(err, store.ErrInvalid) || !strings.Contains(err.Error(), `file role "nope"`) {
		t.Errorf("a thread on file role nope: %v, want it invalid", err)
	}
	if d.onDisk(t, sha("never stored")) {
		t.Error("the refused thread stored its attachment")
	}
}

// A publish stores the parts file it checked, the bytes it read, and
// refuses a model whose node paths changed after its parts file was
// checked against them: what is stored is what was checked.
func TestPublishStoresTheCheckedParts(t *testing.T) {
	d := newDeriving(t, "20971520")
	dir := t.TempDir()
	model, parts := filepath.Join(dir, "hero.glb"), filepath.Join(dir, "parts.json")
	copyFile := func(from, to string) {
		t.Helper()
		if err := os.WriteFile(to, mustRead(t, from), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	copyFile(fixture(t, "parts-v1.glb"), model)
	copyFile(fixture(t, "parts.json"), parts)
	checked := fileSHA(t, parts)
	files := []service.FileInput{{Path: model, Role: "model"}, {Path: parts, Role: "parts"}}

	service.SetAfterChecks(d.svc, func() { writeFile(t, dir, "parts.json", `{"spiffaParts": 1, "parts": "changed"}`) })
	v := d.publishModel(t, "hero", false, files...)
	if v.Files[1].Hash != checked {
		t.Errorf("the stored parts file is %s, want the bytes checked, %s", v.Files[1].Hash, checked)
	}

	copyFile(fixture(t, "parts.json"), parts)
	service.SetAfterChecks(d.svc, func() { copyFile(fixture(t, "names.glb"), model) })
	_, err := d.svc.Publish(t.Context(), agent, "", "hero", service.PublishInput{Files: files})
	if !errors.Is(err, store.ErrInvalid) || !strings.Contains(err.Error(), "changed") {
		t.Errorf("a model changed after its parts file was checked: %v, want it refused", err)
	}
}

// The scrub hashes the blobs again, those never checked first, then the
// one checked longest ago, up to its budget (always one at least). A blob
// whose bytes no longer have its hash is marked corrupt, logged and
// announced (blob.corrupt) once, and kept.
func TestScrubMarksCorrupt(t *testing.T) {
	logged := logtest.Capture(t)
	d := newDeriving(t, "20971520")
	ctx := t.Context()
	first, second := d.upload(t, "the first picture", "first.png"), d.upload(t, "the second picture", "second.png")
	verified := func(hash string) (string, string) {
		t.Helper()
		var at, corrupt string
		err := d.st.Read().QueryRowContext(ctx, "SELECT coalesce(verified, ''), coalesce(corrupt, '') FROM blobs WHERE hash = unhex(?)", hash).Scan(&at, &corrupt)
		if err != nil {
			t.Fatal(err)
		}
		return at, corrupt
	}
	scrub := func(budget int64) api.ScrubReport {
		t.Helper()
		r, err := d.svc.Scrub(ctx, budget)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	if r := scrub(1); r.Blobs != 1 || r.Corrupt != 0 {
		t.Errorf("a scrub of 1 byte: %+v, want one blob hashed", r)
	}
	if r := scrub(1); r.Blobs != 1 {
		t.Errorf("a second scrub of 1 byte: %+v, want the other blob hashed", r)
	}
	for _, hash := range []string{first, second} {
		if at, corrupt := verified(hash); at == "" || corrupt != "" {
			t.Errorf("blob %s: verified %q, corrupt %q; want verified", hash, at, corrupt)
		}
	}

	path := d.fs.Path(first)
	if err := os.Chmod(path, 0o644); err != nil {
		t.Fatal(err)
	}
	data := mustRead(t, path)
	data[0] ^= 1
	if err := os.WriteFile(path, data, 0o444); err != nil {
		t.Fatal(err)
	}
	if r := scrub(1 << 30); r.Blobs != 2 || r.Corrupt != 1 || r.Bytes != int64(len("the first picture")+len("the second picture")) {
		t.Errorf("a scrub after a byte flipped: %+v, want two blobs hashed, one corrupt", r)
	}
	if _, corrupt := verified(first); corrupt == "" || !d.onDisk(t, first) || !d.recorded(t, first) {
		t.Errorf("the flipped blob: corrupt %q, on disk %v, recorded %v; want it marked and kept", corrupt, d.onDisk(t, first), d.recorded(t, first))
	}
	if r := scrub(1 << 30); r.Blobs != 1 || r.Corrupt != 0 {
		t.Errorf("a scrub after that: %+v, want the sound blob alone hashed", r)
	}
	events, err := d.st.EventsAfter(ctx, 0, store.Scope{}, 0)
	if err != nil {
		t.Fatal(err)
	}
	var announced []string
	for _, e := range events {
		if e.Type == "blob.corrupt" {
			var p struct{ Hash string }
			if err := json.Unmarshal(e.Payload, &p); err != nil {
				t.Fatal(err)
			}
			announced = append(announced, p.Hash)
		}
	}
	if !slices.Equal(announced, []string{first}) {
		t.Errorf("blob.corrupt events for %q, want one for %s", announced, first)
	}
	if !strings.Contains(logged.String(), first) {
		t.Errorf("the log does not name the corrupt blob:\n%s", logged)
	}
}

// The disk walk removes the scratch in tmp/ over a day old: unfinished
// ingests, derived files' and builds' folders, read-only ones too; it
// keeps a younger one, the folder of a build still queued, and anything
// else.
func TestDiskWalkRemovesStaleScratch(t *testing.T) {
	d := newDeriving(t, "20971520")
	ctx := t.Context()
	tmp := files.TmpDir(d.home)
	old := time.Now().Add(-25 * time.Hour)
	// a folder holds a read-only cache, as npm leaves one, unless it is kept
	entry := func(name string, folder bool, age time.Time) string {
		t.Helper()
		path := filepath.Join(tmp, name)
		if folder {
			cache := filepath.Join(path, "cache")
			if err := os.MkdirAll(cache, 0o700); err != nil {
				t.Fatal(err)
			}
			writeFile(t, cache, "package.json", "{}")
			if err := os.Chmod(cache, 0o500); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { os.Chmod(cache, 0o700) })
		} else {
			writeFile(t, tmp, name, "part of a file")
		}
		if err := os.Chtimes(path, age, age); err != nil {
			t.Fatal(err)
		}
		return path
	}
	var queued store.ProfileBuild
	err := d.st.Write(ctx, func(tx *store.Tx) error {
		_, err := tx.PutProfile(store.Profile{ID: "look", Title: "Look", Form: "folder", Path: t.TempDir(), Entry: "index.js",
			BuildCommand: []string{"true"}})
		if err == nil {
			queued, _, err = tx.QueueBuild(store.ProfileBuild{ProfileID: "look"})
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	gone := []string{entry("ingest-1234", false, old), entry("derive-5678", true, old), entry("build-gone", true, old)}
	kept := []string{entry("ingest-new", false, time.Now()), entry("build-"+queued.ID, true, old), entry("notes-old", false, old)}

	if r := d.collect(t, 0, false); r.Files != 3 {
		t.Errorf("the collection's report %+v, want 3 files", r)
	}
	for _, path := range gone {
		if _, err := os.Lstat(path); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("%s was kept (%v)", path, err)
		}
	}
	for _, path := range kept {
		if _, err := os.Lstat(path); err != nil {
			t.Errorf("%s was removed: %v", path, err)
		}
	}
}

// A dry run counts what a collection would remove and changes nothing: the
// same collection then removes what it counted.
func TestGCDryRunChangesNothing(t *testing.T) {
	d := newDeriving(t, "20971520")
	ctx := t.Context()
	d.image(t, "hero", "a picture", false)
	d.upload(t, "nobody's file", "nobody.png")
	d.orphan(t, "a file with no row", 0)
	writeFile(t, files.TmpDir(d.home), "ingest-1234", "part of a file")
	th := newThread(t, d.svc, owner, "hero", "the cap is too yellow")
	feedback, err := d.st.EventsAfter(ctx, 0, store.Scope{Feedback: true}, 0)
	if err != nil || len(feedback) != 1 || feedback[0].ThreadID != th.ID {
		t.Fatalf("the owner's feedback %+v, %v", feedback, err)
	}
	err = d.st.Write(ctx, func(tx *store.Tx) error {
		claimed, err := tx.ClaimDerivative("image", store.Now())
		if err != nil || claimed == nil {
			return fmt.Errorf("claimed %+v, %v; want the thumbnail", claimed, err)
		}
		if err := tx.FailDerivative(claimed.DerivativeKey, "bad", "stamp", 0); err != nil {
			return err
		}
		if _, err := tx.NewPairingCode(store.OwnerID, time.Minute); err != nil {
			return err
		}
		if err := tx.Hold("claude-code", "s1", []int64{feedback[0].ID}); err != nil {
			return err
		}
		return tx.SetCursor("claude-code", "s1", feedback[0].ID-1)
	})
	if err != nil {
		t.Fatal(err)
	}
	state := func() string {
		t.Helper()
		var out []string
		for _, table := range []string{"blobs", "derivatives", "pairing_codes", "held", "cursors", "profile_builds", "version_files"} {
			var n int
			if err := d.st.Read().QueryRowContext(ctx, "SELECT count(*) FROM "+table).Scan(&n); err != nil {
				t.Fatal(err)
			}
			out = append(out, fmt.Sprintf("%s %d", table, n))
		}
		err := filepath.WalkDir(d.home, func(path string, e fs.DirEntry, err error) error {
			if err == nil && !e.IsDir() && !strings.HasPrefix(e.Name(), "spiffa.db") {
				out = append(out, path)
			}
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
		return strings.Join(out, "\n")
	}
	before := state()
	month := 31 * 24 * time.Hour
	dry := d.collect(t, month, true)
	want := api.GCReport{Derivatives: 1, Blobs: 1, Files: 2, PairingCodes: 1, Held: 1, Bytes: int64(len("nobody's file") + len("a file with no row"))}
	if dry != want {
		t.Errorf("the dry run's report %+v, want %+v", dry, want)
	}
	if after := state(); after != before {
		t.Errorf("the dry run changed what is stored:\n%s\nwas\n%s", after, before)
	}
	if r := d.collect(t, month, false); r != dry {
		t.Errorf("the collection's report %+v, want the dry run's %+v", r, dry)
	}
	if after := state(); after == before {
		t.Error("the collection after the dry run changed nothing")
	}
}

// A collection revokes the devices unseen for 60 days, and says which once
// its write is done, so that their open sockets close; it never deletes
// them, so Devices lists them. A dry run counts them alone.
func TestGarbageCollectionRevokesUnseenDevices(t *testing.T) {
	svc, st := newService(t)
	unseen, recent := pairDevice(t, svc, "Unseen"), pairDevice(t, svc, "Recent")
	if _, err := svc.RemoteCaller(t.Context(), recent, pairedAt, "203.0.113.7"); err != nil {
		t.Fatal(err)
	}
	var said [][]string
	svc.OnDevicesRevoked(func(ids []string) { said = append(said, ids) })
	revoked := func() map[string]bool {
		t.Helper()
		devices, err := svc.Devices(t.Context(), owner)
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]bool{}
		for _, d := range devices {
			out[d.Label] = d.Revoked != ""
		}
		return out
	}
	// the recent one was last seen 59 days before the collection
	now := time.Now()
	devices, err := st.Devices(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range devices {
		if d.Label == "Recent" {
			seenAt(t, st, d.ID, now.Add(-59*24*time.Hour))
			continue
		}
		seenAt(t, st, d.ID, now.Add(-60*24*time.Hour-time.Minute))
	}
	for _, c := range []struct {
		dryRun bool
		count  int
		want   map[string]bool
		told   int
	}{
		{true, 1, map[string]bool{"Unseen": false, "Recent": false}, 0},
		{false, 1, map[string]bool{"Unseen": true, "Recent": false}, 1},
		{false, 0, map[string]bool{"Unseen": true, "Recent": false}, 1},
	} {
		r, err := svc.CollectGarbage(t.Context(), now, c.dryRun)
		if err != nil || r.Devices != c.count {
			t.Errorf("a collection, dry run %t: %d devices (%v), want %d", c.dryRun, r.Devices, err, c.count)
		}
		if got := revoked(); !maps.Equal(got, c.want) {
			t.Errorf("revoked after it, dry run %t: %v, want %v", c.dryRun, got, c.want)
		}
		if len(said) != c.told || len(said) == 1 && len(said[0]) != 1 {
			t.Errorf("told of %v, want %d times one device", said, c.told)
		}
	}
	if _, err := svc.RemoteCaller(t.Context(), unseen, pairedAt, "203.0.113.7"); !errors.Is(err, service.ErrUnauthorized) {
		t.Errorf("the unseen device: %v, want ErrUnauthorized", err)
	}
	if _, err := svc.RemoteCaller(t.Context(), recent, pairedAt, "203.0.113.7"); err != nil {
		t.Errorf("the recent device: %v", err)
	}
}

// seenAt has a device last seen at the time at, by a connection of its own.
func seenAt(t *testing.T, st *store.Store, id string, at time.Time) {
	t.Helper()
	var path string
	if err := st.Read().QueryRowContext(t.Context(), "SELECT file FROM pragma_database_list WHERE name = 'main'").Scan(&path); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", "file:"+path+"?_pragma=busy_timeout(10000)")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.ExecContext(t.Context(), "UPDATE devices SET last_seen = ? WHERE id = ?", at.UTC().Format(store.TimeFormat), id); err != nil {
		t.Fatal(err)
	}
}

// Only the owner purges a version's files: the version, its files' roles
// and names, its threads and its verdicts stay, its files have no hash, and
// the next collection a day on removes their blobs and derived files.
// Purging again changes nothing.
func TestPurgeKeepsRowsAndThreads(t *testing.T) {
	d := newDeriving(t, "20971520")
	ctx := t.Context()
	first := d.image(t, "hero", "the first picture", false)
	second := d.image(t, "hero", "the second picture", false)
	th, err := d.svc.NewThread(ctx, owner, "", "hero", service.NewThreadInput{Version: 1, Body: "the first was better"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.svc.AddVerdict(ctx, owner, "", "hero", 1, service.VerdictInput{Value: "changes_requested", Body: "go back"}); err != nil {
		t.Fatal(err)
	}

	err = d.svc.Purge(ctx, agent, "", "hero", 1)
	if kind, said := service.Failure(err); kind != service.Forbidden || said != "only the owner can purge a version's files" {
		t.Errorf("an agent's purge: %v, want it forbidden", err)
	}
	for range 2 {
		if err := d.svc.Purge(ctx, owner, "", "hero", 1); err != nil {
			t.Fatal(err)
		}
	}
	check := func(when string) {
		t.Helper()
		v, err := d.svc.GetVersion(ctx, "", "hero", 1)
		if err != nil {
			t.Fatalf("v1 %s: %v", when, err)
		}
		if len(v.Files) != 1 || v.Files[0].Hash != "" || v.Files[0].Purged == "" || v.Files[0].Role != "image" || v.Files[0].Name != "picture.png" {
			t.Errorf("v1's files %s: %+v, want its file with no hash, purged", when, v.Files)
		}
		if len(v.Verdicts) != 1 {
			t.Errorf("v1's verdicts %s: %+v", when, v.Verdicts)
		}
		threads := threadsOf(t, d.svc, "hero")
		if len(threads) != 1 || threads[0].ID != th.ID || threads[0].Version != 1 {
			t.Errorf("the threads %s: %+v", when, threads)
		}
	}
	check("once purged")
	if !d.recorded(t, first) || !d.onDisk(t, first) {
		t.Error("the purge removed the blob itself; the collection does")
	}

	r := d.collect(t, 25*time.Hour, false)
	if r.Blobs != 1 || r.Derivatives != 1 || d.recorded(t, first) || d.onDisk(t, first) {
		t.Errorf("the collection after the purge: %+v; v1's blob recorded %v, on disk %v; want it and its thumbnail gone",
			r, d.recorded(t, first), d.onDisk(t, first))
	}
	if !d.recorded(t, second) || !d.onDisk(t, second) {
		t.Error("the collection removed v2's file")
	}
	check("once collected")
	if v, err := d.svc.GetVersion(ctx, "", "hero", 2); err != nil || v.Files[0].Hash != second || v.Files[0].Purged != "" {
		t.Errorf("v2: %+v, %v", v.Files, err)
	}
}

// partialUpload writes the files of the partial upload id in home's
// uploads folder, one per suffix ("" is the bytes so far), last changed age
// ago, and returns their paths.
func partialUpload(t *testing.T, home, id string, age time.Duration, suffixes ...string) []string {
	t.Helper()
	dir := files.UploadsDir(home)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	then := time.Now().Add(-age)
	var paths []string
	for _, suffix := range suffixes {
		path := writeFile(t, dir, id+suffix, "part of an upload")
		if err := os.Chtimes(path, then, then); err != nil {
			t.Fatal(err)
		}
		paths = append(paths, path)
	}
	return paths
}

// exist tells which of paths exist.
func exist(t *testing.T, paths []string) []bool {
	t.Helper()
	var out []bool
	for _, path := range paths {
		_, err := os.Lstat(path)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			t.Fatal(err)
		}
		out = append(out, err == nil)
	}
	return out
}

// A partial upload nothing has changed for 24 hours goes, with its record
// and the stop file a waiting request left; a younger one stays.
func TestGCSweepsStaleUploads(t *testing.T) {
	d := newDeriving(t, "20971520")
	stale := partialUpload(t, d.home, "stale", 25*time.Hour, "", ".info", ".stop")
	young := partialUpload(t, d.home, "young", 23*time.Hour, "", ".info")
	if r := d.collect(t, 0, false); r.Uploads != 1 {
		t.Errorf("the collection's report %+v, want 1 upload", r)
	}
	if got := exist(t, stale); slices.Contains(got, true) {
		t.Errorf("the stale upload's files %v exist %v, want none", stale, got)
	}
	if got := exist(t, young); slices.Contains(got, false) {
		t.Errorf("the young upload's files %v exist %v, want all", young, got)
	}
}

// The record of an upload whose bytes are gone, as a server killed between
// storing the file and removing the record leaves it, goes once stale.
func TestGCRemovesInfoWithoutData(t *testing.T) {
	d := newDeriving(t, "20971520")
	info := partialUpload(t, d.home, "stored", 25*time.Hour, ".info")
	if r := d.collect(t, 0, false); r.Uploads != 1 {
		t.Errorf("the collection's report %+v, want 1 upload", r)
	}
	if got := exist(t, info); got[0] {
		t.Errorf("%s was kept", info[0])
	}
}

// A dry run counts the stale uploads and removes none; the collection
// then removes what it counted.
func TestGCDryRunCountsUploads(t *testing.T) {
	d := newDeriving(t, "20971520")
	stale := partialUpload(t, d.home, "stale", 25*time.Hour, "", ".info")
	if r := d.collect(t, 0, true); r.Uploads != 1 {
		t.Errorf("the dry run's report %+v, want 1 upload", r)
	}
	if got := exist(t, stale); slices.Contains(got, false) {
		t.Errorf("after the dry run the upload's files %v exist %v, want all", stale, got)
	}
	if r := d.collect(t, 0, false); r.Uploads != 1 {
		t.Errorf("the collection's report %+v, want 1 upload", r)
	}
	if got := exist(t, stale); slices.Contains(got, true) {
		t.Errorf("after the collection the upload's files %v exist %v, want none", stale, got)
	}
}
