package service

import (
	"bytes"
	"cmp"
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/spiffa/spiffa/internal/api"
	"github.com/spiffa/spiffa/internal/media"
	"github.com/spiffa/spiffa/internal/modelanchor"
	"github.com/spiffa/spiffa/internal/scene"
)

// maxAnchorText is the most characters of an anchor's JSON its words show,
// and maxQuote the most of a text anchor's quote.
const (
	maxAnchorText = 300
	maxQuote      = 80
)

// AnchorWords is where a thread is, in words, as the CLI and MCP show it,
// from its file's role, its anchor and its root comment's data:
//   - none: a general comment, on the file when it has a role;
//   - code: path:line (side) of an item, at its commit, with the line's code
//     quoted on the next line; or an item as a whole;
//   - image: the picture's name and a point, a box or a Screenshot with
//     its pins, in pixels, or in percent for a picture of no known size;
//   - model: modelanchor.Words, a pin on a node's surface, in Blender's
//     axes, and the camera's side of the model; or a Screenshot, its size
//     and its pins from the data, each on its node or off the model, and
//     the camera's side; or an Adjust, each part's move, turn and size, and
//     whether it mirrors;
//   - scene: scene.Words, a point, a span, an area, an adjust or a
//     Screenshot by its point, its place along the path where the scene has
//     one, the prop nearest it, and its camera;
//   - video: its frames' time and numbers at their rate, with a point or a
//     box on the frame, or a Screenshot of a frame and its pins; audio: a
//     time range, an audio band and a Screenshot's pins, at their times and
//     pitches; each on its file's role and name;
//   - text: the file, its lines, its section and the quote;
//   - any other kind or shape: its JSON, cut to maxAnchorText characters.
func AnchorWords(fileRole string, anchor, data json.RawMessage) string {
	if noAnchor(anchor) {
		return onFile("general comment", fileRole)
	}
	var head struct {
		Kind string `json:"kind"`
	}
	_ = json.Unmarshal(anchor, &head) // not an object: no kind, its JSON below
	words, ok := "", false
	switch head.Kind {
	case "code":
		words, ok = codeWords(anchor)
	case "image":
		words, ok = imageWords(fileRole, anchor, data)
	case "model":
		if a, err := modelanchor.Parse(anchor); err == nil {
			words, ok = modelanchor.Words(a, data)
		}
	case "scene":
		if a, err := scene.ParseAnchor(anchor); err == nil {
			words, ok = scene.Words(fileRole, a, data), true
		}
	case "video":
		words, ok = videoWords(fileRole, anchor, data)
	case "audio":
		words, ok = audioWords(fileRole, anchor, data)
	case "text":
		words, ok = textWords(anchor)
	}
	if ok {
		return words
	}
	return jsonWords(fileRole, anchor)
}

// onFile is words about a spot, on the file of the role when there is one.
func onFile(words, fileRole string) string {
	if fileRole == "" {
		return words
	}
	return words + " on its " + fileRole + " file"
}

// jsonWords is an anchor's JSON, compacted and cut to maxAnchorText
// characters, on the file of the role when there is one.
func jsonWords(fileRole string, anchor json.RawMessage) string {
	var compact bytes.Buffer
	if json.Compact(&compact, anchor) != nil {
		compact.Reset()
		compact.Write(anchor)
	}
	short := compact.String()
	if runes := []rune(short); len(runes) > maxAnchorText {
		short = string(runes[:maxAnchorText]) + "…"
	}
	if fileRole != "" {
		return "its " + fileRole + " file at " + short
	}
	return short
}

// codeWords is a code anchor: a line as path:line (side) with its item and
// commit, its code quoted on the next line; else the item as a whole.
func codeWords(anchor json.RawMessage) (string, bool) {
	var c struct {
		Item int    `json:"item"`
		File string `json:"file"`
		Path string `json:"path"`
		Side string `json:"side"`
		Line int    `json:"line"`
		Code string `json:"code"`
		SHA  string `json:"sha"`
	}
	if json.Unmarshal(anchor, &c) != nil {
		return "", false
	}
	words := fmt.Sprintf("item %d as a whole", c.Item)
	if file := c.File + c.Path; file != "" {
		words = fmt.Sprintf("%s:%d (%s), item %d", file, c.Line, c.Side, c.Item)
	}
	if c.SHA != "" {
		words += " at " + c.SHA
	}
	if c.Code != "" {
		words += "\n> " + c.Code
	}
	return words, true
}

