package service_test

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"image/png"
	"io"
	"slices"
	"strings"
	"testing"

	"github.com/spiffa/spiffa/internal/api"
	"github.com/spiffa/spiffa/internal/derive"
	"github.com/spiffa/spiffa/internal/service"
	"github.com/spiffa/spiffa/internal/store"
)

// publishPictures publishes, as an agent, v1 of the image asset slug with
// the fixtures named by role.
func (d *deriving) publishPictures(t *testing.T, slug string, byRole map[string]string) api.VersionDetail {
	t.Helper()
	var in []service.FileInput
	for role, name := range byRole {
		in = append(in, service.FileInput{Path: copyFixture(t, name, ""), Role: role})
	}
	return publish(t, d.svc, agent, slug, service.PublishInput{Kind: "image", Files: in})
}

// region asks for a region of v1 of slug as the owner, or fails the test.
func (d *deriving) region(t *testing.T, slug string, in service.RegionInput) api.Region {
	t.Helper()
	r, err := d.svc.Region(t.Context(), owner, "", slug, 1, in)
	if err != nil {
		t.Fatalf("the region %+v: %v", in, err)
	}
	return r
}

// blob is what the blob hash holds.
func (d *deriving) blob(t *testing.T, hash string) []byte {
	t.Helper()
	f, err := d.fs.Open(hash)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	data, err := io.ReadAll(f)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// rawCell is a raw cell as region.mjs writes it: its size, channels, bytes
// per sample and samples.
type rawCell struct {
	w, h, channels, bytes int
	samples               []byte
}

// parseRawCell reads a raw cell, refusing a header that is not SPIFPX1's.
func parseRawCell(t *testing.T, data []byte) rawCell {
	t.Helper()
	if len(data) < 16 || string(data[:8]) != "SPIFPX1\x00" || data[14] != 0 || data[15] != 0 {
		t.Fatalf("a raw cell's header %q, want SPIFPX1", data[:min(len(data), 16)])
	}
	c := rawCell{w: int(binary.LittleEndian.Uint16(data[8:])), h: int(binary.LittleEndian.Uint16(data[10:])),
		channels: int(data[12]), bytes: int(data[13]), samples: data[16:]}
	if len(c.samples) != c.w*c.h*c.channels*c.bytes {
		t.Fatalf("a raw cell of %d × %d × %d × %d bytes holds %d", c.w, c.h, c.channels, c.bytes, len(c.samples))
	}
	return c
}

// at is the sample of the pixel (x, y) of the cell, from its top left.
func (c rawCell) at(x, y int) []int {
	out := make([]int, c.channels)
	for i := range out {
		at := ((y*c.w+x)*c.channels + i) * c.bytes
		if c.bytes == 2 {
			out[i] = int(binary.LittleEndian.Uint16(c.samples[at:]))
		} else {
			out[i] = int(c.samples[at])
		}
	}
	return out
}

// A raw cell holds the master's samples exactly: 8-bit RGBA, 16-bit RGB in
// 2 bytes, grey in 1 channel, and a palette picture expanded to RGB.
func TestRegionRawExact(t *testing.T) {
	d := newDeriving(t, "20971520")
	d.publishPictures(t, "sheet", map[string]string{"image": "big.png", "variant:deep": "deep.png", "variant:grey": "grey.png",
		"variant:palette": "palette.png"})
	d.run(t)
	for _, c := range []struct {
		role, name      string
		cell            [4]int
		x, y            int
		channels, bytes int
		want            []int
	}{
		{"image", "big.png", [4]int{768, 1792, 256, 256}, 1000, 2000, 4, 1, []int{12, 34, 56, 78}},
		{"variant:deep", "deep.png", [4]int{0, 0, 256, 256}, 10, 10, 3, 2, []int{1000, 2000, 3000}},
		{"variant:grey", "grey.png", [4]int{0, 0, 256, 256}, 10, 10, 1, 1, []int{77}},
		{"variant:palette", "palette.png", [4]int{0, 0, 256, 256}, 10, 10, 3, 1, []int{200, 40, 40}},
	} {
		r := d.region(t, "sheet", service.RegionInput{Role: c.role, Name: c.name, Px: c.cell, Format: "raw"})
		if r.State != "done" || r.Px != c.cell {
			t.Errorf("%s's cell %v = %+v, want it done", c.name, c.cell, r)
			continue
		}
		cell := parseRawCell(t, d.blob(t, r.Hash))
		got := cell.at(c.x-c.cell[0], c.y-c.cell[1])
		if cell.w != c.cell[2] || cell.h != c.cell[3] || cell.channels != c.channels || cell.bytes != c.bytes || !slices.Equal(got, c.want) {
			t.Errorf("%s (%d, %d): a %d × %d cell of %d channels, %d bytes each, sample %v; want %d channels, %d bytes, %v",
				c.name, c.x, c.y, cell.w, cell.h, cell.channels, cell.bytes, got, c.channels, c.bytes, c.want)
		}
	}
}

// A region asked for at long 1400 is a PNG 1400 px on its long side, also
// one asked larger than 4096 px on a side (a zoomed-out view's part).
func TestRegionPNGLongSide(t *testing.T) {
	d := newDeriving(t, "20971520")
	d.publishPictures(t, "sheet", map[string]string{"image": "big.png"})
	d.run(t)
	for _, c := range []struct {
		px, want [4]int
		w, h     int
	}{
		{[4]int{100, 200, 2000, 1000}, [4]int{100, 200, 2000, 1000}, 1400, 700},
		{[4]int{-500, 0, 5000, 5000}, [4]int{0, 0, 4096, 4096}, 1400, 1400},
	} {
		r := d.region(t, "sheet", service.RegionInput{Role: "image", Name: "big.png", Px: c.px, Long: 1400, Format: "png"})
		if r.State != "done" || r.Size != [2]int{4096, 4096} || r.Px != c.want {
			t.Fatalf("the region %v = %+v, want it done at %v, of a 4096 × 4096 picture", c.px, r, c.want)
		}
		cfg, err := png.DecodeConfig(bytes.NewReader(d.blob(t, r.Hash)))
		if err != nil || cfg.Width != c.w || cfg.Height != c.h {
			t.Errorf("the region %v's PNG: %+v, %v; want %d × %d", c.px, cfg, err, c.w, c.h)
		}
	}
}

// A region past the picture's edge is clamped into it; one over 4096 px on
// a side at native size, at a long side over 4096, of no size, of an
// unknown format, or of a file that is no picture is refused.
func TestRegionClampsAndCaps(t *testing.T) {
	d := newDeriving(t, "20971520")
	publish(t, d.svc, agent, "sheet", service.PublishInput{Kind: "image", Files: []service.FileInput{
		{Path: copyFixture(t, "big.png", ""), Role: "image"},
		{Path: copyFixture(t, "box.glb", ""), Role: "source"},
	}})
	d.run(t)
	for _, c := range []struct {
		px, want [4]int
	}{
		{[4]int{4000, 3900, 256, 256}, [4]int{4000, 3900, 96, 196}},
		{[4]int{-50, 4100, 100, 200}, [4]int{0, 4095, 50, 1}},
	} {
		r := d.region(t, "sheet", service.RegionInput{Role: "image", Name: "big.png", Px: c.px, Format: "raw"})
		if r.State != "done" || r.Px != c.want || r.Size != [2]int{4096, 4096} {
			t.Errorf("the region %v = %+v, want it done at %v", c.px, r, c.want)
			continue
		}
		if cell := parseRawCell(t, d.blob(t, r.Hash)); cell.w != c.want[2] || cell.h != c.want[3] {
			t.Errorf("the region %v's cell is %d × %d, want %v", c.px, cell.w, cell.h, c.want)
		}
	}
	for _, c := range []struct {
		why     string
		in      service.RegionInput
		refusal string
	}{
		{"5000 px wide", service.RegionInput{Role: "image", Name: "big.png", Px: [4]int{0, 0, 5000, 100}, Format: "raw"}, "4096"},
		{"a long side of 5000", service.RegionInput{Role: "image", Name: "big.png", Px: [4]int{0, 0, 100, 100}, Long: 5000, Format: "png"}, "long"},
		{"no width", service.RegionInput{Role: "image", Name: "big.png", Px: [4]int{0, 0, 0, 100}, Format: "raw"}, "px"},
		{"a JPEG", service.RegionInput{Role: "image", Name: "big.png", Px: [4]int{0, 0, 100, 100}, Format: "jpeg"}, "format"},
		{"a GLB", service.RegionInput{Role: "source", Name: "box.glb", Px: [4]int{0, 0, 100, 100}, Format: "png"}, "box.glb"},
		{"a file the version lacks", service.RegionInput{Role: "image", Name: "small.png", Px: [4]int{0, 0, 100, 100}, Format: "png"}, "small.png"},
	} {
		_, err := d.svc.Region(t.Context(), owner, "", "sheet", 1, c.in)
		if !errors.Is(err, store.ErrInvalid) || !strings.Contains(err.Error(), c.refusal) {
			t.Errorf("%s: %v; want a refusal naming %s", c.why, err, c.refusal)
		}
	}
}

// A new note on a picture asks for its crop at priority 10, which its
// preview answers with the crop's place, before a preview attachment: a
// point's is 512 × 512 at native size, centred and moved inside the
// picture; a rect's the rect padded by 10 % (at least 64 px) at 1024 px on
// its long side. A Screenshot's preview stays its screenshot, and it asks
// for no crop.
func TestPictureThreadQueuesCrop(t *testing.T) {
	d := newDeriving(t, "20971520")
	big := d.publishPictures(t, "sheet", map[string]string{"image": "big.png"}).Files[0]
	uploaded, err := d.svc.Upload(t.Context(), owner, strings.NewReader("a pin's preview"), "preview.png")
	if err != nil {
		t.Fatal(err)
	}
	note := func(anchor string, attachments ...service.AttachmentInput) string {
		t.Helper()
		th, err := d.svc.NewThread(t.Context(), owner, "", "sheet", service.NewThreadInput{Body: "here", FileRole: "image",
			Anchor: json.RawMessage(`{"kind": "image", "name": "big.png", ` + anchor + `}`), Attachments: attachments})
		if err != nil {
			t.Fatal(err)
		}
		return th.ID
	}
	crops := func() map[derive.Region]store.Derivative {
		t.Helper()
		byParams := map[derive.Region]store.Derivative{}
		for _, row := range d.rows(t, big.Hash, derive.RegionRecipe) {
			var p derive.Region
			if err := json.Unmarshal(row.Params, &p); err != nil {
				t.Fatal(err)
			}
			byParams[p] = row
		}
		return byParams
	}

	for _, c := range []struct {
		why, anchor string
		attachments []service.AttachmentInput
		px          [4]int
		long        int
	}{
		{"a point", `"point": [0.5, 0.25]`, nil, [4]int{1792, 768, 512, 512}, 0},
		{"a point in the corner", `"point": [1, 1]`, nil, [4]int{3584, 3584, 512, 512}, 0},
		{"a point with a pin's preview", `"point": [0.125, 0.125]`, []service.AttachmentInput{{Hash: uploaded.Hash, Role: "preview"}},
			[4]int{256, 256, 512, 512}, 0},
		{"a rect", `"rect": [0.25, 0.25, 0.1, 0.05]`, nil, [4]int{960, 960, 537, 332}, 1024},
		{"a large rect", `"rect": [0, 0.5, 1, 0.5]`, nil, [4]int{0, 1843, 4096, 2253}, 1024},
	} {
		id := note(c.anchor, c.attachments...)
		row, ok := crops()[derive.Region{Px: c.px, Long: c.long, Format: "png"}]
		if !ok || row.Priority != 10 || row.State != "queued" {
			t.Errorf("%s: crops %v, want one at %v, long %d, queued at priority 10", c.why, crops(), c.px, c.long)
		}
		if p := d.preview(t, id); p.State != "queued" || p.Px == nil || *p.Px != c.px || p.Hash != "" {
			t.Errorf("%s: the preview = %+v, want the crop queued at %v", c.why, p, c.px)
		}
	}

	// once made, a point's preview is its 512 × 512 crop, even with a pin's
	// preview attached
	d.run(t)
	id := note(`"point": [0.125, 0.125]`, service.AttachmentInput{Hash: uploaded.Hash, Role: "preview"})
	var p api.Preview
	eventually(t, "the crop", func() bool {
		p = d.preview(t, id)
		return p.State == "done"
	})
	cfg, err := png.DecodeConfig(bytes.NewReader(d.blob(t, p.Hash)))
	if err != nil || cfg.Width != 512 || cfg.Height != 512 || p.Px == nil || *p.Px != [4]int{256, 256, 512, 512} {
		t.Errorf("the made crop: %+v (%+v, %v), want 512 × 512 at [256 256 512 512]", p, cfg, err)
	}

	before := len(crops())
	shot, err := d.svc.Upload(t.Context(), owner, strings.NewReader("a screenshot"), "screenshot.png")
	if err != nil {
		t.Fatal(err)
	}
	screenshot := note(`"screenshot": {"image": [1400, 900], "panels": [{"label": "A", "asset": "sheet", "version": 1, "role": "image",
		"name": "big.png", "rect": [0, 0, 1, 1]}]}`, service.AttachmentInput{Hash: shot.Hash, Role: "screenshot"})
	if p := d.preview(t, screenshot); p.State != "done" || p.Hash != shot.Hash || p.Px != nil {
		t.Errorf("a Screenshot's preview = %+v, want its screenshot", p)
	}
	if after := len(crops()); after != before {
		t.Errorf("a Screenshot asked for %d crops, want none", after-before)
	}
}
