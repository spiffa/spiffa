package service_test

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/spiffa/spiffa/internal/api"
	"github.com/spiffa/spiffa/internal/service"
	"github.com/spiffa/spiffa/internal/store"
)

// anchorCase is a new thread's file role and anchor, and the refusal it
// gets, naming what; "" for none.
type anchorCase struct {
	why, slug, role, anchor, refusal string
}

// checkAnchors sends each case's anchor as a new thread's, and wants it
// stored or refused as the case says.
func checkAnchors(t *testing.T, svc *service.Service, cases []anchorCase) {
	t.Helper()
	for _, c := range cases {
		_, err := svc.NewThread(t.Context(), owner, "", c.slug, service.NewThreadInput{FileRole: c.role, Body: c.why, Anchor: json.RawMessage(c.anchor)})
		switch {
		case c.refusal == "" && err != nil:
			t.Errorf("%s: %v", c.why, err)
		case c.refusal != "" && (!errors.Is(err, store.ErrInvalid) || !strings.Contains(err.Error(), c.refusal)):
			t.Errorf("%s: %v; want a refusal naming %q", c.why, err, c.refusal)
		}
	}
}

// A video anchor counts frames on a video file of the version, of the
// thread's role and the name it gives: the older start in seconds, a name
// the role lacks and a sound are refused; once the file's stats are made,
// its rate must be the file's review rate. A video anchor on any asset is a video's,
// so one on an image asset's reference video is checked as one.
func TestVideoAnchorChecked(t *testing.T) {
	d := newDeriving(t, "20971520")
	publish(t, d.svc, agent, "clip-01", service.PublishInput{Kind: "video", Files: []service.FileInput{
		{Path: mediaFixture(t, "count-24.mp4"), Role: "video"},
		{Path: mediaFixture(t, "tone-1k.wav"), Role: "reference"},
	}})
	publish(t, d.svc, agent, "concept", service.PublishInput{Kind: "image", Files: []service.FileInput{
		{Path: pngFile(t, t.TempDir(), "concept.png", 64, 32), Role: "image"},
		{Path: mediaFixture(t, "count-24.mp4"), Role: "reference"},
	}})
	const frames = `"kind": "video", "frames": [3, 10], `
	checkAnchors(t, d.svc, []anchorCase{
		{"the older start in seconds", "clip-01", "video", `{"kind": "video", "start": 133.04}`, "a video anchor counts frames: frames [first, last] and rate [num, den]"},
		{"a range", "clip-01", "video", `{` + frames + `"rate": [24, 1]}`, ""},
		{"named", "clip-01", "video", `{` + frames + `"rate": [24, 1], "name": "count-24.mp4", "point": [0.5, 0.5]}`, ""},
		{"no role", "clip-01", "", `{` + frames + `"rate": [24, 1]}`, ""},
		{"a name the role lacks", "clip-01", "video", `{` + frames + `"rate": [24, 1], "name": "gone.mp4"}`, "gone.mp4"},
		{"another rate while the stats are made", "clip-01", "video", `{` + frames + `"rate": [25, 1]}`, ""},
		{"none", "clip-01", "video", `null`, ""},
		{"on an audio file", "clip-01", "reference", `{` + frames + `"rate": [24, 1]}`, "tone-1k.wav"},
		{"an image asset's reference video", "concept", "reference", `{` + frames + `"rate": [24, 1], "rect": [0.1, 0.1, 0.5, 0.5]}`, ""},
		{"an image asset's picture", "concept", "image", `{` + frames + `"rate": [24, 1]}`, "concept.png"},
	})

	d.working(t, "ffmpeg")
	d.mediaStats(t, "clip-01", 1, "video", "")
	checkAnchors(t, d.svc, []anchorCase{
		{"another rate", "clip-01", "video", `{` + frames + `"rate": [25, 1]}`, "this video counts frames at 24 fps"},
		{"its rate", "clip-01", "video", `{` + frames + `"rate": [24, 1]}`, ""},
	})
}

// An audio anchor is on a sound file of the version, of the thread's role
// and the name it gives, which a role of several files needs; once the
// file's stats are made, its band must be under half its sample rate. One
// on a video asset's reference sound is a sound's; one on a video is
// refused.
func TestAudioAnchorChecked(t *testing.T) {
	d := newDeriving(t, "20971520")
	room := mediaFixture(t, "room")
	publish(t, d.svc, agent, "room-01", service.PublishInput{Kind: "audio", Files: []service.FileInput{
		{Path: filepath.Join(room, "today", "near.wav"), Role: "mix:today"},
		{Path: filepath.Join(room, "today", "far.wav"), Role: "mix:today"},
		{Path: mediaFixture(t, "tone-1k.wav"), Role: "audio"},
	}})
	publish(t, d.svc, agent, "clip-01", service.PublishInput{Kind: "video", Files: []service.FileInput{
		{Path: mediaFixture(t, "count-24.mp4"), Role: "video"},
		{Path: mediaFixture(t, "tone-1k.wav"), Role: "reference"},
	}})
	checkAnchors(t, d.svc, []anchorCase{
		{"a role of two files, no name", "room-01", "mix:today", `{"kind": "audio", "start": 1}`, "name the file: mix:today holds 2 files"},
		{"a cell", "room-01", "mix:today", `{"kind": "audio", "name": "near.wav", "start": 1, "end": 2}`, ""},
		{"a name the role lacks", "room-01", "mix:today", `{"kind": "audio", "name": "gone.wav", "start": 1}`, "gone.wav"},
		{"a band above half the rate while the stats are made", "room-01", "audio", `{"kind": "audio", "start": 1, "low": 100, "high": 30000}`, ""},
		{"a video asset's reference sound", "clip-01", "reference", `{"kind": "audio", "start": 0.5, "end": 1.5, "low": 200, "high": 800}`, ""},
		{"on a video", "clip-01", "video", `{"kind": "audio", "start": 0.5}`, "count-24.mp4"},
	})

	d.working(t, "ffmpeg")
	d.mediaStats(t, "room-01", 1, "audio", "")
	checkAnchors(t, d.svc, []anchorCase{
		{"a band above half the rate", "room-01", "audio", `{"kind": "audio", "start": 1, "low": 100, "high": 30000}`, "24000 Hz"},
		{"a band under it", "room-01", "audio", `{"kind": "audio", "start": 1, "low": 100, "high": 20000}`, ""},
	})
}

