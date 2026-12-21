package service_test

import (
	"database/sql"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/spiffa/spiffa/internal/api"
	"github.com/spiffa/spiffa/internal/derive"
	"github.com/spiffa/spiffa/internal/derive/derivetest"
	"github.com/spiffa/spiffa/internal/files"
	"github.com/spiffa/spiffa/internal/service"
	"github.com/spiffa/spiffa/internal/store"
)

// mediaFixture is the path of a media-fixtures.mjs file.
func mediaFixture(t *testing.T, name string) string {
	t.Helper()
	return filepath.Join(derivetest.MediaFixtures(t), name)
}

// publishMedia publishes a version of the asset slug of kind, whose files
// are fixtures of media-fixtures.mjs in role.
func (d *deriving) publishMedia(t *testing.T, slug, kind, role string, draft bool, fixtures ...string) api.VersionDetail {
	t.Helper()
	var in []service.FileInput
	for _, f := range fixtures {
		in = append(in, service.FileInput{Path: mediaFixture(t, f), Role: role})
	}
	return publish(t, d.svc, agent, slug, service.PublishInput{Kind: kind, Draft: draft, Files: in})
}

// working is d's service and queue working lanes, run until the test
// ends or stop is called.
func (d *deriving) working(t *testing.T, lanes ...string) (stop func()) {
	t.Helper()
	d.cfg.DeriveLanes = lanes
	d.upgrade(nil)
	return d.run(t)
}

// rowOf is the one row of a blob's recipe, which the test waits up to a
// minute to be in state.
func (d *deriving) rowOf(t *testing.T, hash, recipe, state string) store.Derivative {
	t.Helper()
	var rows []store.Derivative
	eventually(t, recipe+" "+state, func() bool {
		rows = d.rows(t, hash, recipe)
		return len(rows) == 1 && rows[0].State == state
	})
	return rows[0]
}

// db is a connection of the test's own to d's database, for what no
// store method does, such as dropping a row.
func (d *deriving) db(t *testing.T) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", "file:"+filepath.Join(d.home, "spiffa.db")+"?_pragma=busy_timeout(10000)")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}

// A video's version queues its stats, proxy and frame hashes, and its
// thumbnail; the proxy made queues its filmstrip. A draft gets no
// thumbnail until it is promoted.
func TestQueueVersionForVideo(t *testing.T) {
	d := newDeriving(t, "20971520")
	v := d.publishMedia(t, "clip-01", "video", "video", false, "count-24.mp4")
	hash := v.Files[0].Hash
	for _, want := range []struct {
		recipe, lane string
		priority     int
	}{
		{derive.MediaStatsRecipe, "ffmpeg", 10}, {derive.ProxyRecipe, "transcode", 5}, {derive.FrameHashRecipe, "transcode", 0},
		{derive.VideoThumbRecipe, "ffmpeg", 5},
	} {
		if rows := d.rows(t, hash, want.recipe); len(rows) != 1 || rows[0].State != "queued" || rows[0].Lane != want.lane ||
			rows[0].Priority != want.priority {
			t.Errorf("%s = %+v, want one queued on %s at %d", want.recipe, rows, want.lane, want.priority)
		}
	}

	d.working(t, "transcode")
	proxy := d.rowOf(t, hash, derive.ProxyRecipe, "done")
	// The queue marks the proxy done, then queues its filmstrip in a later write.
	eventually(t, "the filmstrip to be queued", func() bool { return len(d.rows(t, proxy.Output, derive.FilmstripRecipe)) > 0 })
	if strips := d.rows(t, proxy.Output, derive.FilmstripRecipe); len(strips) != 1 || strips[0].Priority != 5 || strips[0].Lane != "ffmpeg" ||
		strips[0].VersionID == "" {
		t.Errorf("the filmstrip once the proxy is made = %+v, want one queued at 5 for the version", strips)
	}

	draft := d.publishMedia(t, "clip-02", "video", "video", true, "count-24-edit.mp4")
	edit := draft.Files[0].Hash
	if rows := d.rows(t, edit, derive.VideoThumbRecipe); len(rows) != 0 {
		t.Errorf("a draft's thumbnails = %+v, want none", rows)
	}
	if rows := d.rows(t, edit, derive.MediaStatsRecipe); len(rows) != 1 {
		t.Errorf("a draft's stats = %+v, want them queued", rows)
	}
	if _, err := d.svc.Promote(t.Context(), owner, "", "clip-02", draft.Number); err != nil {
		t.Fatal(err)
	}
	if rows := d.rows(t, edit, derive.VideoThumbRecipe); len(rows) != 1 {
		t.Errorf("the thumbnails once promoted = %+v, want one", rows)
	}
}

