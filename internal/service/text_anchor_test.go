package service_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/spiffa/spiffa/internal/service"
	"github.com/spiffa/spiffa/internal/store"
)

// A passage's anchor as a caller sends it: a text file of the version by
// its name, the quote, and its offsets in code points, both or neither;
// what Spiffa fills is refused, and the rest it fills.
func TestTextAnchorShape(t *testing.T) {
	svc, _ := newService(t)
	publish(t, svc, agent, "plan", service.PublishInput{Kind: "text", Files: []service.FileInput{
		{Path: writeFile(t, t.TempDir(), "plan.md", "# Plan\n\nSM:ssä the hat is red. 🎩\n"+strings.Repeat("ä", 2000)+"\n"), Role: "text"},
		{Path: copyFixture(t, "concept_front.png", ""), Role: "reference"},
	}})
	long := strings.Repeat("ä", 2001)
	for _, c := range []struct {
		why, role, anchor, refusal string
	}{
		{"a name and a quote", "text", `{"kind": "text", "name": "plan.md", "quote": "the hat"}`, ""},
		{"with its offsets", "text", `{"kind": "text", "name": "plan.md", "start": 8, "end": 15, "quote": "SM:ssä "}`, ""},
		{"an emoji counts one", "", `{"kind": "text", "name": "plan.md", "start": 31, "end": 32, "quote": "🎩"}`, ""},
		{"2000 code points", "text", `{"kind": "text", "name": "plan.md", "quote": "` + long[:4000] + `"}`, ""},
		{"none", "text", `null`, ""},
		{"offsets that are not the quote's length", "text", `{"kind": "text", "name": "plan.md", "start": 8, "end": 14, "quote": "SM:ssä "}`, "end"},
		{"start without end", "text", `{"kind": "text", "name": "plan.md", "start": 8, "quote": "SM"}`, "end"},
		{"a negative start", "text", `{"kind": "text", "name": "plan.md", "start": -2, "end": 0, "quote": "SM"}`, "start"},
		{"2001 code points", "text", `{"kind": "text", "name": "plan.md", "quote": "` + long + `"}`, "quote"},
		{"an empty quote", "text", `{"kind": "text", "name": "plan.md", "quote": ""}`, "quote"},
		{"no quote", "text", `{"kind": "text", "name": "plan.md"}`, "quote"},
		{"the caller's prefix", "text", `{"kind": "text", "name": "plan.md", "quote": "SM", "prefix": "\n"}`, "filled by Spiffa"},
		{"the caller's lines", "text", `{"kind": "text", "name": "plan.md", "quote": "SM", "lines": [3, 3]}`, "filled by Spiffa"},
		{"the caller's section", "text", `{"kind": "text", "name": "plan.md", "quote": "SM", "section": "Plan"}`, "filled by Spiffa"},
		{"name with item", "text", `{"kind": "text", "name": "plan.md", "item": 0, "quote": "SM"}`, "item"},
		{"a code review's file on a text", "text", `{"kind": "text", "item": 0, "path": "plan.md", "side": "new", "quote": "SM"}`, "item"},
		{"no name", "text", `{"kind": "text", "quote": "SM"}`, "name"},
		{"an unknown key", "text", `{"kind": "text", "name": "plan.md", "quote": "SM", "color": "red"}`, "color"},
		{"a name not in the version", "text", `{"kind": "text", "name": "spec.md", "quote": "SM"}`, "spec.md"},
		{"a picture", "reference", `{"kind": "text", "name": "concept_front.png", "quote": "SM"}`, "concept_front.png"},
		{"another kind on a text", "text", `{"kind": "image", "name": "plan.md", "point": [0, 0]}`, "plan.md"},
		{"another medium on a text", "text", `{"kind": "video", "frames": [1, 1], "rate": [24, 1]}`, "plan.md"},
		{"a picture's note on a text's picture", "reference", `{"kind": "image", "name": "concept_front.png", "point": [0, 0]}`, ""},
	} {
		th, err := svc.NewThread(t.Context(), owner, "", "plan", service.NewThreadInput{FileRole: c.role, Body: c.why, Anchor: json.RawMessage(c.anchor)})
		if c.refusal != "" {
			if !errors.Is(err, store.ErrInvalid) || !strings.Contains(err.Error(), c.refusal) {
				t.Errorf("%s: %v; want a refusal naming %s", c.why, err, c.refusal)
			}
			continue
		}
		if err != nil {
			t.Errorf("%s: %v", c.why, err)
			continue
		}
		var sent, stored map[string]any
		_ = json.Unmarshal([]byte(c.anchor), &sent)
		_ = json.Unmarshal(th.Anchor, &stored)
		for key, value := range sent {
			if fmt.Sprint(stored[key]) != fmt.Sprint(value) {
				t.Errorf("%s: stored %s, want what was sent in it", c.why, th.Anchor)
			}
		}
	}
}