// imageWords is a spot on a picture, named by its file's name, with the
// thread's file role after it unless that is image: a point, a box, or a
// Screenshot with the part of the picture it shows and its pins, from the
// root comment's data, each at its spot or off the picture. Spots are in
// pixels of the picture's size, as floor(x · w), floor(y · h) (a point on
// the right or bottom edge is the last pixel); without a size, a picture
// Spiffa cannot read, in percent.
func imageWords(fileRole string, anchor, data json.RawMessage) (string, bool) {
	var a imageAnchor
	if json.Unmarshal(anchor, &a) != nil || a.Name == "" {
		return "", false
	}
	name := a.Name
	if fileRole != "" && fileRole != "image" {
		name += " (" + fileRole + ")"
	}
	var size []int
	if len(a.Size) == 2 && a.Size[0] >= 1 && a.Size[1] >= 1 {
		size = []int{int(a.Size[0]), int(a.Size[1])}
	}
	switch {
	case len(a.Point) == 2:
		return name + " at " + pointWords(a.Point, size), true
	case len(a.Rect) == 4 && size != nil:
		x1, y1, x2, y2 := pixelBox(a.Rect, size)
		return fmt.Sprintf("%s box %d,%d–%d,%d (%d×%d px)", name, x1, y1, x2, y2, x2-x1, y2-y1), true
	case len(a.Rect) == 4:
		return name + " from " + boxWords(a.Rect, nil), true
	case a.Screenshot != nil && len(a.Screenshot.Image) == 2:
		words := fmt.Sprintf("%s screenshot %d×%d", name, a.Screenshot.Image[0], a.Screenshot.Image[1])
		if a.View != nil && len(a.View.Rect) == 4 {
			words += " of " + boxWords(a.View.Rect, size)
		}
		return words + imagePinWords(data, size), true
	}
	return "", false
}

// pointWords is a point on a picture of size (nil: unknown) in pixels, as
// 1203,880, else in percent, as 37.5%, 42%.
func pointWords(p []float64, size []int) string {
	if size == nil {
		return percent(p[0]) + ", " + percent(p[1])
	}
	return fmt.Sprintf("%d,%d", min(pixel(p[0], size[0]), size[0]-1), min(pixel(p[1], size[1]), size[1]-1))
}

// boxWords is a box [x, y, w, h] on a picture of size (nil: unknown) from
// its top left to its bottom right corner, in pixels, as 1000,700–1600,1086,
// else in percent, as 30%, 40% to 45%, 52%.
func boxWords(r []float64, size []int) string {
	if size == nil {
		return fmt.Sprintf("%s, %s to %s, %s", percent(r[0]), percent(r[1]), percent(r[0]+r[2]), percent(r[1]+r[3]))
	}
	x1, y1, x2, y2 := pixelBox(r, size)
	return fmt.Sprintf("%d,%d–%d,%d", x1, y1, x2, y2)
}

// pixelBox is a box [x, y, w, h] on a picture of size in pixels: its top
// left corner and the corner past its bottom right.
func pixelBox(r []float64, size []int) (x1, y1, x2, y2 int) {
	return pixel(r[0], size[0]), pixel(r[1], size[1]), pixel(r[0]+r[2], size[0]), pixel(r[1]+r[3], size[1])
}

// pixel is the pixel at f, from 0 to 1, across n pixels: floor(f · n),
// where a value a rounding error short of a pixel's edge is that pixel.
func pixel(f float64, n int) int {
	return int(math.Floor(f*float64(n) + edge))
}

// imagePinWords are a picture's Screenshot's pins from its comment's data,
// after a comma, each by its number at its spot on a picture of size (nil:
// unknown) or off the picture; "" for none.
func imagePinWords(data json.RawMessage, size []int) string {
	var marks struct {
		Pins []struct {
			N   int `json:"n"`
			Pin *struct {
				Point []float64 `json:"point"`
			} `json:"pin"`
		} `json:"pins"`
	}
	if json.Unmarshal(data, &marks) != nil || len(marks.Pins) == 0 {
		return ""
	}
	pins := make([]string, len(marks.Pins))
	for i, p := range marks.Pins {
		pins[i] = strconv.Itoa(cmp.Or(p.N, i+1)) + " off the picture"
		if p.Pin != nil && len(p.Pin.Point) == 2 {
			pins[i] = strconv.Itoa(cmp.Or(p.N, i+1)) + " at " + pointWords(p.Pin.Point, size)
		}
	}
	return pinList(pins)
}

