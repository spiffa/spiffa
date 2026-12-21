package service

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	_ "image/jpeg" // a Screenshot imported as JPEG
	"image/png"
	"io"
	"log"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/spiffa/spiffa/internal/api"
	"github.com/spiffa/spiffa/internal/derive"
	"github.com/spiffa/spiffa/internal/media"
	"github.com/spiffa/spiffa/internal/modelanchor"
	"github.com/spiffa/spiffa/internal/scene"
	"github.com/spiffa/spiffa/internal/store"
)

// Spiffa's own pictures: the asset list's thumbnails, a note's preview, and
// crops of a Screenshot around its pins for agents. Spiffa draws a model and
// a scene in plain Three.js only (derive.Picture, derive.ScenePicture); a
// render profile's look comes only from the owner's browser.

// thumbOf is the hash of the thumbnail the asset list shows of version v of
// the asset slug of kind (api.AssetSummary.Thumb): the newest made of its
// picture (derive.Thumbnailed), of any rev and params, so the one of an
// earlier version of the same file shows while the latest's is made; ""
// for none. A scene's map is drawn from the version's address, so another
// version's or asset's map of the same draw list is another picture: the
// newest done map whose params name this version comes first, and the
// newest of any shows only while this version's is being made (sceneMap).
// Its use is noted at most once an hour (touch). A read that fails is
// logged: a thumbnail never fails the list.
func (s *Service) thumbOf(ctx context.Context, slug, kind string, v store.Version) string {
	failed := func(err error) string {
		if ctx.Err() == nil {
			log.Printf("the thumbnail of version %s: %v", v.ID, err)
		}
		return ""
	}
	versionFiles, err := derive.StoredFiles(ctx, s.st, v.ID)
	if err != nil {
		return failed(err)
	}
	f, recipe, ok := derive.Thumbnailed(kind, versionFiles)
	if !ok {
		return ""
	}
	var made *store.Derivative
	if recipe == derive.SceneMapRecipe {
		made, err = s.sceneMap(ctx, f.Hash, slug, v.Number)
	} else {
		made, err = s.st.NewestDone(ctx, f.Hash, recipe)
	}
	if err != nil {
		return failed(err)
	}
	if made == nil {
		return ""
	}
	s.touch(ctx, made.DerivativeKey)
	return made.Output
}

// sceneMap is the map of draw list source that version n of slug shows as
// its thumbnail: the newest done whose params name that version, of any
// rev; while none is done and one is queued or running, the newest done
// of any version, as a stale picture; else none (nil).
func (s *Service) sceneMap(ctx context.Context, source, slug string, n int) (*store.Derivative, error) {
	maps, err := s.st.DerivativesOf(ctx, source, derive.SceneMapRecipe)
	if err != nil {
		return nil, err
	}
	var own *store.Derivative
	making := false
	for i := range maps {
		var p derive.ScenePicture
		if json.Unmarshal(maps[i].Params, &p) != nil || p.Slug != slug || p.N != n {
			continue
		}
		switch maps[i].State {
		case "done":
			if own == nil || maps[i].Finished > own.Finished {
				own = &maps[i]
			}
		case "queued", "running":
			making = true
		}
	}
	if own != nil || !making {
		return own, nil
	}
	return s.st.NewestDone(ctx, source, derive.SceneMapRecipe)
}

// noteView is what a note's preview reads of its anchor
// (modelanchor.Anchor): the medium, the camera, and what the viewer showed.
type noteView struct {
	Kind   string              `json:"kind"`
	Camera *modelanchor.Camera `json:"camera"`
	View   *modelanchor.View   `json:"view"`
}

// threeLook is the look of a picture drawn in Spiffa's own Three.js.
var threeLook = json.RawMessage(`"three"`)

// look is what drew a picture the browser took for the note, in the panel
// it was written in: its render profile {id, build}, or Spiffa's Three.js
// (threeLook), which draws every scene; nil for a note on no model or
// scene.
func (a noteView) look() json.RawMessage {
	switch {
	case a.View != nil && a.View.Profile != nil:
		look, _ := json.Marshal(struct {
			ID    string `json:"id"`
			Build string `json:"build"`
		}{a.View.Profile.ID, a.View.Profile.Build}) // strings always marshal
		return look
	case a.Kind == "model" || a.Kind == "scene":
		return threeLook
	}
	return nil
}

