package service_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/spiffa/spiffa/internal/api"
	"github.com/spiffa/spiffa/internal/service"
	"github.com/spiffa/spiffa/internal/store"
	"github.com/spiffa/spiffa/internal/testenv"
)

// codex is a second agent.
var codex = service.Who{Principal: store.Principal{ID: "codex", Kind: "agent", Name: "Codex"}, Local: true}

// writeFile writes a file of data into dir and returns its path.
func writeFile(t *testing.T, dir, name, data string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func sha(data string) string {
	sum := sha256.Sum256([]byte(data))
	return hex.EncodeToString(sum[:])
}

func publish(t *testing.T, svc *service.Service, who service.Who, slug string, in service.PublishInput) api.VersionDetail {
	t.Helper()
	v, err := svc.Publish(t.Context(), who, "", slug, in)
	if err != nil {
		t.Fatalf("publishing %s: %v", slug, err)
	}
	return v
}

// publishImage publishes a version of an image asset in project.
func publishImage(t *testing.T, svc *service.Service, slug, project string) api.VersionDetail {
	t.Helper()
	png := writeFile(t, t.TempDir(), "image.png", "png of "+slug)
	return publish(t, svc, agent, slug, service.PublishInput{Kind: "image", Project: project, Files: []service.FileInput{{Path: png, Role: "image"}}})
}

func newThread(t *testing.T, svc *service.Service, who service.Who, slug, body string) api.Thread {
	t.Helper()
	th, err := svc.NewThread(t.Context(), who, "", slug, service.NewThreadInput{Body: body})
	if err != nil {
		t.Fatal(err)
	}
	return th
}

func reply(t *testing.T, svc *service.Service, who service.Who, threadID, body string) api.Comment {
	t.Helper()
	c, err := svc.Reply(t.Context(), who, threadID, service.ReplyInput{Body: body})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func getAsset(t *testing.T, svc *service.Service, slug string) api.AssetDetail {
	t.Helper()
	a, err := svc.GetAsset(t.Context(), "", slug)
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func threadsOf(t *testing.T, svc *service.Service, slug string) []api.Thread {
	t.Helper()
	threads, err := svc.Threads(t.Context(), "", slug, service.ThreadQuery{})
	if err != nil {
		t.Fatal(err)
	}
	return threads
}

func commentBodies(th api.Thread) []string {
	var out []string
	for _, c := range th.Comments {
		out = append(out, c.Author+": "+c.Body)
	}
	return out
}

func TestPublishCreatesAssetVersionFilesLinks(t *testing.T) {
	svc, _ := newService(t)
	ctx := t.Context()
	dir := t.TempDir()
	glb := writeFile(t, dir, "hero.glb", "glTF hero")
	png := writeFile(t, dir, "front.png", "\x89PNG\r\n\x1a\nfront")
	if _, err := svc.EnsureAsset(ctx, agent, service.AssetInput{Slug: "char-06", Kind: "model", Name: "Hero 06", Project: testenv.Abs("/r/.git")}); err != nil {
		t.Fatal(err)
	}

	v := publish(t, svc, agent, "char-06/head", service.PublishInput{
		Kind: "model", Name: "Head", Project: testenv.Abs("/r/.git"), Note: "first try", Label: "A",
		Files:  []service.FileInput{{Path: glb, Role: "model"}, {Path: png, Role: "render:front", Name: "Front view.png"}},
		Links:  []service.PublishLink{{To: "char-06", Type: "part_of"}},
		Source: json.RawMessage(`{"tool":"blender"}`),
	})
	if v.Number != 1 || v.Author != "Claude Code" || v.AuthorKind != "agent" || v.Note != "first try" || v.Label != "A" ||
		v.Status != "in_review" || v.Draft || string(v.Source) != `{"tool":"blender"}` || string(v.Profile) != "{}" {
		t.Fatalf("published %+v", v)
	}
	if len(v.Files) != 2 ||
		v.Files[0].Role != "model" || v.Files[0].Name != "hero.glb" || v.Files[0].MIME != "model/gltf-binary" || v.Files[0].Hash != sha("glTF hero") || v.Files[0].Size != 9 ||
		v.Files[1].Role != "render:front" || v.Files[1].Name != "Front view.png" || v.Files[1].MIME != "image/png" {
		t.Fatalf("files %+v", v.Files)
	}

	a := getAsset(t, svc, "char-06/head")
	if a.Kind != "model" || a.Name != "Head" || a.Project != testenv.Abs("/r/.git") || a.Latest == nil || a.Latest.Number != 1 || len(a.Versions) != 1 ||
		a.Handle != "r" || a.URL != "http://127.0.0.1:7720/p/r/a/char-06/head" || a.Approved != nil {
		t.Fatalf("the published asset: %+v", a)
	}
	if want := []api.Link{{ID: a.Links[0].ID, From: "char-06/head", To: "char-06", FromHandle: "r", ToHandle: "r", Type: "part_of", Created: a.Links[0].Created}}; !slices.Equal(a.Links, want) {
		t.Fatalf("links %+v, want %+v", a.Links, want)
	}
	if parent := getAsset(t, svc, "char-06"); len(parent.Links) != 1 || parent.Links[0].From != "char-06/head" {
		t.Fatalf("the parent's links %+v", parent.Links)
	}
	events, err := svc.Events(ctx, "", 0, "char-06/head")
	if err != nil {
		t.Fatal(err)
	}
	if e := events[len(events)-1]; e.Type != "version.published" || e.Asset != "char-06/head" || e.Version != 1 {
		t.Fatalf("the last event %+v, want version.published of v1", e)
	}

	// A draft, of a file uploaded before, needs no kind on an asset that is there.
	b, err := svc.Upload(ctx, owner, strings.NewReader("# notes"), "notes.md")
	if err != nil || b.MIME != "text/markdown" || b.Hash != sha("# notes") {
		t.Fatalf("Upload = %+v, %v", b, err)
	}
	d := publish(t, svc, agent, "char-06/head", service.PublishInput{Draft: true, Files: []service.FileInput{{Hash: b.Hash, Role: "reference", Name: "notes.md"}}})
	if d.Number != 2 || !d.Draft || d.Files[0].MIME != "text/markdown" {
		t.Fatalf("the draft %+v", d)
	}
	if a := getAsset(t, svc, "char-06/head"); a.Latest.Number != 1 || len(a.Versions) != 2 || !a.Versions[0].Draft {
		t.Fatalf("after the draft: latest %+v, versions %+v", a.Latest, a.Versions)
	}
	if events, _ := svc.Events(ctx, "", 0, "char-06/head"); events[len(events)-1].Type != "version.drafted" {
		t.Fatalf("the draft's event %+v", events[len(events)-1])
	}

	// What is refused stores no asset and no version.
	for _, c := range []struct {
		name, slug string
		in         service.PublishInput
		want       error
	}{
		{"another kind", "char-06/head", service.PublishInput{Kind: "image", Files: []service.FileInput{{Path: png, Role: "image"}}}, store.ErrConflict},
		{"a new asset without a kind", "char-07", service.PublishInput{Files: []service.FileInput{{Path: png, Role: "image"}}}, store.ErrInvalid},
		{"no files", "char-06/head", service.PublishInput{Note: "nothing"}, store.ErrInvalid},
		{"a file outside the allowed folders", "char-08", service.PublishInput{Kind: "model", Files: []service.FileInput{{Path: glb, Role: "model"}, {Path: testenv.SystemFile(), Role: "reference"}}}, service.ErrForbidden},
		{"a file that is not there", "char-08", service.PublishInput{Kind: "model", Files: []service.FileInput{{Path: filepath.Join(dir, "nope.glb"), Role: "model"}}}, store.ErrInvalid},
		{"a role Spiffa does not know", "char-08", service.PublishInput{Kind: "model", Files: []service.FileInput{{Path: glb, Role: "Model"}}}, store.ErrInvalid},
		{"a file by hash without a name", "char-08", service.PublishInput{Kind: "model", Files: []service.FileInput{{Hash: b.Hash, Role: "model"}}}, store.ErrInvalid},
		{"a file by path and hash", "char-08", service.PublishInput{Kind: "model", Files: []service.FileInput{{Path: glb, Hash: b.Hash, Role: "model"}}}, store.ErrInvalid},
		{"a link to an unknown asset", "char-08", service.PublishInput{Kind: "model", Files: []service.FileInput{{Path: glb, Role: "model"}}, Links: []service.PublishLink{{To: "nope", Type: "related"}}}, store.ErrNotFound},
		{"a profile that is not JSON", "char-08", service.PublishInput{Kind: "model", Files: []service.FileInput{{Path: glb, Role: "model"}}, Profile: json.RawMessage(`game`)}, store.ErrInvalid},
	} {
		if _, err := svc.Publish(ctx, agent, "", c.slug, c.in); !errors.Is(err, c.want) {
			t.Errorf("%s: %v, want %v", c.name, err, c.want)
		}
	}
	if _, err := svc.GetAsset(ctx, "", "char-08"); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("a refused publish left char-08: %v", err)
	}
	if a := getAsset(t, svc, "char-06/head"); len(a.Versions) != 2 {
		t.Errorf("refused publishes left versions %+v", a.Versions)
	}
}

// A published file can carry meta, a JSON object of at most 4096 bytes
// kept on its row, such as the model roles a flow map paints or a video's
// UI zones; null is none, and meta that is not an object, is larger, or
// holds UI zones that are not zones is refused, publishing nothing.
func TestPublishFileMeta(t *testing.T) {
	svc, _ := newService(t)
	ctx := t.Context()
	dir := t.TempDir()
	glb := writeFile(t, dir, "a.glb", "glTF a")
	png := writeFile(t, dir, "a.png", "\x89PNG\r\n\x1a\nflow")
	v := publish(t, svc, agent, "hero", service.PublishInput{Kind: "model", Files: []service.FileInput{{Path: glb, Role: "model"},
		{Path: png, Role: "flow", Meta: json.RawMessage(`{"models":["model"]}`)}}})
	if len(v.Files) != 2 || string(v.Files[0].Meta) != "{}" || string(v.Files[1].Meta) != `{"models":["model"]}` {
		t.Fatalf("files %+v, want the flow map's meta kept and the model's {}", v.Files)
	}
	// null is no meta, as a field left out
	if v := publish(t, svc, agent, "hero", service.PublishInput{Files: []service.FileInput{{Path: png, Role: "flow", Meta: json.RawMessage(`null`)}}}); string(v.Files[0].Meta) != "{}" {
		t.Errorf("the meta null is kept as %s, want {}", v.Files[0].Meta)
	}
	for _, bad := range []string{`["model"]`, `"model"`, `{`} {
		_, err := svc.Publish(ctx, agent, "", "hero", service.PublishInput{Files: []service.FileInput{{Path: png, Role: "flow", Meta: json.RawMessage(bad)}}})
		if !errors.Is(err, store.ErrInvalid) || !strings.Contains(err.Error(), "file 1: its meta must be a JSON object") {
			t.Errorf("the meta %s: %v, want ErrInvalid naming file 1", bad, err)
		}
	}
	if a := getAsset(t, svc, "hero"); len(a.Versions) != 2 {
		t.Errorf("the refused publishes left versions %+v", a.Versions)
	}

	// a video's UI zones, as its publisher read them; meta over 4096 bytes and a zone whose top is not above its
	// bottom are refused, naming it
	clip := writeFile(t, dir, "clip.mp4", "a video")
	zones := `{"uiZones":[{"name":"caption","top":0.8,"bottom":0.95,"left":0.05,"right":0.95}]}`
	v = publish(t, svc, agent, "clip-01", service.PublishInput{Kind: "video", Files: []service.FileInput{{Path: clip, Role: "video", Meta: json.RawMessage(zones)}}})
	if len(v.Files) != 1 || string(v.Files[0].Meta) != zones {
		t.Errorf("clip-01's files %+v, want its meta %s", v.Files, zones)
	}
	for _, c := range []struct{ why, meta, refusal string }{
		{"meta over 4096 bytes", `{"note": "` + strings.Repeat("x", 4096) + `"}`, "file 1: its meta is 4108 bytes, over 4096"},
		{"a zone upside down", `{"uiZones":[{"name":"caption","top":0.95,"bottom":0.8,"left":0.05,"right":0.95}]}`, "file 1: meta.uiZones[0] (caption)"},
	} {
		_, err := svc.Publish(ctx, agent, "", "clip-01", service.PublishInput{Files: []service.FileInput{{Path: clip, Role: "video", Meta: json.RawMessage(c.meta)}}})
		if !errors.Is(err, store.ErrInvalid) || !strings.Contains(err.Error(), c.refusal) {
			t.Errorf("%s: %v, want a refusal naming %q", c.why, err, c.refusal)
		}
	}
	if a := getAsset(t, svc, "clip-01"); len(a.Versions) != 1 {
		t.Errorf("the refused publishes left clip-01's versions %+v", a.Versions)
	}
}

func TestPublishPathOnlyLocal(t *testing.T) {
	svc, _ := newService(t)
	ctx := t.Context()
	png := writeFile(t, t.TempDir(), "front.png", "png")
	paired := service.Who{Principal: owner.Principal, DeviceID: "paired"}
	_, err := svc.Publish(ctx, paired, "", "char-06", service.PublishInput{Kind: "image", Files: []service.FileInput{{Path: png, Role: "image"}}})
	if !errors.Is(err, service.ErrForbidden) {
		t.Fatalf("a path from a paired device: %v, want ErrForbidden", err)
	}
	if _, err := svc.GetAsset(ctx, "", "char-06"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("the refused publish made char-06: %v", err)
	}
	b, err := svc.Upload(ctx, paired, strings.NewReader("png"), "front.png")
	if err != nil {
		t.Fatal(err)
	}
	if v := publish(t, svc, paired, "char-06", service.PublishInput{Kind: "image", Files: []service.FileInput{{Hash: b.Hash, Role: "image", Name: "front.png"}}}); v.Number != 1 {
		t.Fatalf("a device's publish of an upload: %+v", v)
	}
}

// A publish with a file given as it must not be is refused before any file
// is stored, so no blob is left without a version.
func TestARefusedPublishStoresNoFile(t *testing.T) {
	svc, _ := newService(t)
	ctx := t.Context()
	dir, other := t.TempDir(), t.TempDir()
	glb := writeFile(t, dir, "hero.glb", "glTF refused")
	png := writeFile(t, dir, "front.png", "png refused")
	twin := writeFile(t, other, "hero.glb", "glTF refused, the twin")
	b, err := svc.Upload(ctx, owner, strings.NewReader("uploaded"), "notes.md")
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name  string
		files []service.FileInput
		want  string
	}{
		{"a role Spiffa does not know", []service.FileInput{{Path: glb, Role: "model"}, {Path: png, Role: "Render"}},
			`file 2: role "Render": Spiffa does not know it`},
		{"two files of one role and name", []service.FileInput{{Path: glb, Role: "model"}, {Path: png, Role: "image"}, {Path: twin, Role: "model"}},
			"file 3: another model file is named hero.glb"},
		{"a file by path named as one by hash", []service.FileInput{{Path: png, Role: "reference", Name: "notes.md"}, {Hash: b.Hash, Role: "reference", Name: "notes.md"}},
			"file 2: another reference file is named notes.md"},
		{"a blank name", []service.FileInput{{Path: glb, Role: "model"}, {Hash: b.Hash, Role: "reference", Name: " \t"}},
			"file 2: a file given by its hash needs a name"},
		{"a hash that is not one", []service.FileInput{{Path: glb, Role: "model"}, {Hash: "ABC", Role: "reference", Name: "notes.md"}},
			`file 2: hash "ABC": give a SHA-256 in 64 lowercase hex digits`},
		{"a hash of no stored file", []service.FileInput{{Path: glb, Role: "model"}, {Hash: sha("never uploaded"), Role: "reference", Name: "notes.md"}},
			"file 2: no file " + sha("never uploaded") + " is stored; upload it first"},
	} {
		_, err := svc.Publish(ctx, agent, "", "char-09", service.PublishInput{Kind: "model", Files: c.files})
		if !errors.Is(err, store.ErrInvalid) || err.Error() != c.want {
			t.Errorf("%s: %v, want ErrInvalid %q", c.name, err, c.want)
		}
	}
	for _, data := range []string{"glTF refused", "png refused", "glTF refused, the twin"} {
		err := svc.ServeBlob(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/", nil), sha(data), "")
		if !errors.Is(err, store.ErrNotFound) {
			t.Errorf("a refused publish stored %q: %v", data, err)
		}
	}
	if _, err := svc.GetAsset(ctx, "", "char-09"); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("a refused publish made char-09: %v", err)
	}
}

// A publish that its asset, links or answers refuse is refused before any
// file is read: no blob is left without a version.
func TestAPublishIsCheckedBeforeItsFilesAreStored(t *testing.T) {
	svc, _ := newService(t)
	ctx := t.Context()
	publishImage(t, svc, "char-06", "")
	th := newThread(t, svc, owner, "char-06", "the cap")
	glb := writeFile(t, t.TempDir(), "hero.glb", "glTF checked first")
	files := []service.FileInput{{Path: glb, Role: "model"}}
	for _, c := range []struct {
		name string
		slug string
		in   service.PublishInput
		want string
	}{
		{"a slug that is not one", "Hero 07", service.PublishInput{Kind: "model"},
			`slug "Hero 07": use at most 120 lowercase letters, digits, '.', '_', '-' and '/', each part between slashes starting with a letter or digit`},
		{"a new asset with no kind", "char-07", service.PublishInput{}, "char-07 is a new asset: give its kind"},
		{"a kind Spiffa does not know", "char-07", service.PublishInput{Kind: "sculpture"},
			`kind "sculpture": give one of code, text, image, model, scene, video, audio`},
		{"another kind than the asset's", "char-06", service.PublishInput{Kind: "model"}, "that slug is taken by an image asset"},
		{"a link to no asset", "char-07", service.PublishInput{Kind: "model", Links: []service.PublishLink{{To: "no-such-asset", Type: "uses"}}},
			"no asset no-such-asset"},
		{"a link to no version", "char-07", service.PublishInput{Kind: "model", Links: []service.PublishLink{{To: "char-06", ToVersion: 9, Type: "uses"}}},
			"no v9 of char-06"},
		{"a link of no type", "char-07", service.PublishInput{Kind: "model", Links: []service.PublishLink{{To: "char-06", Type: "likes"}}},
			`link type "likes": give one of made_from, implements, plans, part_of, replaces, uses, reference, related`},
		{"an answer to no thread", "char-06", service.PublishInput{Answers: []string{"ffffffff"}}, "no thread ffffffff"},
		{"an answer to a thread on another asset", "char-07", service.PublishInput{Kind: "model", Answers: []string{th.ID}},
			fmt.Sprintf("thread %s is on char-06, not char-07", th.ID[:8])},
	} {
		c.in.Files = files
		_, err := svc.Publish(ctx, agent, "", c.slug, c.in)
		if err == nil || err.Error() != c.want {
			t.Errorf("%s: %v, want %q", c.name, err, c.want)
		}
		err = svc.ServeBlob(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/", nil), sha("glTF checked first"), "")
		if !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("%s: the refused publish stored its file: %v", c.name, err)
		}
	}
}

// A publish reads its files past the bound of the request that carries it,
// as a big file from a slow disk takes minutes, within a bound of its own:
// a read over it is refused with a message that says so, and nothing is
// stored.
func TestAPublishReadsItsFilesWithinABoundOfItsOwn(t *testing.T) {
	svc, _ := newService(t)
	png := writeFile(t, t.TempDir(), "front.png", "png read after the request's bound")
	in := service.PublishInput{Kind: "image", Files: []service.FileInput{{Path: png, Role: "image"}}}
	request, cancel := context.WithTimeout(t.Context(), time.Nanosecond)
	defer cancel()
	<-request.Done()
	if v, err := svc.Publish(request, agent, "", "char-06", in); err != nil || v.Number != 1 {
		t.Fatalf("a publish whose request's bound ran out: %+v, %v", v, err)
	}

	service.SetIngestTimeout(svc, time.Nanosecond)
	glb := writeFile(t, t.TempDir(), "hero.glb", "glTF read too slowly")
	_, err := svc.Publish(t.Context(), agent, "", "char-07", service.PublishInput{Kind: "model", Files: []service.FileInput{{Path: glb, Role: "model"}}})
	kind, msg := service.Failure(err)
	if want := "reading " + glb + " took too long: a publish reads its files for at most 30 minutes"; kind != service.TimedOut || msg != want {
		t.Errorf("a read over the bound: %v %q, want %v %q", kind, msg, service.TimedOut, want)
	}
	if err := svc.ServeBlob(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/", nil), sha("glTF read too slowly"), ""); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("a read over the bound stored the file: %v", err)
	}
}

// A comment or a draft is refused before any file it attaches by path is
// read: a blank text, or a file named by a hash that is not stored, leaves
// no file stored. A comment that attaches a file by path reads it past the
// bound of its request, as a publish does, within a bound of its own.
func TestACommentReadsItsFilesOnlyOnceItCanBeWritten(t *testing.T) {
	svc, _ := newService(t)
	publishImage(t, svc, "char-06", testenv.Abs("/r/.git"))
	th := newThread(t, svc, owner, "char-06", "The cap")
	notes := writeFile(t, t.TempDir(), "notes.txt", "notes never stored")
	byPath := []service.AttachmentInput{{Path: notes, Role: "attachment"}}
	unstored := []service.AttachmentInput{{Path: notes, Role: "attachment"}, {Hash: sha("never uploaded"), Role: "attachment"}}
	for name, write := range map[string]func() error{
		"a blank thread": func() error {
			_, err := svc.NewThread(t.Context(), owner, "", "char-06", service.NewThreadInput{Body: " \n", Attachments: byPath})
			return err
		},
		"a blank reply": func() error {
			_, err := svc.Reply(t.Context(), owner, th.ID, service.ReplyInput{Body: "", Attachments: byPath})
			return err
		},
		"a thread with a file not stored": func() error {
			_, err := svc.NewThread(t.Context(), owner, "", "char-06", service.NewThreadInput{Body: "x", Attachments: unstored})
			return err
		},
		"a reply with a file not stored": func() error {
			_, err := svc.Reply(t.Context(), owner, th.ID, service.ReplyInput{Body: "x", Attachments: unstored})
			return err
		},
		"a draft with a file not stored": func() error {
			_, err := svc.PutDraft(t.Context(), owner, "", "general:char-06", service.DraftInput{Asset: "char-06", Body: "x", Attachments: unstored})
			return err
		},
	} {
		if err := write(); !errors.Is(err, store.ErrInvalid) {
			t.Errorf("%s: %v, want ErrInvalid", name, err)
		}
		if err := svc.ServeBlob(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/", nil), sha("notes never stored"), ""); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("%s stored the file it attaches: %v", name, err)
		}
	}
	_, err := svc.Reply(t.Context(), owner, th.ID, service.ReplyInput{Body: "x", Attachments: unstored})
	if want := "attachment 2: no file " + sha("never uploaded") + " is stored; upload it first"; err == nil || err.Error() != want {
		t.Errorf("a reply with a file not stored: %v, want %q", err, want)
	}

	request, cancel := context.WithTimeout(t.Context(), time.Nanosecond)
	defer cancel()
	<-request.Done()
	png := writeFile(t, t.TempDir(), "detail.png", "png read after the request's bound")
	if _, err := svc.NewThread(request, owner, "", "char-06", service.NewThreadInput{Body: "the detail", Attachments: []service.AttachmentInput{{Path: png}}}); err != nil {
		t.Errorf("a thread whose request's bound ran out: %v", err)
	}
	if _, err := svc.Reply(request, owner, th.ID, service.ReplyInput{Body: "the detail", Attachments: []service.AttachmentInput{{Path: png}}}); err != nil {
		t.Errorf("a reply whose request's bound ran out: %v", err)
	}
	service.SetIngestTimeout(svc, time.Nanosecond)
	_, err = svc.Reply(t.Context(), owner, th.ID, service.ReplyInput{Body: "x", Attachments: byPath})
	kind, msg := service.Failure(err)
	if want := "reading " + notes + " took too long: a comment reads its files for at most 30 minutes"; kind != service.TimedOut || msg != want {
		t.Errorf("a read over the bound: %v %q, want %v %q", kind, msg, service.TimedOut, want)
	}
}

func TestAnswersMarksThreadsAnswered(t *testing.T) {
	svc, _ := newService(t)
	ctx := t.Context()
	png := writeFile(t, t.TempDir(), "image.png", "png")
	files := []service.FileInput{{Path: png, Role: "image"}}
	publishImage(t, svc, "char-06", testenv.Abs("/r/.git"))
	publishImage(t, svc, "char-07", testenv.Abs("/r/.git"))
	yellow := newThread(t, svc, owner, "char-06", "The cap is too yellow")
	hands := newThread(t, svc, owner, "char-06", "The hands are too big")
	reply(t, svc, agent, hands.ID, "Smaller in the next one")
	nice := newThread(t, svc, owner, "char-06", "Nice ears")
	if _, err := svc.SetResolved(ctx, owner, nice.ID, service.ResolveInput{Resolved: new(true)}); err != nil {
		t.Fatal(err)
	}
	elsewhere := newThread(t, svc, owner, "char-07", "Wrong colour")
	if a := getAsset(t, svc, "char-06"); a.Awaiting != 1 {
		t.Fatalf("awaiting before the answer: %d, want 1", a.Awaiting)
	}

	for _, c := range []struct {
		name    string
		answers []string
		draft   bool
		want    error
	}{
		{"a draft", []string{yellow.ID}, true, store.ErrInvalid},
		{"a thread on another asset", []string{yellow.ID, elsewhere.ID}, false, store.ErrInvalid},
		{"an unknown thread", []string{yellow.ID, "ffffffff"}, false, store.ErrNotFound},
	} {
		if _, err := svc.Publish(ctx, agent, "", "char-06", service.PublishInput{Files: files, Draft: c.draft, Answers: c.answers}); !errors.Is(err, c.want) {
			t.Errorf("answers of %s: %v, want %v", c.name, err, c.want)
		}
	}

	v := publish(t, svc, agent, "char-06", service.PublishInput{Files: files, Answers: []string{yellow.ID, hands.ID[:8], nice.ID}})
	if v.Number != 2 {
		t.Fatalf("refused publishes took numbers: %+v", v)
	}
	threads := threadsOf(t, svc, "char-06")
	if got := commentBodies(threads[0]); !slices.Equal(got, []string{"You: The cap is too yellow", "Claude Code: Answered in v2"}) || threads[0].AwaitingAgent || threads[0].Status != "open" {
		t.Errorf("the answered thread: %v, awaiting %v, %s", got, threads[0].AwaitingAgent, threads[0].Status)
	}
	if got := commentBodies(threads[1]); len(got) != 2 {
		t.Errorf("a thread the agent had answered got %v", got)
	}
	if got := commentBodies(threads[2]); len(got) != 1 || threads[2].Status != "resolved" {
		t.Errorf("a resolved thread got %v and is %s", got, threads[2].Status)
	}
	if a := getAsset(t, svc, "char-06"); a.Awaiting != 0 {
		t.Errorf("awaiting after the answer: %d, want 0", a.Awaiting)
	}
}

func TestInboxBriefIsEmptyWhenNothingAwaits(t *testing.T) {
	svc, _ := newService(t)
	ctx := t.Context()
	inbox := func() (api.Inbox, string) {
		t.Helper()
		in, err := svc.Inbox(ctx, agent, "", "s1")
		if err != nil {
			t.Fatal(err)
		}
		return in, service.Brief(in)
	}
	if in, brief := inbox(); len(in.Awaiting) != 0 || in.NewSince != 0 || brief != "" {
		t.Fatalf("an empty inbox: %+v, brief %q", in, brief)
	}
	publishImage(t, svc, "char-06", testenv.Abs("/r/.git"))
	th := newThread(t, svc, owner, "char-06", "Too yellow")
	if _, brief := inbox(); brief != "Spiffa: 1 thread awaits an agent's answer (1 new for this session).\n- char-06: 1 thread (1 new)" {
		t.Fatalf("brief with one thread:\n%s", brief)
	}
	reply(t, svc, agent, th.ID, "Fixed")
	if in, brief := inbox(); len(in.Awaiting) != 0 || brief != "" {
		t.Fatalf("after the answer: %+v, brief %q", in, brief)
	}

	for i := range 12 {
		slug := fmt.Sprintf("prop-%02d", i)
		publishImage(t, svc, slug, testenv.Abs("/r/.git"))
		newThread(t, svc, owner, slug, "fix")
	}
	_, brief := inbox()
	lines := strings.Split(brief, "\n")
	if len(lines) != 10 || lines[0] != "Spiffa: 12 threads await an agent's answer (12 new for this session)." || lines[9] != "- and 4 more assets" {
		t.Fatalf("brief with 12 assets:\n%s", brief)
	}
}

func TestInboxFiltersByProject(t *testing.T) {
	svc, _ := newService(t)
	ctx := t.Context()
	publishImage(t, svc, "char-06", testenv.Abs("/game/.git"))
	publishImage(t, svc, "plan", testenv.Abs("/tools/.git"))
	newThread(t, svc, owner, "char-06", "one")
	newThread(t, svc, owner, "char-06", "two")
	newThread(t, svc, owner, "plan", "three")
	inbox := func(who service.Who, project, session string) api.Inbox {
		t.Helper()
		in, err := svc.Inbox(ctx, who, project, session)
		if err != nil {
			t.Fatal(err)
		}
		return in
	}

	want := api.Inbox{Awaiting: []api.InboxAsset{{Asset: "char-06", Threads: 2, New: 2}}, NewSince: 2}
	if in := inbox(agent, testenv.Abs("/game/.git"), "s1"); !equalInbox(in, want) {
		t.Fatalf("game's inbox = %+v, want %+v", in, want)
	}
	// Looking moved this session's cursor: nothing is new now, though it still awaits.
	want = api.Inbox{Awaiting: []api.InboxAsset{{Asset: "char-06", Threads: 2}}}
	if in := inbox(agent, testenv.Abs("/game/.git"), "s1"); !equalInbox(in, want) {
		t.Fatalf("looking again = %+v, want %+v", in, want)
	}
	newThread(t, svc, owner, "char-06", "four")
	if _, err := svc.AddVerdict(ctx, owner, "", "char-06", 1, service.VerdictInput{Value: "changes_requested", Body: "redo"}); err != nil {
		t.Fatal(err)
	}
	want = api.Inbox{Awaiting: []api.InboxAsset{{Asset: "char-06", Threads: 3, Verdicts: 1, New: 2}}, NewSince: 2}
	if in := inbox(agent, testenv.Abs("/game/.git"), "s1"); !equalInbox(in, want) {
		t.Fatalf("after a thread and a verdict = %+v, want %+v", in, want)
	}
	// Another session, and another agent's, have cursors of their own.
	for _, who := range []service.Who{agent, codex} {
		want = api.Inbox{Awaiting: []api.InboxAsset{{Asset: "char-06", Threads: 3, Verdicts: 1, New: 4}}, NewSince: 4}
		if in := inbox(who, testenv.Abs("/game/.git"), "s2"); !equalInbox(in, want) {
			t.Errorf("%s's session s2 = %+v, want %+v", who.Principal.ID, in, want)
		}
	}
	if in := inbox(agent, "", "s3"); len(in.Awaiting) != 2 || in.Awaiting[0].Asset != "char-06" || in.Awaiting[1].Asset != "plan" {
		t.Errorf("every project's inbox = %+v", in)
	}
}

func equalInbox(a, b api.Inbox) bool {
	return a.NewSince == b.NewSince && slices.Equal(a.Awaiting, b.Awaiting)
}

func TestWhoMayChangeWhat(t *testing.T) {
	svc, _ := newService(t)
	ctx := t.Context()
	publishImage(t, svc, "char-06", testenv.Abs("/r/.git"))
	byAgent := newThread(t, svc, agent, "char-06", "Is the cap right?")
	answer := reply(t, svc, owner, byAgent.ID, "Yes")
	byOwner := newThread(t, svc, owner, "char-06", "Too yellow")
	agentReply := reply(t, svc, agent, byOwner.ID, "Fixed")

	// what only the owner may do is refused as "only the owner can <action>"
	ownerOnly := map[string]error{}
	_, ownerOnly["an agent's verdict"] = svc.AddVerdict(ctx, agent, "", "char-06", 1, service.VerdictInput{Value: "approved"})
	_, ownerOnly["an agent's pick"] = svc.AddPick(ctx, agent, "", "char-06", 1, service.PickInput{File: 1})
	_, ownerOnly["an agent's drafts"] = svc.Drafts(ctx, agent, "", "char-06")
	_, ownerOnly["an agent's draft"] = svc.PutDraft(ctx, agent, "", "general:char-06", service.DraftInput{Asset: "char-06", Body: "x"})
	ownerOnly["an agent deleting a draft"] = svc.DeleteDraft(ctx, agent, "general:char-06", "")
	_, ownerOnly["an agent's upload"] = svc.Upload(ctx, agent, strings.NewReader("x"), "x.txt")
	_, ownerOnly["an agent deciding a request"] = svc.Allow(ctx, agent, "nope")
	_, ownerOnly["an agent editing the owner's comment"] = svc.EditComment(ctx, agent, answer.ID, service.EditCommentInput{Body: "No"})
	ownerOnly["an agent deleting the owner's comment"] = svc.DeleteComment(ctx, agent, answer.ID)
	_, ownerOnly["another agent editing a reply"] = svc.EditComment(ctx, codex, agentReply.ID, service.EditCommentInput{Body: "x"})
	for name, err := range ownerOnly {
		if !errors.Is(err, service.ErrForbidden) || !strings.HasPrefix(err.Error(), "only the owner can ") {
			t.Errorf("%s: %v, want ErrForbidden \"only the owner can …\"", name, err)
		}
	}
	forbidden := map[string]error{}
	forbidden["another agent deleting a thread"] = svc.DeleteThread(ctx, codex, byAgent.ID)
	forbidden["an agent deleting the owner's thread"] = svc.DeleteThread(ctx, agent, byOwner.ID)
	for name, err := range forbidden {
		if !errors.Is(err, service.ErrForbidden) || !strings.HasPrefix(err.Error(), "only the owner") {
			t.Errorf("%s: %v, want ErrForbidden from the owner's rules", name, err)
		}
	}

	if c, err := svc.EditComment(ctx, agent, agentReply.ID, service.EditCommentInput{Body: "Fixed in v2"}); err != nil || c.Body != "Fixed in v2" || c.Edited == "" {
		t.Errorf("an agent editing its own reply = %+v, %v", c, err)
	}
	if _, err := svc.EditComment(ctx, owner, agentReply.ID, service.EditCommentInput{Body: "Fixed in v2, checked"}); err != nil {
		t.Errorf("the owner editing an agent's reply: %v", err)
	}
	if err := svc.DeleteComment(ctx, owner, agentReply.ID); err != nil {
		t.Errorf("the owner deleting an agent's reply: %v", err)
	}
	if err := svc.DeleteThread(ctx, owner, byAgent.ID); err != nil {
		t.Errorf("the owner deleting an agent's thread with the owner's answer: %v", err)
	}
	if got := threadsOf(t, svc, "char-06"); len(got) != 1 || len(got[0].Comments) != 1 {
		t.Errorf("threads left: %+v", got)
	}
}

// An agent deletes its own comment only while nobody else has commented
// after it in the thread, and its own thread only while every comment in it
// is its own, so it never takes the owner's feedback with it.
func TestAgentsDeleteOnlyWhatHoldsNoOneElsesComments(t *testing.T) {
	svc, st := newService(t)
	ctx := t.Context()
	publishImage(t, svc, "char-06", "")
	const ownersThread = "only the owner can delete a thread with the owner's comments"
	const othersThread = "only the owner can delete a thread with another author's comments"
	const ownersAfter = "only the owner can delete a comment with the owner's comments after it"
	refused := func(what string, err error, want string) {
		t.Helper()
		if !errors.Is(err, service.ErrForbidden) || err.Error() != want {
			t.Errorf("%s: %v, want ErrForbidden %q", what, err, want)
		}
	}

	asked := newThread(t, svc, agent, "char-06", "Is the cap right?")
	reply(t, svc, owner, asked.ID, "No, too yellow: match the concept")
	refused("an agent deleting its thread the owner answered", svc.DeleteThread(ctx, agent, asked.ID), ownersThread)
	refused("an agent deleting the first comment of a thread the owner answered", svc.DeleteComment(ctx, agent, asked.Comments[0].ID), ownersThread)
	withCodex := newThread(t, svc, agent, "char-06", "Which hat?")
	reply(t, svc, codex, withCodex.ID, "The red one")
	refused("an agent deleting its thread another agent answered", svc.DeleteThread(ctx, agent, withCodex.ID), othersThread)

	ownThread := newThread(t, svc, owner, "char-06", "Too big")
	fixed := reply(t, svc, agent, ownThread.ID, "Fixed")
	reply(t, svc, owner, ownThread.ID, "Not yet")
	later := reply(t, svc, agent, ownThread.ID, "Now it is")
	refused("an agent deleting its reply the owner answered", svc.DeleteComment(ctx, agent, fixed.ID), ownersAfter)
	if err := svc.DeleteComment(ctx, agent, later.ID); err != nil {
		t.Errorf("an agent deleting its newest reply: %v", err)
	}

	alone := newThread(t, svc, agent, "char-06", "A note to self")
	reply(t, svc, agent, alone.ID, "and another")
	if err := svc.DeleteThread(ctx, agent, alone.ID); err != nil {
		t.Errorf("an agent deleting its thread of its own comments: %v", err)
	}
	aloneToo := newThread(t, svc, agent, "char-06", "Another note")
	if err := svc.DeleteComment(ctx, agent, aloneToo.Comments[0].ID); err != nil {
		t.Errorf("an agent deleting the first comment of its thread of its own comments: %v", err)
	}
	if err := svc.DeleteThread(ctx, owner, asked.ID); err != nil {
		t.Errorf("the owner deleting an agent's thread: %v", err)
	}
	var bodies [][]string
	for _, th := range threadsOf(t, svc, "char-06") {
		bodies = append(bodies, commentBodies(th))
	}
	want := [][]string{{"Claude Code: Which hat?", "Codex: The red one"}, {"You: Too big", "Claude Code: Fixed", "You: Not yet"}}
	if !slices.EqualFunc(bodies, want, slices.Equal) {
		t.Errorf("threads left: %q, want %q", bodies, want)
	}

	// the owner's answer that lands while the delete waits for the writer
	// counts: the check is in the delete's own write
	late := newThread(t, svc, agent, "char-06", "Is the brim right?")
	holding, release := make(chan struct{}), make(chan struct{})
	held := make(chan error, 1)
	go func() {
		held <- st.Write(ctx, func(tx *store.Tx) error {
			close(holding)
			<-release
			_, err := tx.Reply(store.NewReply{ThreadID: late.ID, AuthorID: store.OwnerID, Body: "No"})
			return err
		})
	}()
	<-holding
	deleted := make(chan error, 1)
	go func() { deleted <- svc.DeleteThread(ctx, agent, late.ID) }()
	waitingToWrite(t, "github.com/spiffa/spiffa/internal/service.(*Service).DeleteThread", 1)
	close(release)
	if err := <-held; err != nil {
		t.Fatal(err)
	}
	refused("an agent deleting its thread the owner answered while it waited", <-deleted, ownersThread)
}

// Two promotes of one draft that overlap, each having read it as a draft
// before either wrote, publish it once: only the promote that promoted it
// records version.published. Both answer the promoted
// version as it is now: with v3 published after the draft v2, v4, never
// the draft's old number, which is v3's.
func TestOverlappingPromotesPublishOnce(t *testing.T) {
	svc, st := newService(t)
	ctx := t.Context()
	publishImage(t, svc, "char-06", "")
	d := publish(t, svc, agent, "char-06", service.PublishInput{Draft: true,
		Files: []service.FileInput{{Path: writeFile(t, t.TempDir(), "image.png", "a draft"), Role: "image"}}})
	v3 := publish(t, svc, agent, "char-06", service.PublishInput{
		Files: []service.FileInput{{Path: writeFile(t, t.TempDir(), "image.png", "v3"), Role: "image"}}})
	if d.Number != 2 || v3.Number != 3 {
		t.Fatalf("published the draft as v%d and the next as v%d, want v2 and v3", d.Number, v3.Number)
	}
	last, err := st.LastEventID(ctx)
	if err != nil {
		t.Fatal(err)
	}
	// a write holds the writer until both promotes wait for it
	holding, release := make(chan struct{}), make(chan struct{})
	held := make(chan error, 1)
	go func() {
		held <- st.Write(ctx, func(*store.Tx) error { close(holding); <-release; return nil })
	}()
	<-holding
	type answer struct {
		v   api.VersionBrief
		err error
	}
	promoted := make(chan answer, 2)
	for _, who := range []service.Who{agent, codex} {
		go func() {
			v, err := svc.Promote(ctx, who, "", "char-06", d.Number)
			promoted <- answer{v, err}
		}()
	}
	waitingToWrite(t, "github.com/spiffa/spiffa/internal/service.(*Service).Promote", 2)
	close(release)
	if err := <-held; err != nil {
		t.Fatal(err)
	}
	for range 2 {
		a := <-promoted
		if a.err != nil {
			t.Fatal(a.err)
		}
		if a.v.Number != 4 || a.v.Draft {
			t.Errorf("a promote answered v%d (draft %v), want the draft promoted to v4", a.v.Number, a.v.Draft)
		}
	}
	events, err := svc.Events(ctx, "", last, "char-06")
	if err != nil {
		t.Fatal(err)
	}
	var published int
	for _, e := range events {
		if e.Type == "version.published" {
			published++
		}
	}
	if published != 1 {
		t.Errorf("%d version.published events after two promotes, want 1: %+v", published, events)
	}
}

// addWithdrawn adds the asset's next version as a withdrawn one, as only
// the import wrote them.
func addWithdrawn(t *testing.T, st *store.Store, slug string) store.Version {
	t.Helper()
	var v store.Version
	err := st.Write(t.Context(), func(tx *store.Tx) error {
		a, err := tx.AssetBySlug("", slug)
		if err != nil {
			return err
		}
		v, err = tx.AddVersion(store.Version{AssetID: a.ID, AuthorID: "claude-code", Withdrawn: store.Now()})
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return v
}

// A withdrawn version is never the latest and supersedes nothing: the
// version before it stays the latest, in review, and a thread on the
// latest lands on it. The asset still lists the withdrawn one, marked.
func TestWithdrawnNeverLatest(t *testing.T) {
	svc, st := newService(t)
	ctx := t.Context()
	publishImage(t, svc, "char-06", "")
	addWithdrawn(t, st, "char-06")

	list, err := svc.ListAssets(ctx, service.AssetQuery{})
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || list[0].Latest == nil || list[0].Latest.Number != 1 || list[0].Status != "in_review" || list[0].Latest.Status != "in_review" {
		t.Errorf("the asset list = %+v, want v1 latest, in review", list)
	}
	a := getAsset(t, svc, "char-06")
	if len(a.Versions) != 2 || !a.Versions[0].Withdrawn || a.Versions[0].Number != 2 || a.Versions[1].Withdrawn || a.Versions[1].Status != "in_review" {
		t.Errorf("char-06's versions = %+v, want v2 withdrawn and v1 in review, not superseded", a.Versions)
	}
	if a.Latest == nil || a.Latest.Number != 1 {
		t.Errorf("char-06's latest = %+v, want v1", a.Latest)
	}
	if th := newThread(t, svc, owner, "char-06", "the cap"); th.Version != 1 {
		t.Errorf("a thread on the latest landed on v%d, want v1", th.Version)
	}
}

// Without a version that counts, a thread on the latest goes on the newest
// version that is not withdrawn, a draft too, as spiffa version ASSET picks
// it, and on the newest only when every version is withdrawn.
func TestThreadOnLatestSkipsWithdrawn(t *testing.T) {
	svc, st := newService(t)
	png := writeFile(t, t.TempDir(), "image.png", "png of char-06")
	publish(t, svc, agent, "char-06", service.PublishInput{Kind: "image", Draft: true, Files: []service.FileInput{{Path: png, Role: "image"}}})
	addWithdrawn(t, st, "char-06")
	if th := newThread(t, svc, owner, "char-06", "the cap"); th.Version != 1 {
		t.Errorf("with a draft v1 and a withdrawn v2, a thread on the latest landed on v%d, want the draft v1", th.Version)
	}

	err := st.Write(t.Context(), func(tx *store.Tx) error {
		a, err := tx.CreateAsset(store.Asset{Slug: "char-07", Kind: "image", Name: "Hero 07"})
		for range 2 {
			if err == nil {
				_, err = tx.AddVersion(store.Version{AssetID: a.ID, Withdrawn: store.Now()})
			}
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if th := newThread(t, svc, owner, "char-07", "the brim"); th.Version != 2 {
		t.Errorf("with only withdrawn versions, a thread on the latest landed on v%d, want the newest, v2", th.Version)
	}
}

// The approved version is the newest approved one that is not withdrawn,
// though a withdrawn version may keep its verdicts.
func TestApprovedSkipsWithdrawn(t *testing.T) {
	svc, st := newService(t)
	ctx := t.Context()
	publishImage(t, svc, "char-06", "")
	addWithdrawn(t, st, "char-06")
	for _, n := range []int{1, 2} {
		if _, err := svc.AddVerdict(ctx, owner, "", "char-06", n, service.VerdictInput{Value: "approved"}); err != nil {
			t.Fatalf("approving v%d: %v", n, err)
		}
	}
	a := getAsset(t, svc, "char-06")
	if a.Approved == nil || *a.Approved != 1 {
		t.Errorf("char-06's approved version = %v, want v1", a.Approved)
	}
	if a.Versions[0].Status != "approved" || !a.Versions[0].Withdrawn {
		t.Errorf("the withdrawn v2 = %+v, want it approved and withdrawn", a.Versions[0])
	}
}

// waitingToWrite waits until n goroutines of the function fn wait for the
// store's writer.
func waitingToWrite(t *testing.T, fn string, n int) {
	t.Helper()
	buf := make([]byte, 1<<20)
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(time.Millisecond) {
		var waiting int
		for _, g := range strings.Split(string(buf[:runtime.Stack(buf, true)]), "\n\n") {
			if strings.Contains(g, fn+"(") && strings.Contains(g, "github.com/spiffa/spiffa/internal/store.(*Store).Write(") {
				waiting++
			}
		}
		if waiting >= n {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("%d of %d %s calls waited for the writer within 5 seconds", waiting, n, fn)
		}
	}
}