// pinList is a Screenshot's pins in words after a comma, how many and
// each, as ", 2 pins: 1 at 25%, 40%, 2 off the frame"; "" for none.
func pinList(pins []string) string {
	if len(pins) == 0 {
		return ""
	}
	noun := "pins"
	if len(pins) == 1 {
		noun = "pin"
	}
	return fmt.Sprintf(", %d %s: %s", len(pins), noun, strings.Join(pins, ", "))
}

// percent is a fraction of 1 in percent, to a tenth.
func percent(f float64) string {
	return strconv.FormatFloat(math.Round(f*1000)/10, 'f', -1, 64) + "%"
}

// RootData is the data of a thread's root comment, which AnchorWords reads
// for a Screenshot's pins; nil for a thread without comments.
func RootData(th api.Thread) json.RawMessage {
	if len(th.Comments) == 0 {
		return nil
	}
	return th.Comments[0].Data
}

// AdjustApply is what an Adjust (a model anchor's adjust) asks an agent to
// apply in Blender (modelanchor.Adjust.Apply); "" for another anchor.
func AdjustApply(anchor json.RawMessage) string {
	a, err := modelanchor.Parse(anchor)
	if err != nil || a.Adjust == nil {
		return ""
	}
	return a.Adjust.Apply()
}

// PlacementWords is where th stands on the version it was placed on
// (Thread.Placement and PlacedOn) in words, by its anchor's kind: current;
// a picture's note outdated (the picture changed there) or not known; a
// video's or a sound's moved to the frames or times where the same frames
// or sound sit (movedMediaWords), outdated (they changed there) or not
// known (their frames or sounds not compared); a
// passage's note current or moved with its passage, with the lines it is
// on now when it is elsewhere (nowLines), outdated (it is not found as it
// was) or not known; a model note outdated (its mesh changed since the note) or not known
// yet; a scene note moved with the prop it is on (scene.Anchor.PropID) or
// else with the path, outdated (its spot cannot be matched on that
// version's draw list, which may be missing, so no change is claimed) or
// not known (a draw list cannot be read); "" for a thread with nothing to
// place.
func PlacementWords(th api.Thread) string {
	var head struct {
		Kind string `json:"kind"`
	}
	_ = json.Unmarshal(th.Anchor, &head) // none, or not an object: no kind
	scene := head.Kind == "scene"
	switch on := th.PlacedOn; {
	case head.Kind == "text" && th.Placement == placedCurrent:
		return fmt.Sprintf("Current on v%d", on) + nowLines(th.Anchor, th.PlacedAnchor)
	case th.Placement == placedCurrent:
		return fmt.Sprintf("Current on v%d", on)
	case head.Kind == "image" && th.Placement == placedOutdated:
		return fmt.Sprintf("Outdated on v%d: the picture changed there since the note", on)
	case head.Kind == "image" && th.Placement == placedUnknown:
		return fmt.Sprintf("Unknown on v%d: the pictures are not compared yet", on)
	case (head.Kind == "video" || head.Kind == "audio") && th.Placement == placedMoved:
		return movedMediaWords(head.Kind, on, th.PlacedAnchor)
	case head.Kind == "video" && th.Placement == placedOutdated:
		return fmt.Sprintf("Outdated on v%d: the frames changed there since the note", on)
	case head.Kind == "audio" && th.Placement == placedOutdated:
		return fmt.Sprintf("Outdated on v%d: the sound changed there since the note", on)
	case head.Kind == "video" && th.Placement == placedUnknown:
		return fmt.Sprintf("Unknown on v%d: the frames are not compared yet", on)
	case head.Kind == "audio" && th.Placement == placedUnknown:
		return fmt.Sprintf("Unknown on v%d: the sounds are not compared yet", on)
	case head.Kind == "text" && th.Placement == placedMoved:
		return fmt.Sprintf("Moved on v%d%s: the passage moved, and the note with it", on, nowLines(th.Anchor, th.PlacedAnchor))
	case head.Kind == "text" && th.Placement == placedOutdated:
		return fmt.Sprintf("Outdated on v%d: the passage is not in that version as it was", on)
	case head.Kind == "text" && th.Placement == placedUnknown:
		return fmt.Sprintf("Unknown on v%d: the passage is not looked for yet", on)
	case th.Placement == placedMoved && onProp(th.Anchor):
		return fmt.Sprintf("Moved on v%d: the prop it is on moved, and the note with it", on)
	case th.Placement == placedMoved:
		return fmt.Sprintf("Moved on v%d: the path moved, and the note's spot with it", on)
	case th.Placement == placedOutdated && scene:
		return fmt.Sprintf("Outdated on v%d: the note's spot cannot be matched on that version's draw list, or the draw list is missing", on)
	case th.Placement == placedOutdated:
		return fmt.Sprintf("Outdated on v%d: the mesh changed since the note", on)
	case th.Placement == placedUnknown && scene:
		return fmt.Sprintf("Unknown on v%d: a draw list cannot be read", on)
	case th.Placement == placedUnknown:
		return fmt.Sprintf("Unknown on v%d: the model's stats are pending, or the note names no mesh", on)
	}
	return ""
}

