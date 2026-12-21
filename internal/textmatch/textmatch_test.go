package textmatch_test

import (
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/spiffa/spiffa/internal/textmatch"
)

// The port finds what approx-string-match 2.0.3 finds, in the same order,
// counted in code points (testdata/cases.json, written by
// page/tests/textmatch-cases.mjs from the JS library).
func TestSearchParity(t *testing.T) {
	data, err := os.ReadFile("testdata/cases.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct {
		Name, Text, Pattern string
		MaxErrors           int
		Matches             []textmatch.Match
	}
	if err := json.Unmarshal(data, &cases); err != nil {
		t.Fatal(err)
	}
	if len(cases) != 40 {
		t.Fatalf("%d cases, want 40", len(cases))
	}
	for _, c := range cases {
		got := textmatch.Search([]rune(c.Text), []rune(c.Pattern), c.MaxErrors)
		if len(got) == 0 && len(c.Matches) == 0 {
			continue
		}
		if !slices.Equal(got, c.Matches) {
			t.Errorf("%s: %+v, want %+v", c.Name, got, c.Matches)
		}
	}
}

// quoteOf is the passage of source at code points [start, end) as a note
// keeps it: its text, 32 code points either side and its start.
func quoteOf(source string, start, end int) textmatch.Quote {
	r := []rune(source)
	return textmatch.Quote{Text: string(r[start:end]), Prefix: string(r[max(0, start-32):start]), Suffix: string(r[end:min(len(r), end+32)]), Start: start}
}

// at is where text is in source, in code points.
func at(t *testing.T, source, text string) (int, int) {
	t.Helper()
	i := strings.Index(source, text)
	if i < 0 {
		t.Fatalf("%q is not in the source", text)
	}
	start := len([]rune(source[:i]))
	return start, start + len([]rune(text))
}

// A note on a passage of a spec is placed on a later version of it: where
// it was, where it moved to as it was, where its reworded passage is, or
// nowhere; of two copies, the one in its context.
func TestLocateOrder(t *testing.T) {
	const v1 = "# Spec\n\n## 6.4 Data model\n\nA thread keeps its anchor in the markdown source, as code points. 🎩 SM:ssä.\n\n## 6.5 Places\n\nThe server fills the context.\n"
	passage := "keeps its anchor in the markdown source"
	start, end := at(t, v1, passage)
	q := quoteOf(v1, start, end)

	inserted := strings.Replace(v1, "## 6.4", "A new paragraph, with ä and 🌲 in it.\n\n## 6.4", 1)
	reworded := strings.Replace(v1, "the markdown source", "the plain source", 1)
	deleted := strings.Replace(v1, "A thread keeps its anchor in the markdown source, as code points. 🎩 SM:ssä.\n\n", "", 1)
	twice := "# Spec\n\nIntro: a thread keeps its anchor in the markdown source, nothing else.\n\n" + v1

	movedStart, _ := at(t, inserted, passage)
	rewordedStart, rewordedEnd := at(t, reworded, "keeps its anchor in the plain source")
	ownStart := len([]rune(twice[:strings.LastIndex(twice, passage)]))
	for _, c := range []struct {
		why, source string
		q           textmatch.Quote
		want        textmatch.Result
	}{
		{"unchanged", v1, q, textmatch.Result{State: textmatch.Current, Start: start, End: end}},
		{"a paragraph inserted above", inserted, q, textmatch.Result{State: textmatch.Current, Start: movedStart, End: movedStart + end - start}},
		{"one word changed", reworded, q, textmatch.Result{State: textmatch.Moved, Start: rewordedStart, End: rewordedEnd}},
		{"the passage deleted", deleted, q, textmatch.Result{State: textmatch.Outdated}},
		{"two copies: the one in its context", twice, q, textmatch.Result{State: textmatch.Current, Start: ownStart, End: ownStart + end - start}},
		{"no stored offset", inserted, textmatch.Quote{Text: q.Text, Prefix: q.Prefix, Suffix: q.Suffix, Start: -1},
			textmatch.Result{State: textmatch.Current, Start: movedStart, End: movedStart + end - start}},
		{"an offset past the end", v1, textmatch.Quote{Text: q.Text, Prefix: q.Prefix, Suffix: q.Suffix, Start: 10000}, textmatch.Result{State: textmatch.Current, Start: start, End: end}},
	} {
		if got := textmatch.Locate(c.source, c.q); got != c.want {
			t.Errorf("%s: %+v, want %+v", c.why, got, c.want)
		}
	}
}

// Every exact occurrence of a quote, overlapping ones too, in code points.
func TestExact(t *testing.T) {
	if got := textmatch.Exact("ä🎩aaa ä🎩aa", "aa"); !slices.Equal(got, []int{2, 3, 8}) {
		t.Errorf("Exact = %v", got)
	}
	if got := textmatch.Exact("abc", "x"); len(got) != 0 {
		t.Errorf("Exact of a missing quote = %v", got)
	}
}