// specSource is a plan whose passage at code points 120–151 is not the
// quote, with Finnish words and an emoji before it, so code points and
// bytes differ.
const specSource = "# Plan\n\n## 6.3 Pages\n\nPäivä 🎩 one. Päivä two.\n\n### 6.4 Data model\n\n" +
	"Each thread keeps its anchor as code points of the source: start and end, the quote SM:ssä, and the context around it.\n\n" +
	"## 7 Next\n\nThe anchor is placed again.\n\nThe anchor is placed again.\n"

// newSpec publishes specSource as the text asset plan, v1.
func newSpec(t *testing.T, svc *service.Service) {
	t.Helper()
	publish(t, svc, agent, "plan", service.PublishInput{Kind: "text", Files: []service.FileInput{
		{Path: writeFile(t, t.TempDir(), "plan.md", specSource), Role: "text"},
	}})
}

// passage is the anchor Spiffa stores for a passage.
type passage struct {
	Quote, Prefix, Suffix, Section, Name string
	Start, End                           int
	Lines                                []int
}

func passageOf(t *testing.T, anchor json.RawMessage) passage {
	t.Helper()
	var p passage
	if err := json.Unmarshal(anchor, &p); err != nil {
		t.Fatal(err)
	}
	return p
}

// codePointsAt is where quote is in source, in code points.
func codePointsAt(t *testing.T, source, quote string) (int, int) {
	t.Helper()
	i := strings.Index(source, quote)
	if i < 0 {
		t.Fatalf("%q is not in the source", quote)
	}
	start := utf8.RuneCountInString(source[:i])
	return start, start + utf8.RuneCountInString(quote)
}

// A passage sent with its start and end must be the source there, counted
// in code points (an "ä" and an emoji one each); Spiffa stores it with its
// context, its lines and its section.
func TestTextAnchorQuoteMustMatch(t *testing.T) {
	svc, _ := newService(t)
	newSpec(t, svc)
	quote := "start and end, the quote SM:ssä"
	_, err := svc.NewThread(t.Context(), owner, "", "plan", service.NewThreadInput{Body: "off", Anchor: json.RawMessage(
		fmt.Sprintf(`{"kind": "text", "name": "plan.md", "start": 120, "end": 151, "quote": %q}`, quote))})
	if !errors.Is(err, store.ErrInvalid) || !strings.Contains(err.Error(), "the quote is not at 120–151 of plan.md") {
		t.Errorf("a quote not at its offsets: %v", err)
	}
	start, end := codePointsAt(t, specSource, quote)
	if byteStart := strings.Index(specSource, quote); byteStart == start {
		t.Fatalf("the source's code points and bytes agree before the quote")
	}
	th, err := svc.NewThread(t.Context(), owner, "", "plan", service.NewThreadInput{Body: "on", Anchor: json.RawMessage(
		fmt.Sprintf(`{"kind": "text", "name": "plan.md", "start": %d, "end": %d, "quote": %q}`, start, end, quote))})
	if err != nil {
		t.Fatal(err)
	}
	runes := []rune(specSource)
	got := passageOf(t, th.Anchor)
	want := passage{Quote: quote, Prefix: string(runes[start-32 : start]), Suffix: string(runes[end : end+32]), Section: "6.4 Data model", Name: "plan.md",
		Start: start, End: end, Lines: []int{9, 9}}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("stored %+v, want %+v", got, want)
	}
	if !strings.Contains(th.Words, `plan.md line 9, §6.4 "start and end`) {
		t.Errorf("words %q", th.Words)
	}
}