// QuoteWords are a passage's quote in full under a thread's spot in words,
// which cuts it: "Quote, as the source has it:", then each line of the
// source after "> "; "" for a thread on anything else.
func QuoteWords(th api.Thread) string {
	return quoted("Quote, as the source has it:", quoteOf(th.Anchor))
}

// SourceThereWords are a passage's source where it was found on the
// version the thread is placed on, as QuoteWords puts it, under "Its source
// there:", when it reads otherwise there (a moved passage, reworded); ""
// for any other thread.
func SourceThereWords(th api.Thread) string {
	if now := quoteOf(th.PlacedAnchor); now != quoteOf(th.Anchor) {
		return quoted("Its source there:", now)
	}
	return ""
}

// quoteOf is the quote of a passage's anchor, the passage's exact source;
// "" for any other anchor.
func quoteOf(anchor json.RawMessage) string {
	var a struct {
		Kind  string `json:"kind"`
		Quote string `json:"quote"`
	}
	if json.Unmarshal(anchor, &a) != nil || a.Kind != "text" {
		return ""
	}
	return a.Quote
}

// quoted is source under head, each of its lines after "> "; "" for none.
func quoted(head, source string) string {
	if source == "" {
		return ""
	}
	return head + "\n> " + strings.ReplaceAll(source, "\n", "\n> ")
}

// nowLines is where a passage placed at another place of the version
// (PlacedAnchor) is now, as ", now lines 130–132" or ", now line 7"; ""
// for one where it was, or on the lines its anchor names.
func nowLines(anchor, placed json.RawMessage) string {
	now := passageLines(placed)
	if now == nil || slices.Equal(now, passageLines(anchor)) {
		return ""
	}
	return ", now " + linesWords(now)
}

// passageLines are the first and last line a passage's anchor names; nil
// for an anchor that names none.
func passageLines(anchor json.RawMessage) []int {
	var a struct {
		Lines []int `json:"lines"`
	}
	if json.Unmarshal(anchor, &a) != nil || len(a.Lines) != 2 {
		return nil
	}
	return a.Lines
}

// linesWords are a passage's first and last line, as "lines 120–122", or
// "line 7" for one line.
func linesWords(lines []int) string {
	if lines[0] == lines[1] {
		return fmt.Sprintf("line %d", lines[0])
	}
	return fmt.Sprintf("lines %d–%d", lines[0], lines[1])
}

// onProp is whether a scene anchor is on a prop, which scene.Reanchor
// carries with the prop, not with the path.
func onProp(anchor json.RawMessage) bool {
	a, err := scene.ParseAnchor(anchor)
	return err == nil && a.PropID() != ""
}

// AttachmentWords names an attachment in a thread's words: by its name
// (meta.name), when it has one, and its role, such as "notes.txt
// (attachment)"; else by its role, such as "screenshot".
func AttachmentWords(a api.Attachment) string {
	var meta struct {
		Name string `json:"name"`
	}
	if json.Unmarshal(a.Meta, &meta) != nil || meta.Name == "" {
		return a.Role
	}
	return meta.Name + " (" + a.Role + ")"
}

// CroppedNote tells whether a note's anchor is a point or a rectangle on a
// picture, which Spiffa crops the picture around (Preview), so that MCP and
// spiffa threads name its picture as a crop by the anchor alone, also when
// the crop cannot be had.
func CroppedNote(anchor json.RawMessage) bool {
	var a struct {
		Kind  string    `json:"kind"`
		Point []float64 `json:"point"`
		Rect  []float64 `json:"rect"`
	}
	return json.Unmarshal(anchor, &a) == nil && a.Kind == "image" && (len(a.Point) == 2 || len(a.Rect) == 4)
}

// CropNoteWords name Spiffa's crop of a note on a spot of a picture when the
// part it shows is not known, as when the crop could not be had.
const CropNoteWords = "crop of the picture around the note"

// CropFailedWords say that Spiffa could not make a note's crop.
const CropFailedWords = "Spiffa could not make it"