// override is the override view the note's viewer showed, as the viewer's
// o names it; "" for the look.
func (a noteView) override() string {
	var o string
	if a.View == nil || json.Unmarshal(a.View.Override, &o) != nil || o == "none" {
		return ""
	}
	return o
}

// lens is a note's camera as the viewer's cam takes it, from its place,
// target, field of view and height: its position, target and field of
// view, in metres and degrees; an orthographic one without a field of view
// gets the one that shows its height at the target, as the viewer's camera
// rig does. False for a camera with neither.
func lens(position, target []float64, fov, height *float64) ([]float64, bool) {
	if len(position) != 3 || len(target) != 3 {
		return nil, false
	}
	var degrees float64
	switch distance := math.Hypot(math.Hypot(position[0]-target[0], position[1]-target[1]), position[2]-target[2]); {
	case fov != nil:
		degrees = *fov
	case height != nil && distance > 0:
		degrees = 2 * math.Atan(*height/2/distance) * 180 / math.Pi
	default:
		return nil, false
	}
	return append(append(slices.Clone(position), target...), degrees), true
}

// shotCam is a model note's camera (lens) in the words of the viewer's cam.
func shotCam(c modelanchor.Camera) (string, bool) {
	cam, ok := lens(c.Position, c.Target, c.FOV, c.Height)
	if !ok {
		return "", false
	}
	words := make([]string, len(cam))
	for i, v := range cam {
		words[i] = strconv.FormatFloat(v, 'f', -1, 64)
	}
	return strings.Join(words, ","), true
}

// Preview is the picture of a thread's note (api.Preview), the thread
// given by its id or a prefix of it: on a picture, the crop of its point or
// rect (pictureCrop); else its first comment's Screenshot, else its pin's
// preview, taken in the browser that wrote the note, from the panel it was
// written in (noteView.look), which a note on a picture, a video or a
// sound never serves, as Spiffa's picture shows its pixels; else Spiffa's
// shot from the note's camera (shot, sceneShot), or its frame of a video
// (framePreview) or picture of a sound (soundPreview); else none.
func (s *Service) Preview(ctx context.Context, threadID string) (api.Preview, error) {
	th, err := s.st.FindThread(ctx, threadID)
	if err != nil {
		return api.Preview{}, err
	}
	var a noteView
	_ = json.Unmarshal(th.Anchor, &a) // none, or another medium's: no look and no camera
	attachedRoles := []string{"screenshot", "preview"}
	switch a.Kind {
	case "image":
		if p, ok, err := s.pictureCrop(ctx, th); err != nil || ok {
			return p, err
		}
		attachedRoles = []string{"screenshot"}
	case "video", "audio":
		attachedRoles = []string{"screenshot"}
	}
	if len(th.Comments) > 0 {
		attached := th.Comments[0].Attachments
		for _, role := range attachedRoles {
			if i := slices.IndexFunc(attached, func(at store.Attachment) bool { return at.Role == role }); i >= 0 {
				return api.Preview{State: "done", Hash: attached[i].Hash, Look: a.look()}, nil
			}
		}
	}
	switch a.Kind {
	case "scene":
		return s.sceneShot(ctx, th)
	case "video":
		return s.framePreview(ctx, th)
	case "audio":
		return s.soundPreview(ctx, th)
	}
	return s.shot(ctx, th, a)
}

// frameWidth is how wide a frame is cut as a note's preview.
const frameWidth = 1280

// framePreview is the preview of a note on a video without a Screenshot:
// the first frame of its range, cut frameWidth px wide from the proxy of
// the file it is on (derive.FrameRecipe), asked for on the first look and
// noted as used on each once made. While the proxy is not made, as when a
// collection dropped it, it is asked for (derive.Queue.Shown) and the
// preview is as the proxy is. A note on a file its version no longer
// holds (purged or missing) has none.
func (s *Service) framePreview(ctx context.Context, th store.Thread) (api.Preview, error) {
	a, err := media.ParseVideoAnchor(th.Anchor)
	if err != nil || s.derive == nil {
		return api.Preview{State: "none"}, nil
	}
	f, ok, err := s.noteMediaFile(ctx, th, a.Name, "video")
	if err != nil || !ok {
		return api.Preview{State: "none"}, err
	}
	proxy, err := s.derive.Shown(ctx, derive.FileRequest(derive.ProxyRecipe, f, th.AssetID))
	if err != nil {
		return api.Preview{}, err
	}
	if proxy.State != "done" {
		return api.Preview{State: proxy.State}, nil
	}
	return s.shown(ctx, derive.Request{Source: proxy.Output, Recipe: derive.FrameRecipe, Params: derive.Frame{Frame: a.Frames[0], Width: frameWidth},
		AssetID: th.AssetID, VersionID: th.VersionID}, nil)
}

