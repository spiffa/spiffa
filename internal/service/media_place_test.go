package service_test

import (
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/spiffa/spiffa/internal/api"
	"github.com/spiffa/spiffa/internal/derive"
	"github.com/spiffa/spiffa/internal/media"
	"github.com/spiffa/spiffa/internal/service"
)

// mediaNote writes a note, why, on version n of slug, on its file of the
// role, with anchor; it answers the thread's id.
func (d *deriving) mediaNote(t *testing.T, slug string, n int, role, why, anchor string) string {
	t.Helper()
	th, err := d.svc.NewThread(t.Context(), owner, "", slug, service.NewThreadInput{Version: n, FileRole: role, Body: why, Anchor: json.RawMessage(anchor)})
	if err != nil {
		t.Fatalf("the note %q: %v", why, err)
	}
	return th.ID
}

// threadsOn are slug's threads placed on version n, by their first
// comment's body; listing them must not fail.
func (d *deriving) threadsOn(t *testing.T, slug string, n int) map[string]api.Thread {
	t.Helper()
	threads, err := d.svc.Threads(t.Context(), "", slug, service.ThreadQuery{On: n})
	if err != nil {
		t.Fatalf("the threads of %s on v%d: %v", slug, n, err)
	}
	out := map[string]api.Thread{}
	for _, th := range threads {
		out[th.Comments[0].Body] = th
	}
	return out
}

// framesNote is a video anchor on clip.mp4's frames first to last at 24 fps.
func framesNote(name string, first, last int) string {
	raw, _ := json.Marshal(media.VideoAnchor{Kind: "video", Name: name, Frames: []int{first, last}, Rate: &media.Rate{Num: 24, Den: 1}})
	return string(raw)
}

// Notes on v1 of a video placed on v2: frames 40–50 of a
// video with 12 frames trimmed off its start moved to 28–38; on a video
// with frame 30 changed, frames 28–32 outdated and 40–50 current; on the
// same file, current at once. While the frame hashes are not made (their
// lane off) every note is unknown, never an error, and placing them asks
// for the hashes a collection dropped.
func TestVideoPlacement(t *testing.T) {
	d := newDeriving(t, "20971520")
	count := d.publishMedia(t, "clip-01", "video", "video", false, "count-24.mp4").Files[0]
	trim := d.publishMedia(t, "clip-01", "video", "video", false, "count-24-trim.mp4").Files[0]
	d.publishMedia(t, "clip-02", "video", "video", false, "count-24.mp4")
	edit := d.publishMedia(t, "clip-02", "video", "video", false, "count-24-edit.mp4").Files[0]
	d.publishMedia(t, "clip-03", "video", "video", false, "count-24.mp4")
	d.publishMedia(t, "clip-03", "video", "video", false, "count-24.mp4")
	d.mediaNote(t, "clip-01", 1, "video", "trimmed", framesNote("count-24.mp4", 40, 50))
	d.mediaNote(t, "clip-02", 1, "video", "on the edit", framesNote("count-24.mp4", 28, 32))
	d.mediaNote(t, "clip-02", 1, "video", "away from the edit", framesNote("count-24.mp4", 40, 50))
	d.mediaNote(t, "clip-03", 1, "video", "the same file", framesNote("count-24.mp4", 40, 50))

	stop := d.working(t, "ffmpeg") // SPIFFA_DERIVE_LANES=ffmpeg: no frame hashes
	if _, err := d.db(t).ExecContext(t.Context(), "DELETE FROM derivatives WHERE recipe = ?", derive.FrameHashRecipe); err != nil {
		t.Fatal(err)
	}
	for slug, why := range map[string]string{"clip-01": "trimmed", "clip-02": "on the edit"} {
		if th := d.threadsOn(t, slug, 2)[why]; th.Placement != "unknown" || th.PlacedAnchor != nil || th.PlacedOn != 2 {
			t.Errorf("%s on v2 without frame hashes: %q at %s on v%d, want unknown on v2", why, th.Placement, th.PlacedAnchor, th.PlacedOn)
		}
	}
	if th := d.threadsOn(t, "clip-03", 2)["the same file"]; th.Placement != "current" {
		t.Errorf("a note on the same file without frame hashes: %q, want current", th.Placement)
	}
	for _, hash := range []string{count.Hash, trim.Hash, edit.Hash} {
		if rows := d.rows(t, hash, derive.FrameHashRecipe); len(rows) != 1 || rows[0].State != "queued" {
			t.Errorf("frame hashes of %s once placed: %+v, want asked for again", hash[:8], rows)
		}
	}
	stop()

	d.working(t, "transcode")
	for _, hash := range []string{count.Hash, trim.Hash, edit.Hash} {
		d.rowOf(t, hash, derive.FrameHashRecipe, "done")
	}
	moved := d.threadsOn(t, "clip-01", 2)["trimmed"]
	if placed, err := media.ParseVideoAnchor(moved.PlacedAnchor); moved.Placement != "moved" || err != nil || !slices.Equal(placed.Frames, []int{28, 38}) ||
		placed.Name != "count-24.mp4" {
		t.Errorf("frames 40–50 on the trimmed v2: %q at %s, want moved to frames 28–38", moved.Placement, moved.PlacedAnchor)
	}
	for why, want := range map[string]string{"on the edit": "outdated", "away from the edit": "current"} {
		if th := d.threadsOn(t, "clip-02", 2)[why]; th.Placement != want || th.PlacedAnchor != nil {
			t.Errorf("%s on v2: %q at %s, want %s", why, th.Placement, th.PlacedAnchor, want)
		}
	}
	if th := d.threadsOn(t, "clip-01", 1)["trimmed"]; th.Placement != "current" {
		t.Errorf("a note on the version it was written on: %q, want current", th.Placement)
	}
}