// CropWords name Spiffa's crop of a note on a spot of a picture by the part
// of the picture it shows (api.Preview.Px, [x, y, w, h]), from its top
// left pixel to the corner past its bottom right, as "crop of the picture
// at 744,1744–1256,2256 around the note".
func CropWords(px [4]int) string {
	return fmt.Sprintf("crop of the picture at %d,%d–%d,%d around the note", px[0], px[1], px[0]+px[2], px[1]+px[3])
}

// MediaPictureWords name Spiffa's picture of a note on a video or a sound
// (Preview's framePreview, soundPreview): the first frame of its range,
// cut frameWidth px wide from the playable copy, as "Frame 120 of the
// playable copy, 1280 px wide"; or the sound around its range
// (audioRange), its range and its band outlined, as "Picture of the sound
// from 00:01.250 to 00:03.250, the note's range and band outlined". ""
// for a Screenshot, which is its own picture, and for any other anchor.
func MediaPictureWords(th api.Thread) string {
	if a, err := media.ParseVideoAnchor(th.Anchor); err == nil && a.Screenshot == nil {
		return fmt.Sprintf("Frame %d of the playable copy, %d px wide", a.Frames[0], frameWidth)
	}
	if a, err := media.ParseAudioAnchor(th.Anchor); err == nil && a.Screenshot == nil {
		start, end := audioRange(a)
		outlined := "range"
		if a.Low != nil {
			outlined = "range and band"
		}
		return fmt.Sprintf("Picture of the sound from %s to %s, the note's %s outlined", media.Timecode(start), media.Timecode(end), outlined)
	}
	return ""
}

// LoudnessWords are a sound's loudness on version n (MediaStats), for
// agents, who hear nothing: its integrated loudness and true peak once
// measured, as "Integrated −14.2 LUFS, true peak −1.0 dBTP on v4", with
// a dash for a value there is none of, as of silence; or that it is being
// measured, that Spiffa could not measure it and why, or that the file has
// no sound.
func LoudnessWords(stats api.MediaStats, n int) string {
	switch stats.State {
	case "failed":
		return fmt.Sprintf("Loudness on v%d: Spiffa could not measure it: %s", n, stats.Error)
	case "done":
	default:
		return fmt.Sprintf("Loudness on v%d: being measured", n)
	}
	var s media.Stats
	if err := json.Unmarshal(stats.Stats, &s); err != nil {
		return fmt.Sprintf("Loudness on v%d: Spiffa could not read it: %v", n, err)
	}
	if s.Audio == nil {
		return fmt.Sprintf("No sound track on v%d", n)
	}
	return fmt.Sprintf("Integrated %s, true peak %s on v%d", level(s.Audio.Integrated, "LUFS"), level(s.Audio.TruePeak, "dBTP"), n)
}

// level is a loudness to a tenth in its unit, with a true minus sign, as
// −14.2 LUFS; a dash for none.
func level(v *float64, unit string) string {
	if v == nil {
		return "—"
	}
	tenths := math.Round(*v * 10)
	if tenths == 0 {
		tenths = 0 // no −0.0
	}
	return strings.Replace(strconv.FormatFloat(tenths/10, 'f', 1, 64), "-", "−", 1) + " " + unit
}

// videoWords is a note on a video: the time of its first frame, and of
// its last when it spans more, with their numbers at their rate, as
// 00:05.000–00:07.458 (frames 120–179 at 24 fps); then its point or its box
// on the frame in percent, or for a Screenshot its size before them and its
// pins from the root comment's data, each at its point or off the frame;
// on its file of the thread's role, and the file's name when it has one.
func videoWords(fileRole string, anchor, data json.RawMessage) (string, bool) {
	a, err := media.ParseVideoAnchor(anchor)
	if err != nil {
		return "", false
	}
	words := framesWords(a)
	switch {
	case a.Point != nil:
		words += ", at " + pointWords(a.Point, nil)
	case a.Rect != nil:
		words += ", from " + boxWords(a.Rect, nil)
	case a.Screenshot != nil:
		var marks struct {
			Pins []struct {
				N   int `json:"n"`
				Pin *struct {
					Point []float64 `json:"point"`
				} `json:"pin"`
			} `json:"pins"`
		}
		_ = json.Unmarshal(data, &marks) // none, or not its shape: no pins
		pins := make([]string, len(marks.Pins))
		for i, p := range marks.Pins {
			pins[i] = strconv.Itoa(cmp.Or(p.N, i+1)) + " off the frame"
			if p.Pin != nil && len(p.Pin.Point) == 2 {
				pins[i] = strconv.Itoa(cmp.Or(p.N, i+1)) + " at " + pointWords(p.Pin.Point, nil)
			}
		}
		words = fmt.Sprintf("screenshot %d×%d of %s%s", a.Screenshot.Image[0], a.Screenshot.Image[1], words, pinList(pins))
	}
	return onNamedFile(words, fileRole, a.Name), true
}

