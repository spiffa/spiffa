package api

import "encoding/json"

// Derivative is a file Spiffa derives from a stored one, such as a model's
// stats or a picture's thumbnail: made by Recipe at its Rev with Params.
// State is queued, running, done or failed; once done, Output is the hash
// of the file made (/api/blobs/<output>), and once failed, Error says why.
type Derivative struct {
	Recipe   string          `json:"recipe"`
	Rev      int             `json:"rev"`
	Params   json.RawMessage `json:"params"`
	State    string          `json:"state"`
	Output   string          `json:"output"`
	Error    string          `json:"error"`
	Created  string          `json:"created"`
	Finished string          `json:"finished"`
}

// FileView is a derived file a viewer loads: a model's light copy (every
// triangle, positions exact, textures at most 2048 px), a video's proxy,
// or a filmstrip. State is queued, running, done or failed; once done,
// Hash and Size are the file's (/api/blobs/<hash>), and once failed, Error
// says why.
type FileView struct {
	State string `json:"state"`
	Hash  string `json:"hash"`
	Size  int64  `json:"size"`
	Error string `json:"error"`
}

// FileMedia is what the video and sound viewers read of a video or sound
// file beside its view: the waveform of a sound or of a video's sound
// track (media.Peaks) and a video's filmstrip of FilmstripTiles frames side by side (nil for a
// sound, and until the proxy it is cut from is made); and, once its stats
// are made, the review rate [num, den] its frames are counted at, whether
// the video's rate varies (VFR) and is shown renumbered, whether it is
// HDR and shown tone-mapped, and whether it has no video or no sound
// stream. A sound file has NoVideo always.
type FileMedia struct {
	Peaks          *FileView `json:"peaks"`
	Filmstrip      *FileView `json:"filmstrip"`
	FilmstripTiles int       `json:"filmstripTiles"`
	Rate           []int     `json:"rate"`
	VFR            bool      `json:"vfr"`
	HDR            bool      `json:"hdr"`
	NoVideo        bool      `json:"noVideo"`
	NoAudio        bool      `json:"noAudio"`
}

// MediaStats are the stats of a version's video or sound file. State is
// pending while they are made, done or failed; once done, Stats is the
// stats JSON (media-stats), and once failed, Error says why. Previous is
// the newest earlier version that is neither a draft nor withdrawn with a
// file of the role, 0 for none, and Changes how the duration and the
// loudness changed since its file's stats, once both are made.
type MediaStats struct {
	State    string             `json:"state"`
	Stats    json.RawMessage    `json:"stats"`
	Previous int                `json:"previous"`
	Changes  map[string]float64 `json:"changes"`
	Error    string             `json:"error"`
}

// VersionStats are the stats of a version's model of a role. State is
// pending while they are made, done or failed; once done, Stats is the
// stats JSON (derive/stats.mjs), and once failed, Error says why. Previous
// is the newest earlier version that is neither a draft nor withdrawn with
// a model of the role, 0 for none, and Delta the change since its stats,
// once both are made.
type VersionStats struct {
	State    string          `json:"state"`
	Stats    json.RawMessage `json:"stats"`
	Previous int             `json:"previous"`
	Delta    *StatsDelta     `json:"delta"`
	Error    string          `json:"error"`
	// Level is the LOD level the stats are of, by its key, when they are
	// a level's; PreviousMissing tells that version Previous has no level
	// of that key, so there is no Delta.
	Level           string `json:"level,omitempty"`
	PreviousMissing bool   `json:"previousMissing,omitempty"`
}

// StatsDelta is how a model's stats changed since a version before: each
// total's change, the meshes changed, added and removed by node path, and
// the textures changed, added or removed by name.
type StatsDelta struct {
	Totals          map[string]int64 `json:"totals"`
	Changed         []string         `json:"changed"`
	Added           []string         `json:"added"`
	Removed         []string         `json:"removed"`
	TexturesChanged []string         `json:"texturesChanged"`
}

// GCReport is what a garbage collection removed, or with a dry run would
// remove: derived files and profile builds dropped, blobs swept with their
// rows, files the disk walk removed (blobs with no row and scratch in
// tmp/), partial uploads idle for a day removed from tmp/uploads, pairing
// codes deleted, devices unseen for 60 days revoked, held feedback of idle
// sessions let go of, and the bytes of the blobs and blob files removed.
type GCReport struct {
	Derivatives  int   `json:"derivatives"`
	Builds       int   `json:"builds"`
	Blobs        int   `json:"blobs"`
	Files        int   `json:"files"`
	Uploads      int   `json:"uploads"`
	PairingCodes int   `json:"pairingCodes"`
	Devices      int   `json:"devices"`
	Held         int   `json:"held"`
	Bytes        int64 `json:"bytes"`
}

// ScrubReport is what a scrub hashed again: how many blobs and bytes, and
// how many it found corrupt.
type ScrubReport struct {
	Blobs   int   `json:"blobs"`
	Bytes   int64 `json:"bytes"`
	Corrupt int   `json:"corrupt"`
}
