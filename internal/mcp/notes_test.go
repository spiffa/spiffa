package mcp_test

import (
	"bytes"
	"encoding/json"
	"image"
	"net/http"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/spiffa/spiffa/internal/api"
	"github.com/spiffa/spiffa/internal/derive"
	"github.com/spiffa/spiffa/internal/derive/derivetest"
)

// A note on a spot of a picture gives an agent its spot in the picture's
// pixels and Spiffa's crop around it: get_thread says the crop is being made
// until it is, then sends it, as list_threads does.
func TestMCPPictureThreadHasCrop(t *testing.T) {
	// the image lane is off: the test makes the crop
	e := newDerivingEnv(t)
	cs := e.connect("", nil)
	ok(t, cs, "publish_version", map[string]any{"project": e.dir, "asset": "sheet", "kind": "image",
		"files": []map[string]any{{"path": e.file("big.png", pngOf(2048, 4096)), "role": "image"}}})
	var th api.Thread
	e.owner(http.MethodPost, "/api/assets/sheet/-/threads", map[string]any{"body": "the sleeve", "fileRole": "image",
		"anchor": map[string]any{"kind": "image", "name": "big.png", "point": []float64{1000.0 / 2048, 2000.0 / 4096}}}, http.StatusCreated, &th)

	res := call(t, cs, "get_thread", map[string]any{"id": th.ID})
	got := textOf(res)
	for _, want := range []string{"\nAt: big.png at 1000,2000\n", "\nThe crop of the picture at 744,1744–1256,2256 around the note: being made; get_thread shows it once it is made"} {
		if !strings.Contains(got, want) {
			t.Errorf("get_thread before the crop is made does not say %q:\n%s", want, got)
		}
	}
	if n := len(images(res)); n != 0 {
		t.Errorf("get_thread before the crop is made sends %d pictures", n)
	}

	var v api.VersionDetail
	e.owner(http.MethodGet, "/api/assets/sheet/-/versions/1", nil, http.StatusOK, &v)
	derivetest.FinishDerived(t, e.cfg.Home, v.Files[0].Hash, derive.RegionRecipe, pngOf(512, 512))
	for tool, res := range map[string]*mcp.CallToolResult{"get_thread": call(t, cs, "get_thread", map[string]any{"id": th.ID}),
		"list_threads": call(t, cs, "list_threads", map[string]any{"project": e.dir, "asset": "sheet"})} {
		var sizes []image.Point
		for _, picture := range images(res) {
			cfg, _, err := image.DecodeConfig(bytes.NewReader(picture.Data))
			if err != nil || picture.MIMEType != "image/png" {
				t.Fatalf("%s: a picture %s: %v", tool, picture.MIMEType, err)
			}
			sizes = append(sizes, image.Pt(cfg.Width, cfg.Height))
		}
		got := textOf(res)
		if len(sizes) != 1 || sizes[0] != image.Pt(512, 512) || !strings.Contains(got, "\nAt: big.png at 1000,2000\n") ||
			!strings.Contains(got, "\nThe crop of the picture at 744,1744–1256,2256 around the note, shown below") {
			t.Errorf("%s once the crop is made: pictures %v:\n%s", tool, sizes, got)
		}
	}
}

// publishText publishes the next version of the text asset plan from
// plan.md holding source.
func (e *env) publishText(source string) {
	e.t.Helper()
	cs := e.connect("", nil)
	ok(e.t, cs, "publish_version", map[string]any{"project": e.dir, "asset": "plan", "kind": "text",
		"files": []map[string]any{{"path": e.file("plan.md", []byte(source)), "role": "text"}}})
}

// A note on a passage gives an agent its quote in full, as the source has
// it, and where the passage stands on the version it is placed on: moved,
// with its lines and its source there, or outdated.
func TestMCPTextThreadPlacement(t *testing.T) {
	e := newEnv(t)
	cs := e.connect("", nil)
	e.publishText("# Plan\n\n## Goals\n\nThe reader opens the box\nand reads the letter.\n")
	var th api.Thread
	e.owner(http.MethodPost, "/api/assets/plan/-/threads", map[string]any{"body": "and the stamp?", "fileRole": "text",
		"anchor": map[string]any{"kind": "text", "name": "plan.md", "quote": "The reader opens the box\nand reads the letter."}}, http.StatusCreated, &th)
	e.publishText("# Plan\n\nWhy it matters.\n\n## Goals\n\nThe reader opens the boxes\nand reads the letter.\n")

	got := ok(t, cs, "get_thread", map[string]any{"id": th.ID})
	for _, want := range []string{
		"\nAt: plan.md lines 5–6, §\"Goals\" \"The reader opens the box and reads the letter.\"\n",
		"\nQuote, as the source has it:\n> The reader opens the box\n> and reads the letter.\n",
		"\nMoved on v2, now lines 7–8: the passage moved, and the note with it\nIts source there:\n> The reader opens the boxes\n> and reads the letter.\n",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("get_thread of a moved passage does not say %q:\n%s", want, got)
		}
	}
	if got := ok(t, cs, "get_thread", map[string]any{"id": th.ID, "on": 1}); !strings.Contains(got, "\nCurrent on v1\n") || strings.Contains(got, "Its source there") {
		t.Errorf("get_thread on v1:\n%s", got)
	}
	e.publishText("# Plan\n\n## Goals\n\nNothing of it is left.\n")
	if got := ok(t, cs, "get_thread", map[string]any{"id": th.ID}); !strings.Contains(got, "\nOutdated on v3: the passage is not in that version as it was\n") {
		t.Errorf("get_thread of a passage gone:\n%s", got)
	}
}

