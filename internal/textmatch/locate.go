package textmatch

import (
	"strings"
	"unicode/utf8"
)

// The states of a passage on a later version of its text.
const (
	// Current is a passage found as it was.
	Current = "current"
	// Moved is a passage found approximately: reworded, its note with it.
	Moved = "moved"
	// Outdated is a passage not found.
	Outdated = "outdated"
)

// Quote is a passage as a note keeps it: its text, the text before and
// after it when it was written, and its start then in code points, -1 for
// none.
type Quote struct {
	Text, Prefix, Suffix string
	Start                int
}

// Result is where a passage is on a text: its state, and for one found its
// code points [Start, End).
type Result struct {
	State      string
	Start, End int
}

// The weights of an approximate match's score, as Hypothesis scores them:
// the quote's similarity, its prefix's and suffix's, and its nearness to
// where it was.
const (
	quoteWeight  = 50
	prefixWeight = 20
	suffixWeight = 20
	posWeight    = 2
	// minSimilarity is the least similarity of a match to the quote that
	// is still the passage.
	minSimilarity = 0.75
	// maxFuzzyErrors bounds the errors a match may have.
	maxFuzzyErrors = 64
)

// Locate finds the passage q in source: current where its stored start
// still holds it; else current at the exact occurrence whose context
// agrees most with q's (the longest common end of the prefix plus the
// longest common start of the suffix), the nearest to its stored start of
// equals; else moved to the best approximate match (Search, at most a
// quarter of its code points in errors, 1 to 64), scored as Hypothesis
// scores it and at least 0.75 similar to the quote; else outdated.
func Locate(source string, q Quote) Result {
	src, quote := []rune(source), []rune(q.Text)
	n := len(quote)
	if n == 0 {
		return Result{State: Outdated}
	}
	if q.Start >= 0 && q.Start+n <= len(src) && string(src[q.Start:q.Start+n]) == q.Text {
		return Result{State: Current, Start: q.Start, End: q.Start + n}
	}
	prefix, suffix := []rune(q.Prefix), []rune(q.Suffix)
	if found := Exact(source, q.Text); len(found) > 0 {
		best, bestAgree := -1, -1
		for _, at := range found {
			agree := commonEnd(src[:at], prefix) + commonStart(src[at+n:], suffix)
			if agree > bestAgree || agree == bestAgree && q.Start >= 0 && abs(at-q.Start) < abs(best-q.Start) {
				best, bestAgree = at, agree
			}
		}
		return Result{State: Current, Start: best, End: best + n}
	}
	maxErrors := min(max(n/4, 1), maxFuzzyErrors)
	best, bestScore := Match{}, -1.0
	for _, m := range Search(src, quote, maxErrors) {
		similarity := 1 - float64(m.Errors)/float64(n)
		if similarity < minSimilarity {
			continue
		}
		prefixScore, suffixScore, posScore := 1.0, 1.0, 1.0
		if len(prefix) > 0 {
			prefixScore = similar(src[max(0, m.Start-len(prefix)):m.Start], prefix)
		}
		if len(suffix) > 0 {
			suffixScore = similar(src[m.End:min(len(src), m.End+len(suffix))], suffix)
		}
		if q.Start >= 0 {
			posScore = 1 - float64(abs(m.Start-q.Start))/float64(len(src))
		}
		score := (quoteWeight*similarity + prefixWeight*prefixScore + suffixWeight*suffixScore + posWeight*posScore) /
			(quoteWeight + prefixWeight + suffixWeight + posWeight)
		if score > bestScore {
			best, bestScore = m, score
		}
	}
	if bestScore < 0 {
		return Result{State: Outdated}
	}
	return Result{State: Moved, Start: best.Start, End: best.End}
}

// Exact is the start of every occurrence of quote in source, overlapping
// ones too, in code points.
func Exact(source, quote string) []int {
	if quote == "" {
		return nil
	}
	var found []int
	at, runes := 0, 0 // a byte offset in source and its code points
	for {
		i := strings.Index(source[at:], quote)
		if i < 0 {
			return found
		}
		runes += utf8.RuneCountInString(source[at : at+i])
		found = append(found, runes)
		_, size := utf8.DecodeRuneInString(source[at+i:])
		at += i + size
		runes++
	}
}

// similar is how alike text is to s, as Hypothesis's textMatchScore: 1
// less the errors of s's best match in text per code point of s; 0 for an
// empty text.
func similar(text, s []rune) float64 {
	if len(text) == 0 || len(s) == 0 {
		return 0
	}
	matches := Search(text, s, len(s))
	return 1 - float64(matches[0].Errors)/float64(len(s))
}

// commonEnd is how many code points a and b end with alike.
func commonEnd(a, b []rune) int {
	n := 0
	for n < len(a) && n < len(b) && a[len(a)-1-n] == b[len(b)-1-n] {
		n++
	}
	return n
}

// commonStart is how many code points a and b start with alike.
func commonStart(a, b []rune) int {
	n := 0
	for n < len(a) && n < len(b) && a[n] == b[n] {
		n++
	}
	return n
}

func abs(n int) int {
	if n < 0 {
		return -n
	}
	return n
}