// soundPreview is the preview of a note on a sound without a Screenshot:
// Spiffa's picture of its range (audioRange) and band (audioBand) of the
// file it is on (derive.AudioShotRecipe), asked for on the first look and
// noted as used on each once made; none for a note on a file its version
// no longer holds.
func (s *Service) soundPreview(ctx context.Context, th store.Thread) (api.Preview, error) {
	a, err := media.ParseAudioAnchor(th.Anchor)
	if err != nil || s.derive == nil {
		return api.Preview{State: "none"}, nil
	}
	f, ok, err := s.noteMediaFile(ctx, th, a.Name, "audio")
	if err != nil || !ok {
		return api.Preview{State: "none"}, err
	}
	start, end := audioRange(a)
	low, high := audioBand(a)
	return s.shown(ctx, derive.Request{Source: f.Hash, Recipe: derive.AudioShotRecipe, Params: derive.AudioShot{Start: start, End: end, Low: low, High: high},
		AssetID: th.AssetID, VersionID: th.VersionID}, nil)
}

// noteMediaFile is the video or sound file (medium) a note was written on
// (mediaFileOf); false when its version no longer holds it, or never held
// it as the anchor names it.
func (s *Service) noteMediaFile(ctx context.Context, th store.Thread, name, medium string) (store.File, bool, error) {
	f, err := s.mediaFileOf(ctx, store.Version{ID: th.VersionID, AssetID: th.AssetID, Number: th.Version}, th.FileRole, name, medium)
	switch {
	case errors.Is(err, store.ErrInvalid):
		return f, false, nil
	case err != nil:
		return f, false, err
	}
	return f, f.Hash != "", nil
}

// shot is the preview of a note on a model without a picture: Spiffa's shot
// from its camera (derive.ModelShotRecipe) of the file of its version that
// the viewer showed (the anchor's view.role, else the thread's), a model,
// in plain Three.js, asked for on the first look and noted as used on each
// once made. A model with a light copy is drawn from the copy, once it is
// made; until then the preview is as the copy is. A note without a camera,
// or on a file its version lacks, has none.
func (s *Service) shot(ctx context.Context, th store.Thread, a noteView) (api.Preview, error) {
	none := api.Preview{State: "none"}
	if a.Kind != "model" || a.Camera == nil || s.derive == nil {
		return none, nil
	}
	cam, ok := shotCam(*a.Camera)
	if !ok {
		return none, nil
	}
	role := cmp.Or(th.FileRole, "model")
	if a.View != nil && a.View.Role != "" {
		role = a.View.Role
	}
	versionFiles, err := derive.StoredFiles(ctx, s.st, th.VersionID)
	if err != nil {
		return api.Preview{}, err
	}
	i := slices.IndexFunc(versionFiles, func(f store.File) bool { return f.Role == role && derive.IsModel(f) })
	if i < 0 {
		return none, nil
	}
	f := versionFiles[i]
	picture := derive.Picture{Handle: th.AssetHandle, Slug: th.AssetSlug, N: th.Version, Role: role, Size: derive.ShotSize, Cam: cam, O: a.override(),
		Ortho: a.Camera.Projection == "orthographic"}
	if s.derive.ViewCopied(f) {
		view, err := s.derive.Shown(ctx, derive.FileRequest(derive.ViewCopyRecipe, f, th.AssetID))
		if err != nil {
			return api.Preview{}, err
		}
		if view.State != "done" {
			return api.Preview{State: view.State, Look: threeLook}, nil
		}
		picture.Copy = true
	}
	return s.shown(ctx, derive.Request{Source: f.Hash, Recipe: derive.ModelShotRecipe, Params: picture,
		AssetID: th.AssetID, VersionID: th.VersionID}, threeLook)
}

