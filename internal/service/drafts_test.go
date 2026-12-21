package service_test

import (
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/spiffa/spiffa/internal/api"
	"github.com/spiffa/spiffa/internal/gittest"
	"github.com/spiffa/spiffa/internal/service"
	"github.com/spiffa/spiffa/internal/store"
)

// A note's draft key is the page's: every case of the shared fixture, which
// the page's noteDraftKey and noteDraftOf are tested against too, so the
// draft NewThread removes is the one the page kept the note under, and the
// clientId PutDraft reads from a key (noteClientID) is the one the page's
// Send goes with; a key that is no note's names none.
func TestNoteDraftKeysAreThePages(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "testdata", "drafts", "note-keys.json"))
	if err != nil {
		t.Fatal(err)
	}
	var fixture struct {
		Cases []struct {
			Asset    string `json:"asset"`
			Version  int    `json:"version"`
			Kind     string `json:"kind"`
			ClientID string `json:"clientId"`
			Key      string `json:"key"`
		} `json:"cases"`
		Others []string `json:"others"`
	}
	if err := json.Unmarshal(raw, &fixture); err != nil {
		t.Fatal(err)
	}
	kinds := map[string]bool{}
	for _, c := range fixture.Cases {
		kinds[c.Kind] = true
		if got := service.NoteDraftKey(c.Asset, c.Version, c.Kind, c.ClientID); got != c.Key {
			t.Errorf("NoteDraftKey(%s, %d, %s, %s) = %s, want %s", c.Asset, c.Version, c.Kind, c.ClientID, got, c.Key)
		}
		if got := service.NoteClientID(c.Key); got != c.ClientID {
			t.Errorf("NoteClientID(%s) = %q, want %s", c.Key, got, c.ClientID)
		}
	}
	if len(kinds) != 7 {
		t.Errorf("note-keys.json has cases of %d kinds, want pin, span, area, rectangle, screenshot, adjust and text", len(kinds))
	}
	if len(fixture.Others) == 0 {
		t.Error("note-keys.json has no keys that are no note's")
	}
	for _, key := range fixture.Others {
		if got := service.NoteClientID(key); got != "" {
			t.Errorf("NoteClientID(%s) = %q, want none: it is no note's key", key, got)
		}
	}
}

