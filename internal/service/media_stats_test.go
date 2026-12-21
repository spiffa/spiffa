package service_test

import (
	"errors"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/spiffa/spiffa/internal/api"
	"github.com/spiffa/spiffa/internal/service"
	"github.com/spiffa/spiffa/internal/store"
	"github.com/spiffa/spiffa/internal/testenv"
)

// louder writes the fixture tone-1k.wav at +3 dB, as a new version of it.
func louder(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "tone-1k.wav")
	out, err := exec.Command(testenv.Tool(t, "ffmpeg"), "-nostdin", "-v", "error", "-i", mediaFixture(t, "tone-1k.wav"), "-af", "volume=3dB",
		"-c:a", "pcm_s16le", path).CombinedOutput()
	if err != nil {
		t.Fatalf("ffmpeg: %v\n%s", err, out)
	}
	return path
}

// mediaStats waits up to a minute for the media stats of a file to be
// done, and answers them.
func (d *deriving) mediaStats(t *testing.T, slug string, n int, role, name string) api.MediaStats {
	t.Helper()
	var got api.MediaStats
	eventually(t, "the media stats", func() bool {
		var err error
		if got, err = d.svc.MediaStats(t.Context(), "", slug, n, role, name); err != nil {
			t.Fatal(err)
		}
		return got.State == "done" && (got.Previous == 0 || got.Changes != nil)
	})
	return got
}

// A sound's stats say its loudness, and how it changed since the version
// before with the same file; a name picks a file of the role, and a name
// the version lacks is not found.
func TestMediaStats(t *testing.T) {
	d := newDeriving(t, "20971520")
	d.publishMedia(t, "sound-01", "audio", "audio", false, "tone-1k.wav")
	publish(t, d.svc, agent, "sound-01", service.PublishInput{Files: []service.FileInput{{Path: louder(t), Role: "audio"}}})
	d.working(t, "ffmpeg")
	got := d.mediaStats(t, "sound-01", 2, "audio", "")
	if got.Previous != 1 || got.Error != "" || len(got.Stats) == 0 || got.Changes["integrated"] < 2.9 || got.Changes["integrated"] > 3.1 {
		t.Errorf("the stats of v2 = %+v, want 3 dB louder than v1", got)
	}
	if first := d.mediaStats(t, "sound-01", 1, "audio", "tone-1k.wav"); first.Previous != 0 || first.Changes != nil {
		t.Errorf("the stats of v1 = %+v, want no version before", first)
	}

	publish(t, d.svc, agent, "sound-01", service.PublishInput{Files: []service.FileInput{
		{Path: mediaFixture(t, "tone-1k.wav"), Role: "audio", Name: "quiet.wav"},
		{Path: louder(t), Role: "audio", Name: "loud.wav"},
	}})
	quiet, loud := d.mediaStats(t, "sound-01", 3, "audio", ""), d.mediaStats(t, "sound-01", 3, "audio", "loud.wav")
	if diff := loud.Changes["integrated"]; loud.Previous != 2 || diff < -0.1 || diff > 0.1 {
		t.Errorf("loud.wav of v3 = %+v, want v2's loudness, against v2's first file", loud)
	}
	if diff := quiet.Changes["integrated"]; quiet.Previous != 2 || diff > -2.9 || diff < -3.1 {
		t.Errorf("the role's first file of v3 = %+v, want 3 dB quieter than v2", quiet)
	}
	if _, err := d.svc.MediaStats(t.Context(), "", "sound-01", 3, "audio", "gone.wav"); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("a name v3 lacks: %v, want not found", err)
	}
}