// sceneShot is the preview of a note on a scene without a picture: Spiffa's
// shot from its camera (derive.SceneShotRecipe) of the draw list of its
// version that the viewer showed (the thread's file role, else the
// anchor's view.role, as the note is placed; else the version's first), in
// the mode it was made in (view.mode, else the camera's: map for an
// orthographic one), asked for on the first look and noted as used on each
// once made. Its cam is the camera's lens, and in Map its height, as the
// viewer's address keeps a map's camera. A note without a camera, or on a
// draw list that is missing, has none.
func (s *Service) sceneShot(ctx context.Context, th store.Thread) (api.Preview, error) {
	none := api.Preview{State: "none"}
	a, err := scene.ParseAnchor(th.Anchor)
	if err != nil || a.Camera == nil || s.derive == nil {
		return none, nil
	}
	c := a.Camera
	cam, ok := lens(c.Position, c.Target, c.Fov, c.Height)
	if !ok {
		return none, nil
	}
	mode, role := "3d", th.FileRole
	if c.Projection == "orthographic" {
		mode = "map"
	}
	if v := a.View; v != nil {
		mode, role = cmp.Or(v.Mode, mode), cmp.Or(role, v.Role)
	}
	if mode == "map" && c.Height != nil {
		cam = append(cam, *c.Height)
	}
	versionFiles, err := derive.StoredFiles(ctx, s.st, th.VersionID)
	if err != nil {
		return api.Preview{}, err
	}
	i := slices.IndexFunc(versionFiles, func(f store.File) bool { return derive.IsDrawList(f) && (role == "" || f.Role == role) })
	if i < 0 {
		return none, nil
	}
	f := versionFiles[i]
	return s.shown(ctx, derive.Request{Source: f.Hash, Recipe: derive.SceneShotRecipe, AssetID: th.AssetID, VersionID: th.VersionID,
		Params: derive.ScenePicture{Handle: th.AssetHandle, Slug: th.AssetSlug, N: th.Version, Role: f.Role, Size: derive.ShotSize, Mode: mode, Cam: cam}}, threeLook)
}

// shown is Spiffa's picture of a note as its preview, drawn in look (nil
// for none, threeLook for Spiffa's Three.js): asked for (r) when it never
// was, and its use noted once it is made.
func (s *Service) shown(ctx context.Context, r derive.Request, look json.RawMessage) (api.Preview, error) {
	d, err := s.derive.Request(ctx, r)
	if err != nil {
		return api.Preview{}, err
	}
	p := api.Preview{State: d.State, Look: look}
	if d.State == "done" {
		p.Hash = d.Output
		s.touch(ctx, d.DerivativeKey)
	}
	return p, nil
}

// Crop is a part of a Screenshot around one of its pins, for agents: Pin
// is the pin's number, PNG the part.
type Crop struct {
	Pin int
	PNG []byte
}

// cropSide is a crop's side in pixels, and maxCrops the most a thread
// gives.
const cropSide, maxCrops = 512, 4

// maxCropPixels is the most pixels a Screenshot may have to be cropped: a
// larger one is never decoded, as it would take more than 200 MB.
const maxCropPixels = 50_000_000

// TooLargeToCrop says why a Screenshot in CropPins' tooLarge has no crops.
var TooLargeToCrop = fmt.Sprintf("The screenshot is too large to crop (over %d megapixels): its pins have no crops", maxCropPixels/1_000_000)

// PinCrops are the crops of a thread's Screenshots around their pins
// (CropPins), from the pictures Spiffa stores.
func (s *Service) PinCrops(ctx context.Context, th api.Thread) (crops []Crop, tooLarge []string, err error) {
	return CropPins(ctx, th, func(hash string) (io.ReadSeekCloser, error) { return s.fs.Open(hash) })
}