// A note's Send removes the owner's draft of that note in the write that
// makes its thread, so a page that leaves right after Send, before its own
// delete lands, leaves no draft behind: a model's pin, Screenshot and
// Adjust, a scene's pin, span, area, Adjust and Screenshot, a picture's pin,
// rectangle and Screenshot, and a text's passage, each under its key
// (new:<handle>:<slug>/<n>:<kind>:<clientId>, '-' for no project). A save of
// that draft that lands after that write (the page's unanswered mark, sent
// 500 ms after Send) is dropped, and takes away a draft still under its key,
// so no order of the two requests brings a sent note's draft back; a Send
// sent again finds the thread the first made. The draft of another clientId
// stays, and so does a draft of another principal's under the same key, or
// under the key of a thread that principal makes, which the owner's saves
// keep: a draft goes only with its author's thread.
func TestSendRemovesTheNotesDraft(t *testing.T) {
	// a pin's mesh hash is read from its model's stats, which need the queue
	// of derived files; it is not run, so the stats stay pending and each pin
	// is written without one
	d := newDeriving(t, "20971520")
	svc, st := d.svc, d.st
	publish(t, svc, agent, "hero", service.PublishInput{Kind: "model", Files: []service.FileInput{{Path: writeFile(t, t.TempDir(), "hero.glb", "glTF hero"), Role: "model"}}})
	publish(t, svc, agent, "scene-yard-t", service.PublishInput{Kind: "scene", Files: []service.FileInput{{Path: sceneFile(t, t.TempDir(), "yard-t.json", 0), Role: "scene:7"}}})
	publish(t, svc, agent, "sheet", service.PublishInput{Kind: "image", Files: []service.FileInput{{Path: pngFile(t, t.TempDir(), "sheet.png", 64, 32), Role: "image"}}})
	publish(t, svc, agent, "plan", service.PublishInput{Kind: "text", Files: []service.FileInput{{Path: writeFile(t, t.TempDir(), "plan.md", "# Plan\n\nKalle ajoi SM:ssä.\n"), Role: "text"}}})
	screenshot := `{"kind": "model", ` + testCamera + `, "view": {"role": "model", "size": [1400, 900]}, "screenshot": {"image": [1400, 900], "panels": [` +
		`{"label": "A · v1", "asset": "hero", "version": 1, "role": "model", "profile": "three"}]}}`
	adjust := `{"kind": "model", ` + testCamera + `, ` + testView + `, "adjust": ` + adjustWith(nil) + `}`
	const (
		sceneSpan = `{"kind": "scene", "shape": "span", "span": {"from": 20, "to": 60, "side": "left"}, ` + mapCamera + `, "view": {"role": "scene:7", "mode": "map"}}`
		sceneArea = `{"kind": "scene", "shape": "area", "area": [[5, 0], [15, 0], [15, 10], [5, 10]], ` + mapCamera + `, "view": {"role": "scene:7", "mode": "map"}}`
		imageView = `"view": {"rect": [0, 0, 1, 1], "channel": "rgb", "tile": false}`
		imagePin  = `{"kind": "image", "name": "sheet.png", "point": [0.5, 0.25], ` + imageView + `}`
		imageRect = `{"kind": "image", "name": "sheet.png", "rect": [0.1, 0.2, 0.3, 0.4], ` + imageView + `}`
		imageShot = `{"kind": "image", "name": "sheet.png", "screenshot": {"image": [1400, 700], "panels": [` +
			`{"label": "A", "asset": "sheet", "version": 1, "role": "image", "name": "sheet.png", "rect": [0, 0, 1, 1]}]}, ` + imageView + `}`
		passage     = `{"kind": "text", "name": "plan.md", "start": 8, "end": 25, "quote": "Kalle ajoi SM:ssä"}`
		sceneAdjust = `{"kind": "scene", "shape": "adjust", "point": [10, 0, 4], "target": {"kind": "barn", "id": "barn-3"}, ` +
			`"path": {"along": 54, "side": "left", "fromEdge": 8}, "adjust": {"id": "barn-3", "move": [-2, 0, 0], "yaw": -30}, ` + mapCamera + `}`
	)
	// draftsOn are the keys of the owner's drafts on the asset with that slug now
	draftsOn := func(slug string) []string {
		drafts, err := svc.Drafts(t.Context(), owner, "", slug)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, d := range drafts {
			out = append(out, d.Key)
		}
		return out
	}
	for _, note := range []struct{ what, slug, kind, anchor, sent, other, agents string }{
		{"a pin", "hero", "pin", pinOn("figure/head"), "a1", "a2", "a3"},
		{"a Screenshot", "hero", "screenshot", screenshot, "b1", "b2", "b3"},
		{"an Adjust", "hero", "adjust", adjust, "c1", "c2", "c3"},
		{"a scene's pin", "scene-yard-t", "pin", scenePoint, "d1", "d2", "d3"},
		{"a scene's span", "scene-yard-t", "span", sceneSpan, "e1", "e2", "e3"},
		{"a scene's area", "scene-yard-t", "area", sceneArea, "f1", "f2", "f3"},
		{"a scene's Adjust", "scene-yard-t", "adjust", sceneAdjust, "a4", "a5", "a6"},
		{"a scene's Screenshot", "scene-yard-t", "screenshot", sceneShot, "b4", "b5", "b6"},
		{"a picture's pin", "sheet", "pin", imagePin, "c4", "c5", "c6"},
		{"a picture's rectangle", "sheet", "rectangle", imageRect, "d4", "d5", "d6"},
		{"a picture's Screenshot", "sheet", "screenshot", imageShot, "e4", "e5", "e6"},
		{"a passage", "plan", "text", passage, "f4", "f5", "f6"},
	} {
		key := func(clientID string) string { return "new:-:" + note.slug + "/1:" + note.kind + ":" + clientID }
		keys := func() []string { return draftsOn(note.slug) }
		draft := service.DraftInput{Asset: note.slug, Version: 1, Anchor: json.RawMessage(note.anchor), Body: "half a note"}
		for _, clientID := range []string{note.sent, note.other, note.agents} {
			if _, err := svc.PutDraft(t.Context(), owner, "", key(clientID), draft); err != nil {
				t.Fatal(err)
			}
		}
		// the same key as the owner's, held by an agent's principal: Spiffa keeps drafts for the owner alone, so the
		// store holds it here directly
		err := st.Write(t.Context(), func(tx *store.Tx) error {
			return tx.PutDraft(agent.Principal.ID, store.Draft{Key: key(note.sent), Body: "the agent's"})
		})
		if err != nil {
			t.Fatal(err)
		}

		send := service.NewThreadInput{Version: 1, Anchor: json.RawMessage(note.anchor), Body: note.what, ClientID: note.sent}
		first, err := svc.NewThread(t.Context(), owner, "", note.slug, send)
		if err != nil {
			t.Fatal(err)
		}
		if got := keys(); slices.Contains(got, key(note.sent)) || !slices.Contains(got, key(note.other)) {
			t.Errorf("%s's Send: the owner's drafts %q, want %s gone and %s kept", note.what, got, key(note.sent), key(note.other))
		}
		agents, err := st.Drafts(t.Context(), agent.Principal.ID, "")
		if err != nil {
			t.Fatal(err)
		}
		if len(agents) != 1 || agents[0].Key != key(note.sent) {
			t.Errorf("%s's Send: the agent's drafts %+v, want its own %s kept", note.what, agents, key(note.sent))
		}
		if err := st.Write(t.Context(), func(tx *store.Tx) error { return tx.DeleteDraft(agent.Principal.ID, key(note.sent), "") }); err != nil {
			t.Fatal(err)
		}

		// the page's save of the draft lands after the write that made the thread: it is dropped
		if _, err := svc.PutDraft(t.Context(), owner, "", key(note.sent), draft); err != nil {
			t.Fatal(err)
		}
		if got := keys(); slices.Contains(got, key(note.sent)) {
			t.Errorf("%s: a save of its draft after its Send: the owner's drafts %q, want %s gone", note.what, got, key(note.sent))
		}
		// and a draft still under that key, as one kept before such saves were dropped, goes with the next save
		err = st.Write(t.Context(), func(tx *store.Tx) error {
			return tx.PutDraft(owner.Principal.ID, store.Draft{Key: key(note.sent), Body: "kept"})
		})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := svc.PutDraft(t.Context(), owner, "", key(note.sent), draft); err != nil {
			t.Fatal(err)
		}
		if got := keys(); slices.Contains(got, key(note.sent)) {
			t.Errorf("%s: a save of its draft after its Send, with a draft still under its key: the owner's drafts %q, want %s gone", note.what, got, key(note.sent))
		}

		// its Send goes again
		again, err := svc.NewThread(t.Context(), owner, "", note.slug, send)
		if err != nil {
			t.Fatal(err)
		}
		if got := keys(); again.ID != first.ID || slices.Contains(got, key(note.sent)) {
			t.Errorf("%s's Send again: thread %s (first %s), the owner's drafts %q; want the same thread and %s gone", note.what, again.ID, first.ID, got, key(note.sent))
		}

		// a thread an agent makes with a clientId of the owner's draft leaves that draft
		agentSend := send
		agentSend.ClientID = note.agents
		if _, err := svc.NewThread(t.Context(), agent, "", note.slug, agentSend); err != nil {
			t.Fatal(err)
		}
		if got := keys(); !slices.Contains(got, key(note.agents)) {
			t.Errorf("an agent's thread with the clientId of the owner's draft of %s: the owner's drafts %q, want %s kept", note.what, got, key(note.agents))
		}
		// and the owner's saves of that draft are kept
		changed := draft
		changed.Body = "the rest of the note"
		if _, err := svc.PutDraft(t.Context(), owner, "", key(note.agents), changed); err != nil {
			t.Fatal(err)
		}
		drafts, err := svc.Drafts(t.Context(), owner, "", note.slug)
		if err != nil {
			t.Fatal(err)
		}
		if i := slices.IndexFunc(drafts, func(d api.Draft) bool { return d.Key == key(note.agents) }); i < 0 || drafts[i].Body != changed.Body {
			t.Errorf("the owner's save of the draft of %s whose clientId an agent's thread has: the owner's drafts %+v, want %s saved", note.what, drafts, key(note.agents))
		}
	}
	for slug, want := range map[string]int{"hero": 6, "scene-yard-t": 10} {
		if n := len(threadsOf(t, svc, slug)); n != want {
			t.Errorf("%d threads on %s, want %d: the owner's and the agent's of each kind", n, slug, want)
		}
	}
}