// A video file's view is its proxy, queued, then made; a proxy row gone is
// asked for again on the next read. A small WAV has no view, and its
// waveform queued, and says it has no video.
func TestVersionDetailMediaViews(t *testing.T) {
	d := newDeriving(t, "20971520")
	v := d.publishMedia(t, "clip-01", "video", "video", false, "count-24.mp4")
	f := v.Files[0]
	if f.View == nil || f.View.State != "queued" || f.Media == nil || f.Media.FilmstripTiles != 64 || f.Media.NoVideo {
		t.Fatalf("the video once published: view %+v, media %+v; want the proxy queued", f.View, f.Media)
	}
	stop := d.working(t, "ffmpeg", "transcode")
	var got api.File
	eventually(t, "the proxy and the filmstrip", func() bool {
		got = fileNamed(t, d.version(t, "clip-01", 1), "count-24.mp4")
		return got.View.State == "done" && got.Media.Filmstrip != nil && got.Media.Filmstrip.State == "done" && got.Media.Rate != nil
	})
	stop()
	proxy := d.rows(t, f.Hash, derive.ProxyRecipe)[0]
	if got.View.Hash != proxy.Output || got.View.Size == 0 || !files.ValidHash(got.Media.Filmstrip.Hash) ||
		len(got.Media.Rate) != 2 || got.Media.Rate[0] != 24 || got.Media.Rate[1] != 1 || got.Media.VFR || got.Media.HDR || got.Media.NoAudio {
		t.Errorf("the video once made: view %+v, media %+v", got.View, got.Media)
	}
	if _, err := d.db(t).ExecContext(t.Context(), "DELETE FROM derivatives WHERE recipe = ?", derive.ProxyRecipe); err != nil {
		t.Fatal(err)
	}
	if again := fileNamed(t, d.version(t, "clip-01", 1), "count-24.mp4"); again.View == nil || again.View.State != "queued" {
		t.Errorf("the view once its row is gone = %+v, want queued", again.View)
	}
	if rows := d.rows(t, f.Hash, derive.ProxyRecipe); len(rows) != 1 || rows[0].State != "queued" {
		t.Errorf("the proxy after that read = %+v, want asked for again", rows)
	}

	sound := d.publishMedia(t, "sound-01", "audio", "audio", false, "tone-1k.wav").Files[0]
	if sound.View != nil || sound.Media == nil || !sound.Media.NoVideo || sound.Media.Peaks == nil || sound.Media.Peaks.State != "queued" ||
		sound.Media.Filmstrip != nil {
		t.Errorf("a sound file: view %+v, media %+v; want no view, no video and its peaks queued", sound.View, sound.Media)
	}
}