// CropPins are crops of a thread's Screenshots around their pins: for each
// comment whose data has pins ({"pins": [{"n", "screen": [x, y], …}]}),
// a cropSide square of its first screenshot attachment, which open opens by
// its hash, centred on each pin and moved inside the picture at its edges
// (cropAround), at most maxCrops in all, the first pins first. A pin's
// screen point is in the pixels of the anchor's screenshot.image, scaled to
// the picture stored. A picture over maxCropPixels is not decoded: it gives
// no crops, and its hash is in tooLarge. One that cannot be opened, or is
// no PNG or JPEG, gives none, which is logged.
func CropPins(ctx context.Context, th api.Thread, open func(hash string) (io.ReadSeekCloser, error)) (crops []Crop, tooLarge []string, err error) {
	var a struct {
		Screenshot *struct {
			Image []float64 `json:"image"`
		} `json:"screenshot"`
	}
	_ = json.Unmarshal(th.Anchor, &a) // no Screenshot: its pins' points are the picture's pixels
	for _, c := range th.Comments {
		var data struct {
			Pins []struct {
				N      int       `json:"n"`
				Screen []float64 `json:"screen"`
			} `json:"pins"`
		}
		i := slices.IndexFunc(c.Attachments, func(at api.Attachment) bool { return at.Role == "screenshot" })
		if i < 0 || json.Unmarshal(c.Data, &data) != nil || len(data.Pins) == 0 {
			continue
		}
		if err := ctx.Err(); err != nil {
			return nil, nil, err
		}
		hash := c.Attachments[i].Hash
		img, err := decodedWithin(hash, open)
		if errors.Is(err, errTooLarge) {
			tooLarge = append(tooLarge, hash)
			continue
		}
		if err != nil {
			return nil, nil, err
		}
		if img == nil {
			continue
		}
		b := img.Bounds()
		scaleX, scaleY := 1.0, 1.0
		if a.Screenshot != nil && modelanchor.TwoAboveZero(a.Screenshot.Image) {
			scaleX, scaleY = float64(b.Dx())/a.Screenshot.Image[0], float64(b.Dy())/a.Screenshot.Image[1]
		}
		for n, pin := range data.Pins {
			if len(crops) == maxCrops {
				return crops, tooLarge, nil
			}
			if len(pin.Screen) != 2 {
				continue
			}
			part, err := cropAround(img, pin.Screen[0]*scaleX, pin.Screen[1]*scaleY)
			if err != nil {
				return nil, nil, err
			}
			crops = append(crops, Crop{Pin: cmp.Or(pin.N, n+1), PNG: part})
		}
	}
	return crops, tooLarge, nil
}

// errTooLarge is a picture over maxCropPixels.
var errTooLarge = errors.New("a picture too large to crop")

// decodedWithin is the picture of the blob hash, which open opens, once its
// header says it has at most maxCropPixels (errTooLarge otherwise); nil,
// and logged, for one that cannot be opened or is no PNG or JPEG.
func decodedWithin(hash string, open func(hash string) (io.ReadSeekCloser, error)) (image.Image, error) {
	f, err := open(hash)
	if err != nil {
		log.Printf("cropping the pins of picture %s: %v", hash, err)
		return nil, nil
	}
	defer f.Close()
	cfg, _, err := image.DecodeConfig(f)
	if err == nil && int64(cfg.Width)*int64(cfg.Height) > maxCropPixels {
		return nil, errTooLarge
	}
	var img image.Image
	if err == nil {
		if _, err = f.Seek(0, io.SeekStart); err != nil {
			return nil, err
		}
		img, _, err = image.Decode(f)
	}
	if err != nil {
		log.Printf("cropping the pins of picture %s: %v", hash, err)
		return nil, nil
	}
	return img, nil
}

// cropAround is the cropSide square of img centred on (x, y), in its
// pixels from its top left, moved inside it at its edges (the whole side of
// a picture smaller than that), as PNG.
func cropAround(img image.Image, x, y float64) ([]byte, error) {
	b := img.Bounds()
	from := func(centre float64, start, size int) (int, int) {
		side := min(cropSide, size)
		return start + min(max(int(math.Round(centre))-side/2, 0), size-side), side
	}
	x0, w := from(x, b.Min.X, b.Dx())
	y0, h := from(y, b.Min.Y, b.Dy())
	cropped, ok := img.(interface {
		SubImage(image.Rectangle) image.Image
	})
	if !ok {
		return nil, fmt.Errorf("a %T picture cannot be cropped", img)
	}
	var buf bytes.Buffer
	err := png.Encode(&buf, cropped.SubImage(image.Rect(x0, y0, x0+w, y0+h)))
	return buf.Bytes(), err
}