// Two projects' assets of the same slug never share a draft (ui-spec.md
// section 12): their keys name the asset by its project,
// general:<handle>:<slug>/<n> and new:<handle>:<slug>/<n>:<kind>:<clientId>,
// so a save on one leaves the other's draft as it was, and each project's
// asset lists its own, with the handle of its project. A note's Send in one
// project removes that project's note draft alone, under the key the page
// kept it under.
func TestSameSlugInTwoProjectsKeepsTwoDrafts(t *testing.T) {
	svc, st := newService(t)
	one, two := gittest.New(t), gittest.New(t)
	for _, r := range []*gittest.Repo{one, two} {
		publish(t, svc, agent, "plan", service.PublishInput{Kind: "text", Project: r.Dir,
			Files: []service.FileInput{{Path: writeFile(t, t.TempDir(), "plan.md", "# Plan\n\nThe lamp is lit.\n"), Role: "text"}}})
	}
	handles := map[*gittest.Repo]string{}
	for _, r := range []*gittest.Repo{one, two} {
		a, err := st.AssetBySlug(t.Context(), filepath.Join(r.Dir, ".git"), "plan")
		if err != nil {
			t.Fatal(err)
		}
		handles[r] = a.Handle
	}
	if handles[one] == "" || handles[one] == handles[two] {
		t.Fatalf("the projects' handles %q and %q, want two", handles[one], handles[two])
	}
	general := func(r *gittest.Repo) string { return "general:" + handles[r] + ":plan/1" }
	put := func(r *gittest.Repo, key string, in service.DraftInput) {
		t.Helper()
		if _, err := svc.PutDraft(t.Context(), owner, handles[r], key, in); err != nil {
			t.Fatal(err)
		}
	}
	drafts := func(r *gittest.Repo) map[string]string {
		t.Helper()
		list, err := svc.Drafts(t.Context(), owner, handles[r], "plan")
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]string{}
		for _, d := range list {
			if d.Asset != "plan" || d.Handle != handles[r] {
				t.Errorf("draft %s in %s names asset %q of project %q, want plan of %s", d.Key, handles[r], d.Asset, d.Handle, handles[r])
			}
			out[d.Key] = d.Body
		}
		return out
	}
	put(one, general(one), service.DraftInput{Asset: "plan", Version: 1, Body: "one's words"})
	put(two, general(two), service.DraftInput{Asset: "plan", Version: 1, Body: "two's words"})
	put(two, general(two), service.DraftInput{Asset: "plan", Version: 1, Body: "two's words, more"})
	if got, want := drafts(one), map[string]string{general(one): "one's words"}; !maps.Equal(got, want) {
		t.Errorf("project one's drafts %v, want %v", got, want)
	}
	if got, want := drafts(two), map[string]string{general(two): "two's words, more"}; !maps.Equal(got, want) {
		t.Errorf("project two's drafts %v, want %v", got, want)
	}

	// a passage's note on each, with the same clientId; its Send in project two takes two's draft alone
	const clientID = "0b7d2c1e-8f43-4a7e-9a55-2f4f0c3c1a10"
	passage := json.RawMessage(`{"kind": "text", "name": "plan.md", "start": 8, "end": 23, "quote": "The lamp is lit"}`)
	note := func(r *gittest.Repo) string { return service.NoteDraftKey(handles[r]+":plan", 1, "text", clientID) }
	for _, r := range []*gittest.Repo{one, two} {
		put(r, note(r), service.DraftInput{Asset: "plan", Version: 1, Anchor: passage, Body: "half a note"})
	}
	if _, err := svc.NewThread(t.Context(), owner, handles[two], "plan", service.NewThreadInput{Version: 1, Anchor: passage, Body: "a note", ClientID: clientID}); err != nil {
		t.Fatal(err)
	}
	if got := drafts(two); len(got) != 1 || got[general(two)] == "" {
		t.Errorf("project two's drafts after its note's Send %v, want its general draft alone", got)
	}
	if got := drafts(one); len(got) != 2 || got[note(one)] != "half a note" {
		t.Errorf("project one's drafts after project two's note's Send %v, want its own note's draft kept", got)
	}
}