// framesWords are a note's frames on a video, their time and numbers at
// their rate: 00:05.000–00:07.458 (frames 120–179 at 24 fps), or
// 00:05.000 (frame 120 at 24 fps).
func framesWords(a media.VideoAnchor) string {
	first, last, rate := a.Frames[0], a.Frames[1], *a.Rate
	if last == first {
		return fmt.Sprintf("%s (frame %d at %s fps)", media.Timecode(rate.Seconds(first)), first, rate)
	}
	return fmt.Sprintf("%s–%s (frames %d–%d at %s fps)", media.Timecode(rate.Seconds(first)), media.Timecode(rate.Seconds(last)), first, last, rate)
}

// timesWords are a note's time on a sound, or its time range: 00:12.000,
// or 00:12.000–00:14.500.
func timesWords(a media.AudioAnchor) string {
	if a.End == nil {
		return media.Timecode(*a.Start)
	}
	return media.Timecode(*a.Start) + "–" + media.Timecode(*a.End)
}

// movedMediaWords are where a note on a video or a sound moved to on
// version on, its placed anchor's frames or times; "" for an anchor of
// neither.
func movedMediaWords(kind string, on int, placed json.RawMessage) string {
	if a, err := media.ParseVideoAnchor(placed); kind == "video" && err == nil {
		return fmt.Sprintf("Moved on v%d to %s: the same frames sit there", on, framesWords(a))
	}
	if a, err := media.ParseAudioAnchor(placed); kind == "audio" && err == nil {
		return fmt.Sprintf("Moved on v%d to %s: the same sound sits there", on, timesWords(a))
	}
	return ""
}

// audioWords is a note on a sound: its time, or its time range, in
// [h:]mm:ss.mmm, with its band in Hz, as 00:12.000–00:14.500, 200–800 Hz;
// then a Screenshot's pins from the root comment's data, each at its time
// and its pitch when it has one, or off the sound; on its file of the
// thread's role, and the file's name when it has one.
func audioWords(fileRole string, anchor, data json.RawMessage) (string, bool) {
	a, err := media.ParseAudioAnchor(anchor)
	if err != nil {
		return "", false
	}
	words := timesWords(a)
	if a.Low != nil {
		words += fmt.Sprintf(", %s–%s Hz", hz(*a.Low), hz(*a.High))
	}
	if a.Screenshot != nil {
		var marks struct {
			Pins []struct {
				N   int `json:"n"`
				Pin *struct {
					Time *float64 `json:"time"`
					Hz   *float64 `json:"hz"`
				} `json:"pin"`
			} `json:"pins"`
		}
		_ = json.Unmarshal(data, &marks) // none, or not its shape: no pins
		pins := make([]string, len(marks.Pins))
		for i, p := range marks.Pins {
			n := strconv.Itoa(cmp.Or(p.N, i+1))
			switch {
			case p.Pin == nil || p.Pin.Time == nil:
				pins[i] = n + " off the sound"
			case p.Pin.Hz != nil:
				pins[i] = n + " " + media.Timecode(*p.Pin.Time) + " at " + hz(*p.Pin.Hz) + " Hz"
			default:
				pins[i] = n + " " + media.Timecode(*p.Pin.Time)
			}
		}
		words += pinList(pins)
	}
	return onNamedFile(words, fileRole, a.Name), true
}

// hz is a pitch in Hz, as short as it reads: 1200, 82.5.
func hz(f float64) string {
	return strconv.FormatFloat(f, 'f', -1, 64)
}

// onNamedFile is words about a spot on the file of the role (onFile), with
// the file's name after it when it has one: "on its mix:today file
// near.wav".
func onNamedFile(words, fileRole, name string) string {
	switch {
	case name == "":
		return onFile(words, fileRole)
	case fileRole == "":
		return words + " on its file " + name
	}
	return onFile(words, fileRole) + " " + name
}

