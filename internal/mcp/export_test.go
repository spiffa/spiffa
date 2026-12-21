package mcp

import (
	"bytes"
	"encoding/binary"
	"hash/crc32"
	"image"
	"image/png"
	"time"
)

// SetProgressEvery makes the handlers made from now on tell a waiting
// client of progress every d, and returns what puts it back.
func SetProgressEvery(d time.Duration) (restore func()) {
	old := progressEvery
	progressEvery = d
	return func() { progressEvery = old }
}

// ProgressEvery is how often the handlers made from now on tell a waiting
// client of progress.
func ProgressEvery() time.Duration { return progressEvery }

// PNGClaiming is a small PNG whose header, checksum and all, claims w×h
// pixels of depth bits a channel in colour type colorType (0 grey, 2 RGB,
// 6 RGBA): a picture too large to make, for the checks of its header.
func PNGClaiming(w, h int, depth, colorType byte) []byte {
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 1, 1))); err != nil {
		panic(err)
	}
	b := buf.Bytes()
	// the IHDR chunk's data are b[16:29], its checksum b[29:33]
	binary.BigEndian.PutUint32(b[16:], uint32(w))
	binary.BigEndian.PutUint32(b[20:], uint32(h))
	b[24], b[25] = depth, colorType
	binary.BigEndian.PutUint32(b[29:], crc32.ChecksumIEEE(b[12:29]))
	return b
}

// WaitTimeout is how long wait_for_feedback waits for an agent that asks
// for seconds (waitTimeout).
var WaitTimeout = waitTimeout

// SetPictureBudget makes list_threads send at most bytes of pictures, and
// returns what puts it back.
func SetPictureBudget(bytes int) (restore func()) {
	old := maxListPictureBytes
	maxListPictureBytes = bytes
	return func() { maxListPictureBytes = old }
}
