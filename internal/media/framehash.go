package media

import (
	"bufio"
	"fmt"
	"io"
	"regexp"
	"strings"
)

// FrameHashes are the MD5s of a video's decoded frames, in frame order,
// as lowercase hex.
type FrameHashes []string

var md5Hex = regexp.MustCompile(`^[0-9a-f]{32}$`)

// ParseFrameMD5 reads ffmpeg's framemd5 of one stream: a line "stream#,
// dts, pts, duration, size, hash" per frame, after # comment lines.
func ParseFrameMD5(r io.Reader) (FrameHashes, error) {
	hashes := FrameHashes{}
	lines := bufio.NewScanner(r)
	for n := 1; lines.Scan(); n++ {
		line := strings.TrimSpace(lines.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		fields := strings.Split(line, ",")
		if len(fields) != 6 {
			return nil, fmt.Errorf("framemd5 line %d has %d fields, want 6: %q", n, len(fields), line)
		}
		if stream := strings.TrimSpace(fields[0]); stream != "0" {
			return nil, fmt.Errorf("framemd5 line %d is of stream %s, want only stream 0", n, stream)
		}
		hash := strings.TrimSpace(fields[5])
		if !md5Hex.MatchString(hash) {
			return nil, fmt.Errorf("framemd5 line %d: %q is not a lowercase MD5", n, hash)
		}
		hashes = append(hashes, hash)
	}
	if err := lines.Err(); err != nil {
		return nil, fmt.Errorf("framemd5: %w", err)
	}
	return hashes, nil
}