// textWords is a passage of a text: its file's name (a code review's
// file's path), its lines, the side of the diff and the commit of a code
// review's, its section, then its quote on one line, cut to maxQuote
// characters, as plan.md lines 120–122, §6.4 "…" or docs/x.md lines 12–13
// (new) at 3f2a9c1, §2 "…". What the anchor does not hold yet is left out.
func textWords(anchor json.RawMessage) (string, bool) {
	var a struct {
		Name    string  `json:"name"`
		Path    string  `json:"path"`
		Side    string  `json:"side"`
		SHA     string  `json:"sha"`
		Quote   *string `json:"quote"`
		Lines   []int   `json:"lines"`
		Section string  `json:"section"`
	}
	if json.Unmarshal(anchor, &a) != nil || a.Quote == nil {
		return "", false
	}
	var head []string
	if file := cmp.Or(a.Name, a.Path); file != "" {
		head = append(head, file)
	}
	if len(a.Lines) == 2 {
		head = append(head, linesWords(a.Lines))
	}
	if a.Path != "" && a.Side != "" {
		head = append(head, "("+a.Side+")")
	}
	if a.SHA != "" {
		head = append(head, "at "+a.SHA[:min(7, len(a.SHA))])
	}
	words := strings.Join(head, " ")
	if section := sectionWords(a.Section); section != "" {
		words = strings.TrimPrefix(words+", "+section, ", ")
	}
	quote := strings.Join(strings.Fields(*a.Quote), " ")
	if runes := []rune(quote); len(runes) > maxQuote {
		quote = string(runes[:maxQuote-1]) + "…"
	}
	return strings.TrimPrefix(words+` "`+quote+`"`, " "), true
}

// maxSection is the most characters of a section's heading its words show.
const maxSection = 40

// numbered is a heading that starts with its number, such as 6.4 or 3.
var numbered = regexp.MustCompile(`^(\d+(?:\.\d+)*)\.?(?:\s|$)`)

// sectionWords is a passage's section in words: § and its heading's
// number when the heading starts with one, as §6.4, else § and the heading
// quoted, cut to maxSection characters; "" for none.
func sectionWords(heading string) string {
	heading = strings.Join(strings.Fields(heading), " ")
	if heading == "" {
		return ""
	}
	if m := numbered.FindStringSubmatch(heading); m != nil {
		return "§" + m[1]
	}
	if runes := []rune(heading); len(runes) > maxSection {
		heading = string(runes[:maxSection-1]) + "…"
	}
	return `§"` + heading + `"`
}

// FeedbackWords says what the owner did, which a wait for feedback gives:
// started or replied on a thread, gave a verdict, or picked a file, on
// which asset and version, with the page's address on base, such as
// http://127.0.0.1:7531, and what the owner wrote with a verdict or a pick;
// or allowed or denied a request, and what it does; or changed an asset's entry in
// assets.json. A write of assets.json the owner's act made follows on a
// line of its own, such as "assets.json updated in <folder>: commit it
// with your work".
func FeedbackWords(base string, f api.Feedback) string {
	words := feedbackLine(base, f)
	if f.AssetsFile != nil {
		words += "\n" + f.AssetsFile.Message
	}
	return words
}

// feedbackLine is the feedback f as FeedbackWords has it, but for the
// write of assets.json.
func feedbackLine(base string, f api.Feedback) string {
	e := f.Event
	on := fmt.Sprintf("%s v%d", e.Asset, e.Version)
	switch {
	case f.Request != nil:
		return fmt.Sprintf("The owner %s request %s: %s.", f.Request.Status, id8(f.Request.ID), f.Request.What)
	case e.Type == "thread.created" || e.Type == "comment.created":
		did := "started"
		if e.Type == "comment.created" {
			did = "replied on"
		}
		if f.Thread == nil {
			return fmt.Sprintf("The owner %s thread %s on %s, which was deleted since.", did, e.Thread, on)
		}
		return fmt.Sprintf("The owner %s thread %s on %s.", did, e.Thread, on)
	case f.Verdict != nil:
		did := "approved"
		switch f.Verdict.Value {
		case "changes_requested":
			did = "requested changes on"
		case "declined":
			did = "declined"
		}
		return withBody(fmt.Sprintf("The owner %s %s: %s", did, on, api.AssetURL(base, e.Handle, e.Asset, e.Version)), f.Verdict.Body)
	case f.Pick != nil && f.File != nil:
		return withBody(fmt.Sprintf("The owner picked %s (%s) of %s: %s", f.File.Name, f.File.Role, on, api.AssetURL(base, e.Handle, e.Asset, e.Version)), f.Pick.Body)
	case e.Type == "assets.written" && e.Asset == "":
		return "The owner wrote the project's first assets.json."
	case e.Type == "assets.written":
		return fmt.Sprintf("The owner changed %s's entry in assets.json: %s", e.Asset, api.AssetURL(base, e.Handle, e.Asset, 0))
	}
	return fmt.Sprintf("The owner gave feedback on %s (%s): %s", on, e.Type, api.AssetURL(base, e.Handle, e.Asset, e.Version))
}

