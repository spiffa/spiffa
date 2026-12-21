package media

import (
	"bytes"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// frameHashes is ffmpeg's framemd5 of a fixture's first video stream, read.
func frameHashes(t *testing.T, name string) FrameHashes {
	t.Helper()
	out, _ := ffmpeg(t, "-v", "error", "-i", fixture(t, name), "-map", "0:v:0", "-f", "framemd5", "-")
	hashes, err := ParseFrameMD5(bytes.NewReader(out))
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	return hashes
}

func TestParseFrameMD5(t *testing.T) {
	hashes := frameHashes(t, "count-24.mp4")
	if len(hashes) != 96 {
		t.Fatalf("count-24.mp4 has %d hashes, want 96", len(hashes))
	}
	md5 := regexp.MustCompile(`^[0-9a-f]{32}$`)
	for i, h := range hashes {
		if !md5.MatchString(h) {
			t.Fatalf("hash %d = %q, want 32 lowercase hex digits", i, h)
		}
	}
	for _, bad := range []string{
		"0, 0, 0, 1, 86400\n", // no hash
		"0, 0, 0, 1, 86400, 5F8A0B1C2D3E4F5061728394A5B6C7D8\n",   // upper case
		"0, 0, 0, 1, 86400, 5f8a\n",                               // short
		"1, 0, 0, 1024, 4096, 5f8a0b1c2d3e4f5061728394a5b6c7d8\n", // a second stream
		"#tb 0: 1/24\n0, 0, 0, 1, 86400, 5f8a0b1c2d3e4f5061728394a5b6c7d8\nnot a line\n",
	} {
		if got, err := ParseFrameMD5(strings.NewReader(bad)); err == nil {
			t.Errorf("ParseFrameMD5(%q) = %v, want an error", bad, got)
		}
	}
}

// The count-24* files decode to the lavfi source's frames exactly: the
// edit differs only at frame 30, the trim is frames 12–95.
func TestFixturesAreLossless(t *testing.T) {
	source, err := os.Open(fixture(t, "count-24-source.framemd5"))
	if err != nil {
		t.Fatal(err)
	}
	defer source.Close()
	want, err := ParseFrameMD5(source)
	if err != nil {
		t.Fatal(err)
	}
	if len(want) != 96 {
		t.Fatalf("the source has %d frames, want 96", len(want))
	}
	if got := frameHashes(t, "count-24.mp4"); !slices.Equal(got, want) {
		t.Error("count-24.mp4's frames differ from the source's")
	}
	if got := frameHashes(t, "count-24-noaudio.mp4"); !slices.Equal(got, want) {
		t.Error("count-24-noaudio.mp4's frames differ from the source's")
	}
	if got := frameHashes(t, "count-24-trim.mp4"); !slices.Equal(got, want[12:]) {
		t.Errorf("count-24-trim.mp4's %d frames differ from the source's frames 12–95", len(got))
	}
	edit := frameHashes(t, "count-24-edit.mp4")
	if len(edit) != 96 {
		t.Fatalf("count-24-edit.mp4 has %d frames, want 96", len(edit))
	}
	for i := range edit {
		if (edit[i] != want[i]) != (i == 30) {
			t.Errorf("count-24-edit.mp4 frame %d: %s, the source's %s; want a change at frame 30 only", i, edit[i], want[i])
		}
	}
}