// Notes on v1 of a sound placed on v2: noise at 2–3 s, a second later in
// v2, moved to 3–4 s; a steady tone at 1.8–2.7 s with a gap in v2
// outdated. A comparison pending, failed (v2's sound gone from the disk),
// or of a file purged after it was asked for is unknown, never an error.
func TestAudioPlacement(t *testing.T) {
	d := newDeriving(t, "20971520")
	noise := d.publishMedia(t, "sound-01", "audio", "audio", false, "noise.wav").Files[0]
	d.publishMedia(t, "sound-01", "audio", "audio", false, "noise-shift.wav")
	tone := d.publishMedia(t, "sound-02", "audio", "audio", false, "tone-1k.wav").Files[0]
	d.publishMedia(t, "sound-02", "audio", "audio", false, "tone-1k-gap.wav")
	hum := d.publishMedia(t, "sound-03", "audio", "audio", false, "noise-hum.wav").Files[0]
	d.publishMedia(t, "sound-03", "audio", "audio", false, "noise-gap.wav")
	gap := d.publishMedia(t, "sound-04", "audio", "audio", false, "tone-1k-gap.wav").Files[0]
	silence := d.publishMedia(t, "sound-04", "audio", "audio", false, "silence.wav").Files[0]
	d.mediaNote(t, "sound-01", 1, "audio", "shifted", `{"kind": "audio", "start": 2, "end": 3}`)
	d.mediaNote(t, "sound-02", 1, "audio", "the gap", `{"kind": "audio", "start": 1.8, "end": 2.7}`)
	d.mediaNote(t, "sound-03", 1, "audio", "purged", `{"kind": "audio", "start": 1, "end": 2}`)
	d.mediaNote(t, "sound-04", 1, "audio", "failed", `{"kind": "audio", "start": 1, "end": 2, "low": 200, "high": 800}`)

	for slug, why := range map[string]string{"sound-01": "shifted", "sound-02": "the gap", "sound-03": "purged", "sound-04": "failed"} {
		if th := d.threadsOn(t, slug, 2)[why]; th.Placement != "unknown" || th.PlacedAnchor != nil {
			t.Errorf("%s on v2 while compared: %q at %s, want unknown", why, th.Placement, th.PlacedAnchor)
		}
	}
	rows := d.rows(t, noise.Hash, derive.AudioCompareRecipe)
	if len(rows) != 1 || rows[0].State != "queued" {
		t.Fatalf("the comparison of v1's noise once placed: %+v, want one queued", rows)
	}
	var asked derive.AudioCompare
	if err := json.Unmarshal(rows[0].Params, &asked); err != nil || asked.Start != 2 || asked.End != 3 || asked.Low != nil ||
		asked.Other != fileNamed(t, d.version(t, "sound-01", 2), "noise-shift.wav").Hash {
		t.Errorf("the comparison's params %s, want 2–3 s with v2's file", rows[0].Params)
	}
	if err := d.svc.Purge(t.Context(), owner, "", "sound-03", 2); err != nil {
		t.Fatal(err)
	}
	// v2's sound gone from the disk, as a collection leaves a blob nothing references
	if err := os.Remove(d.fs.Path(silence.Hash)); err != nil {
		t.Fatal(err)
	}

	d.working(t, "ffmpeg")
	for _, f := range []api.File{noise, tone, hum} {
		d.rowOf(t, f.Hash, derive.AudioCompareRecipe, "done")
	}
	if failed := d.rowOf(t, gap.Hash, derive.AudioCompareRecipe, "failed"); !strings.HasPrefix(failed.Error, "the other file is gone") {
		t.Errorf("the comparison with a sound gone failed with %q, want the other file gone", failed.Error)
	}
	shifted := d.threadsOn(t, "sound-01", 2)["shifted"]
	if placed, err := media.ParseAudioAnchor(shifted.PlacedAnchor); shifted.Placement != "moved" || err != nil || *placed.Start != 3 || *placed.End != 4 {
		t.Errorf("noise at 2–3 s on v2, a second later: %q at %s, want moved to 3–4 s", shifted.Placement, shifted.PlacedAnchor)
	}
	for slug, want := range map[string][2]string{"sound-02": {"the gap", "outdated"}, "sound-03": {"purged", "unknown"}, "sound-04": {"failed", "unknown"}} {
		if th := d.threadsOn(t, slug, 2)[want[0]]; th.Placement != want[1] || th.PlacedAnchor != nil {
			t.Errorf("%s on v2: %q at %s, want %s", want[0], th.Placement, th.PlacedAnchor, want[1])
		}
	}
}