// A video's and a sound's notes are the kinds their draft keys name, as
// testdata/drafts/note-keys.json has them (which the page's keys.test.mjs
// reads too), and a Send of one removes its draft.
func TestNoteKindMedia(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "testdata", "drafts", "note-keys.json"))
	if err != nil {
		t.Fatal(err)
	}
	var fixture struct {
		Cases []struct {
			Asset    string          `json:"asset"`
			Kind     string          `json:"kind"`
			ClientID string          `json:"clientId"`
			Key      string          `json:"key"`
			Anchor   json.RawMessage `json:"anchor"`
		} `json:"cases"`
	}
	if err := json.Unmarshal(raw, &fixture); err != nil {
		t.Fatal(err)
	}
	media := 0
	for _, c := range fixture.Cases {
		if c.Anchor == nil {
			continue
		}
		media++
		if got := service.NoteKind(c.Anchor); got != c.Kind {
			t.Errorf("NoteKind(%s) = %q, want %s", c.Anchor, got, c.Kind)
		}
	}
	if media != 8 {
		t.Errorf("note-keys.json has %d cases with an anchor, want a video's pin (with a point and without), rectangle and Screenshot and a sound's pin, span, area and Screenshot", media)
	}

	svc, _ := newService(t)
	publish(t, svc, agent, "clip-01", service.PublishInput{Kind: "video", Files: []service.FileInput{{Path: writeFile(t, t.TempDir(), "clip.mp4", "a video"), Role: "video"}}})
	anchor := json.RawMessage(`{"kind": "video", "frames": [120, 179], "rate": [24, 1], "rect": [0.1, 0.2, 0.3, 0.45]}`)
	const key = "new:-:clip-01/1:rectangle:0b7d2c1e-8f43-4a7e-9a55-2f4f0c3c1a10"
	if _, err := svc.PutDraft(t.Context(), owner, "", key, service.DraftInput{Asset: "clip-01", Version: 1, Anchor: anchor, Body: "half a note"}); err != nil {
		t.Fatal(err)
	}
	send := service.NewThreadInput{Version: 1, FileRole: "video", Anchor: anchor, Body: "the jump", ClientID: "0b7d2c1e-8f43-4a7e-9a55-2f4f0c3c1a10"}
	if _, err := svc.NewThread(t.Context(), owner, "", "clip-01", send); err != nil {
		t.Fatal(err)
	}
	drafts, err := svc.Drafts(t.Context(), owner, "", "clip-01")
	if err != nil {
		t.Fatal(err)
	}
	if slices.ContainsFunc(drafts, func(d api.Draft) bool { return d.Key == key }) {
		t.Errorf("a video rectangle's Send left its draft: %+v", drafts)
	}
}

// The lanes' seams: a video's and a sound's notes are placed by their own
// placements, current on the file they were written on.
func TestMediaSeams(t *testing.T) {
	svc, _ := newService(t)
	publish(t, svc, agent, "clip-01", service.PublishInput{Kind: "video", Files: []service.FileInput{
		{Path: writeFile(t, t.TempDir(), "clip.mp4", "a video"), Role: "video"},
		{Path: writeFile(t, t.TempDir(), "near.wav", "a sound"), Role: "reference"},
	}})
	for role, anchor := range map[string]string{
		"video":     `{"kind": "video", "frames": [120, 120], "rate": [24, 1], "point": [0.25, 0.4]}`,
		"reference": `{"kind": "audio", "start": 13.25, "end": 14}`,
	} {
		if _, err := svc.NewThread(t.Context(), owner, "", "clip-01", service.NewThreadInput{FileRole: role, Body: "here", Anchor: json.RawMessage(anchor)}); err != nil {
			t.Fatal(err)
		}
	}
	threads, err := svc.Threads(t.Context(), "", "clip-01", service.ThreadQuery{On: 1})
	if err != nil {
		t.Fatal(err)
	}
	if len(threads) != 2 {
		t.Fatalf("%d threads, want 2", len(threads))
	}
	for _, th := range threads {
		if th.Placement != "current" || th.PlacedOn != 1 {
			t.Errorf("a %s note on v1: placement %q on v%d, want current on v1", th.FileRole, th.Placement, th.PlacedOn)
		}
	}
}