// A proxy nothing used for 30 days goes, and its filmstrip with it, while
// the stats and frame hashes stay with their video; a filmstrip stays as
// long as its proxy does. The thumbnail, made from the original, outlives
// the proxy while the asset list shows it.
func TestGCDropsUnusedProxies(t *testing.T) {
	d := newDeriving(t, "20971520")
	v := d.publishMedia(t, "clip-01", "video", "video", false, "count-24.mp4")
	hash := v.Files[0].Hash
	stop := d.working(t, "ffmpeg", "transcode")
	proxy := d.rowOf(t, hash, derive.ProxyRecipe, "done")
	strip := d.rowOf(t, proxy.Output, derive.FilmstripRecipe, "done")
	thumb := d.rowOf(t, hash, derive.VideoThumbRecipe, "done")
	d.rowOf(t, hash, derive.MediaStatsRecipe, "done")
	d.rowOf(t, hash, derive.FrameHashRecipe, "done")
	stop()

	// a day on, all of it stays: the filmstrip's proxy is kept
	d.collect(t, 24*time.Hour, false)
	for _, k := range []store.DerivativeKey{proxy.DerivativeKey, strip.DerivativeKey, thumb.DerivativeKey} {
		if _, err := d.st.Derivative(t.Context(), k); err != nil {
			t.Errorf("%s a day on: %v, want it kept", k.Recipe, err)
		}
	}

	// nothing used for 31 days, but the asset list showing the thumbnail
	// yesterday
	monthAgo := time.Now().Add(-31 * 24 * time.Hour).UTC().Format("2006-01-02T15:04:05.000Z")
	if _, err := d.db(t).ExecContext(t.Context(), "UPDATE derivatives SET last_used = ?1, finished = ?1", monthAgo); err != nil {
		t.Fatal(err)
	}
	list, err := d.svc.ListAssets(t.Context(), service.AssetQuery{})
	if err != nil || len(list) != 1 || list[0].Thumb != thumb.Output {
		t.Fatalf("the asset list = %+v, %v; want the video's thumbnail", list, err)
	}
	d.collect(t, 24*time.Hour, false)
	for recipe, kept := range map[string]bool{derive.ProxyRecipe: false, derive.MediaStatsRecipe: true, derive.FrameHashRecipe: true,
		derive.VideoThumbRecipe: true} {
		if rows := d.rows(t, hash, recipe); (len(rows) == 1) != kept {
			t.Errorf("%s after the collection = %+v, want kept %v", recipe, rows, kept)
		}
	}
	if rows := d.rows(t, proxy.Output, derive.FilmstripRecipe); len(rows) != 0 {
		t.Errorf("the filmstrip after its proxy went = %+v, want gone with it", rows)
	}
	if list, err := d.svc.ListAssets(t.Context(), service.AssetQuery{}); err != nil || list[0].Thumb != thumb.Output {
		t.Errorf("the asset list after the collection = %+v, %v; want the thumbnail still", list, err)
	}
	if f := fileNamed(t, d.version(t, "clip-01", 1), "count-24.mp4"); f.View == nil || f.View.State != "queued" {
		t.Errorf("the video's view after the collection = %+v, want its proxy asked for again", f.View)
	}
}

// queuedOn tells whether hash has one row of recipe, queued on lane at
// priority.
func (d *deriving) queuedOn(t *testing.T, hash, recipe, lane string, priority int) bool {
	t.Helper()
	rows := d.rows(t, hash, recipe)
	return len(rows) == 1 && rows[0].State == "queued" && rows[0].Lane == lane && rows[0].Priority == priority
}

// A sound's version queues its stats and its waveform, as a listening
// room's mixes and situations do; a video's queues its sound track's
// waveform after its stats.
func TestQueueVersionForAudio(t *testing.T) {
	d := newDeriving(t, "20971520")
	sound := d.publishMedia(t, "sound-01", "audio", "audio", false, "tone-1k.wav").Files[0]
	room := publish(t, d.svc, agent, "room-01", service.PublishInput{Kind: "audio", Files: []service.FileInput{
		{Path: mediaFixture(t, "room/today/near.wav"), Role: "mix:today"}, {Path: mediaFixture(t, "room/today/far.wav"), Role: "mix:today"},
		{Path: mediaFixture(t, "room/a/near.wav"), Role: "mix:a"}, {Path: mediaFixture(t, "room/a/far.wav"), Role: "mix:a"},
		{Path: mediaFixture(t, "room/ref-near.wav"), Role: "situation:near", Name: "near.wav"},
	}})
	for _, f := range append(room.Files, sound) {
		for _, recipe := range []string{derive.MediaStatsRecipe, derive.AudioPeaksRecipe} {
			if !d.queuedOn(t, f.Hash, recipe, "ffmpeg", 10) {
				t.Errorf("%s of %s %s = %+v, want one queued on ffmpeg at 10", recipe, f.Role, f.Name, d.rows(t, f.Hash, recipe))
			}
		}
		if rows := d.rows(t, f.Hash, derive.AudioProxyRecipe); len(rows) != 0 {
			t.Errorf("the proxy of the small WAV %s = %+v, want none", f.Name, rows)
		}
	}
	video := d.publishMedia(t, "clip-01", "video", "video", false, "count-24.mp4").Files[0]
	if !d.queuedOn(t, video.Hash, derive.AudioPeaksRecipe, "ffmpeg", 5) {
		t.Errorf("the video's waveform = %+v, want one queued on ffmpeg at 5", d.rows(t, video.Hash, derive.AudioPeaksRecipe))
	}
}