// A note whose file is purged, on the version it was written on or on the
// one it is placed on, is unknown there, though its frame hashes were made
// before the purge.
func TestPlacementForPurgedFile(t *testing.T) {
	d := newDeriving(t, "20971520")
	for _, slug := range []string{"clip-01", "clip-02"} {
		d.publishMedia(t, slug, "video", "video", false, "count-24.mp4")
		d.publishMedia(t, slug, "video", "video", false, "count-24-edit.mp4")
		d.mediaNote(t, slug, 1, "video", "away from the edit", framesNote("count-24.mp4", 40, 50))
	}
	d.working(t, "transcode")
	for _, f := range []api.File{d.version(t, "clip-01", 1).Files[0], d.version(t, "clip-01", 2).Files[0]} {
		d.rowOf(t, f.Hash, derive.FrameHashRecipe, "done")
	}
	for _, slug := range []string{"clip-01", "clip-02"} {
		if th := d.threadsOn(t, slug, 2)["away from the edit"]; th.Placement != "current" {
			t.Fatalf("%s's note on v2 before the purge: %q, want current", slug, th.Placement)
		}
	}
	for slug, n := range map[string]int{"clip-01": 1, "clip-02": 2} {
		if err := d.svc.Purge(t.Context(), owner, "", slug, n); err != nil {
			t.Fatal(err)
		}
		if th := d.threadsOn(t, slug, 2)["away from the edit"]; th.Placement != "unknown" || th.PlacedAnchor != nil {
			t.Errorf("a note on v2 with v%d purged: %q at %s, want unknown", n, th.Placement, th.PlacedAnchor)
		}
	}
}