// VersionLine is a version as one line, as spiffa versions and get_asset
// list an asset's versions: its number and status, marked (draft) or
// (withdrawn), then its author (an imported version has none), created
// (its time as the reader shows it), its label and the first line of its
// note, each after " · " when it has one.
func VersionLine(v api.VersionBrief, created string) string {
	line := fmt.Sprintf("v%d %s", v.Number, v.Status)
	switch {
	case v.Draft:
		line += " (draft)"
	case v.Withdrawn:
		line += " (withdrawn)"
	}
	note, _, _ := strings.Cut(v.Note, "\n")
	for _, part := range []string{v.Author, created, v.Label, note} {
		if part != "" {
			line += " · " + part
		}
	}
	return line
}

// RequestLine is a request on one line, as spiffa requests and list_requests
// list it: the start of its id, its status, what it does, the agent who
// asked and when, then its reason, quoted, when it has one.
func RequestLine(r api.Request) string {
	line := fmt.Sprintf("%s  %s  %s  by %s at %s", id8(r.ID), r.Status, r.What, r.Agent, r.Created)
	if r.Reason != "" {
		line += fmt.Sprintf("  %q", r.Reason)
	}
	return line
}

// RequestsText is requests as spiffa requests and list_requests list them,
// a RequestLine each; with none, that none waits for the owner, or for the
// list of every request (all) that there is none yet.
func RequestsText(list []api.Request, all bool) string {
	if len(list) == 0 && all {
		return "No requests yet."
	}
	if len(list) == 0 {
		return "No requests are waiting for the owner."
	}
	lines := make([]string, len(list))
	for i, r := range list {
		lines[i] = RequestLine(r)
	}
	return strings.Join(lines, "\n")
}

// AskedWords tells an agent of the request it filed: its id and its row in
// the Requests view, and the pending request it replaced, if any.
func AskedWords(r api.Request) string {
	words := fmt.Sprintf("Asked the owner: request %s · %s", id8(r.ID), r.URL)
	if r.Replaced != "" {
		words += fmt.Sprintf("\nIt replaces request %s, which was pending.", id8(r.Replaced))
	}
	return words
}

// id8 is the start of an id that names it in words: its first 8
// characters.
func id8(id string) string {
	return id[:min(8, len(id))]
}

// withBody is line, then what the owner wrote with it, when anything.
func withBody(line, body string) string {
	if strings.TrimSpace(body) == "" {
		return line
	}
	return line + "\n" + body
}

// WithRemote is a page's local link, then, while remote access is up,
// " · remote:" and its remote link, as the answers that carry a link give
// it.
func WithRemote(l api.Links) string {
	if l.Remote == "" {
		return l.Local
	}
	return l.Local + " · remote: " + l.Remote
}

// LinkLines are a page's links as get_link and spiffa url give them: the
// local one, then the remote one, which only paired devices open, or why
// there is none.
func LinkLines(l api.LinkAnswer) string {
	remote := l.Why
	if l.Remote != "" {
		remote = l.Remote + " (paired devices only)"
	}
	return "Local: " + l.Local + "\nRemote: " + remote
}

// UIZoneWords are the UI zones of version n's video files (media.UIZones),
// for agents, who see no guide: each file of role and name (any when "")
// that has them, as "UI zones of video (clip.mp4) on v3, …:" with a line
// per zone, "- caption: left 5% to right 95%, top 80% to bottom 95%", each
// edge in percent of the frame from its top left; "" when none has.
func UIZoneWords(files []api.File, n int, role, name string) string {
	var parts []string
	for _, f := range files {
		if !strings.HasPrefix(f.MIME, "video/") || (role != "" && f.Role != role) || (name != "" && f.Name != name) {
			continue
		}
		zones, err := media.UIZones(f.Meta)
		if err != nil || len(zones) == 0 {
			continue // a publish refuses zones Spiffa cannot read
		}
		lines := []string{fmt.Sprintf("UI zones of %s (%s) on v%d, read from the project's source, as parts of the frame from its top left:", f.Role, f.Name, n)}
		for _, z := range zones {
			lines = append(lines, fmt.Sprintf("- %s: left %s to right %s, top %s to bottom %s", z.Name, percent(z.Left), percent(z.Right), percent(z.Top), percent(z.Bottom)))
		}
		parts = append(parts, strings.Join(lines, "\n"))
	}
	return strings.Join(parts, "\n")
}