// A sound gets a light copy, its proxy, over SPIFFA_AUDIOCOPY_MIN, or of a type
// not every browser plays, and its view is that proxy; a small WAV gets
// none, and plays as it is.
func TestAudioProxyOnlyWhenDue(t *testing.T) {
	t.Setenv("SPIFFA_AUDIOCOPY_MIN", "1024")
	small := newDeriving(t, "20971520")
	wav := small.publishMedia(t, "sound-01", "audio", "audio", false, "tone-1k.wav").Files[0]
	if !small.queuedOn(t, wav.Hash, derive.AudioProxyRecipe, "transcode", 5) || wav.View == nil || wav.View.State != "queued" {
		t.Errorf("a WAV over 1024 bytes: proxy %+v, view %+v; want one queued on transcode at 5, and the view", small.rows(t, wav.Hash,
			derive.AudioProxyRecipe), wav.View)
	}
	small.working(t, "transcode")
	eventually(t, "the sound's proxy", func() bool {
		view := fileNamed(t, small.version(t, "sound-01", 1), "tone-1k.wav").View
		return view != nil && view.State == "done"
	})
	if view := fileNamed(t, small.version(t, "sound-01", 1), "tone-1k.wav").View; view.Hash != small.rows(t, wav.Hash, derive.AudioProxyRecipe)[0].Output {
		t.Errorf("the WAV's view once made = %+v, want its proxy", view)
	}

	t.Setenv("SPIFFA_AUDIOCOPY_MIN", "")
	d := newDeriving(t, "20971520")
	wav = d.publishMedia(t, "sound-01", "audio", "audio", false, "tone-1k.wav").Files[0]
	if rows := d.rows(t, wav.Hash, derive.AudioProxyRecipe); len(rows) != 0 || wav.View != nil {
		t.Errorf("a WAV under 16 MiB: proxy %+v, view %+v; want none", rows, wav.View)
	}
	opus := d.publishMedia(t, "sound-02", "audio", "audio", false, "tone-1k.opus").Files[0]
	if !d.queuedOn(t, opus.Hash, derive.AudioProxyRecipe, "transcode", 5) || opus.View == nil {
		t.Errorf("an Opus file: proxy %+v, view %+v; want one queued and the view", d.rows(t, opus.Hash, derive.AudioProxyRecipe), opus.View)
	}
}

// A spectrogram tile is made of a version's sound file, found by its hash:
// when the version that first asked for its stats was purged, the later
// version that holds the same file still has it. A sound only a comment
// attached is no version's file, and has none.
func TestSpectrogramOfAVersionsFile(t *testing.T) {
	d := newDeriving(t, "20971520")
	wav := d.publishMedia(t, "sound-01", "audio", "audio", false, "tone-1k.wav").Files[0]
	d.publishMedia(t, "sound-01", "audio", "audio", false, "tone-1k.wav")
	if err := d.svc.Purge(t.Context(), owner, "", "sound-01", 1); err != nil {
		t.Fatal(err)
	}
	if rows := d.rows(t, wav.Hash, derive.MediaStatsRecipe); len(rows) != 1 || rows[0].VersionID == "" {
		t.Fatalf("the sound's stats %+v; want one row, first asked for by v1", rows)
	}
	d.working(t, "ffmpeg")
	tile, err := d.svc.Spectrogram(t.Context(), wav.Hash, 0, 1)
	if err != nil || tile.State != "done" || tile.VersionID == "" {
		t.Errorf("a tile of v2's sound, v1 purged = %+v, %v; want it made", tile, err)
	}

	th, err := d.svc.NewThread(t.Context(), owner, "", "sound-01", service.NewThreadInput{Body: "this one",
		Attachments: []service.AttachmentInput{{Path: mediaFixture(t, "tone-1k.opus"), Role: "attachment"}}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.svc.Spectrogram(t.Context(), th.Comments[0].Attachments[0].Hash, 0, 1); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("a tile of an attached sound: %v; want not found", err)
	}
}
