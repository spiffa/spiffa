package media

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/spiffa/spiffa/internal/derive/derivetest"
	"github.com/spiffa/spiffa/internal/testenv"
)

func TestMain(m *testing.M) { os.Exit(derivetest.Run(m)) }

// fixture is the path of a media-fixtures.mjs file.
func fixture(t *testing.T, name string) string {
	t.Helper()
	return filepath.Join(derivetest.MediaFixtures(t), name)
}

// ffmpeg and ffprobe run the tests' ffmpeg and ffprobe (testenv.Tool), and
// answer what they wrote to stdout and stderr.
func ffmpeg(t *testing.T, args ...string) (stdout, stderr []byte) {
	t.Helper()
	return run(t, testenv.Tool(t, "ffmpeg"), append([]string{"-nostdin"}, args...))
}

func ffprobe(t *testing.T, args ...string) (stdout, stderr []byte) {
	t.Helper()
	return run(t, testenv.Tool(t, "ffprobe"), args)
}

func run(t *testing.T, tool string, args []string) (stdout, stderr []byte) {
	t.Helper()
	var out, errs bytes.Buffer
	cmd := exec.Command(tool, append([]string{"-hide_banner"}, args...)...)
	cmd.Stdout, cmd.Stderr = &out, &errs
	if err := cmd.Run(); err != nil {
		t.Fatalf("%s %q: %v\n%s", tool, args, err, errs.Bytes())
	}
	return out.Bytes(), errs.Bytes()
}