// An agent's new_thread on a passage sends its quote alone, or with its
// start and end, and Spiffa fills the rest; a quote found twice is refused,
// naming both lines.
func TestMCPNewThreadOnPassage(t *testing.T) {
	e := newEnv(t)
	cs := e.connect("", nil)
	source := "# Plan\n\n## Goals\n\nThe reader opens the box\nand reads the letter.\n\n## Risks\n\nThe box is empty.\n"
	e.publishText(source)
	thread := func(id string) api.Thread {
		t.Helper()
		var list []api.Thread
		e.owner(http.MethodGet, "/api/assets/plan/-/threads", nil, http.StatusOK, &list)
		for _, th := range list {
			if strings.HasPrefix(th.ID, id) {
				return th
			}
		}
		t.Fatalf("no thread %s in %+v", id, list)
		return api.Thread{}
	}
	started := func(anchor map[string]any) api.Thread {
		t.Helper()
		got := ok(t, cs, "new_thread", map[string]any{"project": e.dir, "asset": "plan", "text": "which box?", "anchor": anchor})
		id, _, _ := strings.Cut(strings.TrimPrefix(got, "Thread "), " ")
		return thread(id)
	}

	th := started(map[string]any{"kind": "text", "name": "plan.md", "quote": "opens the box\nand"})
	var a struct {
		Start, End     *int
		Prefix, Suffix *string
		Lines          []int
		Section        string
	}
	if err := json.Unmarshal(th.Anchor, &a); err != nil {
		t.Fatal(err)
	}
	if a.Start == nil || *a.Start != 29 || a.End == nil || *a.End != 46 || a.Prefix == nil || !strings.HasSuffix(*a.Prefix, "The reader ") ||
		a.Suffix == nil || !strings.HasPrefix(*a.Suffix, " reads the letter.") || len(a.Lines) != 2 || a.Lines[0] != 5 || a.Lines[1] != 6 || a.Section != "Goals" {
		t.Errorf("the anchor Spiffa filled: %s", th.Anchor)
	}
	if got := ok(t, cs, "get_thread", map[string]any{"id": th.ID}); !strings.Contains(got, "\nAt: plan.md lines 5–6, §\"Goals\" \"opens the box and\"\n") {
		t.Errorf("get_thread of the agent's passage:\n%s", got)
	}

	if got := failure(t, cs, "new_thread", map[string]any{"project": e.dir, "asset": "plan", "text": "which box?",
		"anchor": map[string]any{"kind": "text", "name": "plan.md", "quote": "box"}}); !strings.Contains(got, "lines 5 and 10 of plan.md: send a longer quote, or its start and end") {
		t.Errorf("new_thread on a quote found twice: %q", got)
	}
	start := strings.LastIndex(source, "box") // the second, all ASCII: bytes are code points
	th = started(map[string]any{"kind": "text", "name": "plan.md", "quote": "box", "start": start, "end": start + 3})
	if got := ok(t, cs, "get_thread", map[string]any{"id": th.ID}); !strings.Contains(got, "\nAt: plan.md line 10, §\"Risks\" \"box\"\n") {
		t.Errorf("get_thread of a passage given with its start and end:\n%s", got)
	}
}

// A picture note's crop that Spiffa cannot get, or could not make, is named
// in get_thread's words rather than only logged: the agent learns the crop
// is missing and why.
func TestMCPPictureThreadCropMissed(t *testing.T) {
	// the image lane is off: the test fails the crop
	e := newDerivingEnv(t)
	cs := e.connect("", nil)
	ok(t, cs, "publish_version", map[string]any{"project": e.dir, "asset": "sheet", "kind": "image",
		"files": []map[string]any{{"path": e.file("big.png", pngOf(2048, 4096)), "role": "image"}}})
	var th api.Thread
	e.owner(http.MethodPost, "/api/assets/sheet/-/threads", map[string]any{"body": "the sleeve", "fileRole": "image",
		"anchor": map[string]any{"kind": "image", "name": "big.png", "point": []float64{1000.0 / 2048, 2000.0 / 4096}}}, http.StatusCreated, &th)

	mend := derivetest.BreakWrites(t, e.cfg.Home, "derivatives", "INSERT", "1")
	if got := ok(t, cs, "get_thread", map[string]any{"id": th.ID}); !strings.Contains(got, "\nThe crop of the picture around the note: could not get it\n") &&
		!strings.HasSuffix(got, "\nThe crop of the picture around the note: could not get it") {
		t.Errorf("get_thread with the crop not to be had does not say so:\n%s", got)
	}
	mend()

	ok(t, cs, "get_thread", map[string]any{"id": th.ID}) // asks for the crop
	var v api.VersionDetail
	e.owner(http.MethodGet, "/api/assets/sheet/-/versions/1", nil, http.StatusOK, &v)
	derivetest.FailDerived(t, e.cfg.Home, v.Files[0].Hash, derive.RegionRecipe, "the picture is broken")
	if got := ok(t, cs, "get_thread", map[string]any{"id": th.ID}); !strings.Contains(got, "\nThe crop of the picture at 744,1744–1256,2256 around the note: Spiffa could not make it") {
		t.Errorf("get_thread with the crop failed does not say so:\n%s", got)
	}
}