// A comment takes the draft it was written in with it, in its own write: a
// thread, a reply and a Make a decision, sent again too. A draft saved since
// it was read, on another device or as the owner typed on, stays, and so
// does the owner's when an agent's comment names it.
func TestACommentTakesItsDraft(t *testing.T) {
	svc, _ := decisionAsset(t)
	th := newThread(t, svc, owner, "char-06", "too yellow")
	const key = "reply:the-draft"
	save := func(body string) service.SentDraft {
		t.Helper()
		// a draft's time has milliseconds: the next one is another
		time.Sleep(2 * time.Millisecond)
		updated, err := svc.PutDraft(t.Context(), owner, "", key, service.DraftInput{Asset: "char-06", Body: body})
		if err != nil || updated == "" {
			t.Fatalf("saving the draft: %q, %v", updated, err)
		}
		return service.SentDraft{Key: key, Updated: updated}
	}
	kept := func() string {
		t.Helper()
		drafts, err := svc.Drafts(t.Context(), owner, "", "char-06")
		if err != nil {
			t.Fatal(err)
		}
		if len(drafts) == 0 {
			return ""
		}
		return drafts[0].Body
	}
	for what, send := range map[string]func(who service.Who, clientID string, d service.SentDraft) error{
		"a thread": func(who service.Who, clientID string, d service.SentDraft) error {
			_, err := svc.NewThread(t.Context(), who, "", "char-06", service.NewThreadInput{Body: "sent", ClientID: clientID, Draft: d})
			return err
		},
		"a reply": func(who service.Who, clientID string, d service.SentDraft) error {
			_, err := svc.Reply(t.Context(), who, th.ID, service.ReplyInput{Body: "sent", ClientID: clientID, Draft: d})
			return err
		},
		"a Make a decision": func(who service.Who, clientID string, d service.SentDraft) error {
			if who.Principal.ID != owner.Principal.ID {
				return nil // the owner's alone
			}
			_, err := svc.AskDecision(t.Context(), who, th.ID, "sent", clientID, d)
			return err
		},
	} {
		older := save("sen")
		newer := save("sent")
		for _, step := range []struct {
			what string
			who  service.Who
			d    service.SentDraft
			want string
		}{
			{"by an agent that names the owner's draft", agent, newer, "sent"},
			{"from an older copy of the draft", owner, older, "sent"},
			{"that names no draft", owner, service.SentDraft{Key: key}, "sent"},
			{"from the draft", owner, newer, ""},
		} {
			if err := send(step.who, "", step.d); err != nil {
				t.Fatal(err)
			}
			if got := kept(); got != step.want {
				t.Errorf("%s %s leaves the draft %q, want %q", what, step.what, got, step.want)
			}
		}
		// a request whose answer was lost comes again, after the draft was
		// saved once more as it was
		clientID := "00000000-0000-4000-8000-" + fmt.Sprintf("%012d", len(what))
		for range 2 {
			if err := send(owner, clientID, save("sent")); err != nil {
				t.Fatal(err)
			}
			if got := kept(); got != "" {
				t.Errorf("%s sent again leaves the draft %q", what, got)
			}
		}
	}
}