// A quote sent alone is placed where it is in the source, when it is there
// exactly once.
func TestTextAnchorQuoteOnly(t *testing.T) {
	svc, _ := newService(t)
	newSpec(t, svc)
	th, err := svc.NewThread(t.Context(), agent, "", "plan", service.NewThreadInput{Body: "on", Anchor: json.RawMessage(
		`{"kind": "text", "name": "plan.md", "quote": "Päivä 🎩 one."}`)})
	if err != nil {
		t.Fatal(err)
	}
	start, end := codePointsAt(t, specSource, "Päivä 🎩 one.")
	runes := []rune(specSource)
	got := passageOf(t, th.Anchor)
	want := passage{Quote: "Päivä 🎩 one.", Prefix: string(runes[:start]), Suffix: string(runes[end : end+32]), Section: "6.3 Pages", Name: "plan.md",
		Start: start, End: end, Lines: []int{5, 5}}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("stored %+v, want %+v", got, want)
	}
	for _, c := range []struct{ quote, refusal string }{
		{"not in the plan", "the quote is not in plan.md"},
		{"anchor", "the quote is at lines 9, 13 and 15 of plan.md: send a longer quote, or its start and end"},
		{"The anchor is placed again.", "the quote is at lines 13 and 15 of plan.md: send"},
		{"Päivä", "the quote is at line 5 of plan.md 2 times: send"},
		{"\n", "the quote is at lines 1, 2, 3, 4, 5, 6, 7, 8, 9, 10 and 5 more of plan.md: send"},
	} {
		_, err := svc.NewThread(t.Context(), agent, "", "plan", service.NewThreadInput{Body: "on", Anchor: json.RawMessage(
			fmt.Sprintf(`{"kind": "text", "name": "plan.md", "quote": %q}`, c.quote))})
		if !errors.Is(err, store.ErrInvalid) || !strings.Contains(err.Error(), c.refusal) {
			t.Errorf("%q: %v, want %q", c.quote, err, c.refusal)
		}
	}
}

// A text file that starts with a UTF-8 byte order mark is counted as a
// browser reads it, without the mark: the page's offsets of a passage are
// the source there, and a quote alone is placed where the page highlights
// it, with its section.
func TestTextAnchorAfterAByteOrderMark(t *testing.T) {
	svc, _ := newService(t)
	publish(t, svc, agent, "plan", service.PublishInput{Kind: "text", Files: []service.FileInput{
		{Path: writeFile(t, t.TempDir(), "plan.md", "\xef\xbb\xbf"+specSource), Role: "text"},
	}})
	quote := "start and end, the quote SM:ssä"
	start, end := codePointsAt(t, specSource, quote) // as the page counts
	th, err := svc.NewThread(t.Context(), owner, "", "plan", service.NewThreadInput{Body: "on", Anchor: json.RawMessage(
		fmt.Sprintf(`{"kind": "text", "name": "plan.md", "start": %d, "end": %d, "quote": %q}`, start, end, quote))})
	if err != nil {
		t.Fatalf("a passage at the page's offsets: %v", err)
	}
	if got := passageOf(t, th.Anchor); got.Section != "6.4 Data model" || strings.ContainsRune(got.Prefix, '\uFEFF') {
		t.Errorf("stored %+v", got)
	}
	th, err = svc.NewThread(t.Context(), agent, "", "plan", service.NewThreadInput{Body: "on", Anchor: json.RawMessage(
		`{"kind": "text", "name": "plan.md", "quote": "Päivä 🎩 one."}`)})
	if err != nil {
		t.Fatal(err)
	}
	start, end = codePointsAt(t, specSource, "Päivä 🎩 one.")
	if got := passageOf(t, th.Anchor); got.Start != start || got.End != end || got.Section != "6.3 Pages" || strings.ContainsRune(got.Prefix, '\uFEFF') {
		t.Errorf("a quote alone stored %+v, want at %d–%d in 6.3 Pages", got, start, end)
	}
}
