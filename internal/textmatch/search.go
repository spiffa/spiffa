// Search is a port of approx-string-match 2.0.3's search
// (https://github.com/robertknight/approx-string-match-js), counting code
// points rather than UTF-16 units. Its licence:
//
//   MIT License
//
//   Copyright (c) 2020 Robert Knight
//
//   Permission is hereby granted, free of charge, to any person obtaining a copy
//   of this software and associated documentation files (the "Software"), to deal
//   in the Software without restriction, including without limitation the rights
//   to use, copy, modify, merge, publish, distribute, sublicense, and/or sell
//   copies of the Software, and to permit persons to whom the Software is
//   furnished to do so, subject to the following conditions:
//
//   The above copyright notice and this permission notice shall be included in all
//   copies or substantial portions of the Software.
//
//   THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
//   IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
//   FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE
//   AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
//   LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM,
//   OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE
//   SOFTWARE.

// Package textmatch finds a passage of a text again on a later version of
// it (Locate), exactly or approximately (Search).
package textmatch

import "slices"

// Match is an approximate match of a pattern in a text: the code points
// [Start, End) of the text, Errors edits away from the pattern.
type Match struct {
	Start, End, Errors int
}

// w is the word size: the pattern is matched 32 code points at a time, as
// the JS library does.
const w = 32

// Search finds the closest matches of pattern in text: every match with
// the lowest number of errors, at most maxErrors, in the order of their
// ends; none when no match has maxErrors or fewer. It is Myers'
// bit-parallel algorithm (G. Myers, "A Fast Bit-Vector Algorithm for
// Approximate String Matching Based on Dynamic Programming", 1999), with
// the block-based search of its Fig. 9 and the branch-free steps of
// M. Šošić (2014), as approx-string-match 2.0.3 has it.
func Search(text, pattern []rune, maxErrors int) []Match {
	return matchStarts(text, pattern, matchEnds(text, pattern, maxErrors, false))
}

// matchStarts sets the start of each match from its end: the reversed
// pattern is matched against the reversed text before the end, anchored
// at the end, with the match's errors; of several starts the one that
// makes the longest match.
func matchStarts(text, pattern []rune, matches []Match) []Match {
	patRev := reversed(pattern)
	for i, m := range matches {
		minStart := max(0, m.End-len(pattern)-m.Errors)
		textRev := reversed(text[minStart:m.End])
		start := m.End
		for _, rm := range matchEnds(textRev, patRev, m.Errors, true) {
			start = min(start, m.End-rm.End)
		}
		matches[i].Start = start
	}
	return matches
}

func reversed(s []rune) []rune {
	out := slices.Clone(s)
	slices.Reverse(out)
	return out
}

// blocks are the vertical deltas of each block of 32 rows of the
// dynamic-programming matrix (P positive, M negative) and the mask of
// each block's last row.
type blocks struct {
	p, m, lastRowMask []uint32
}

// oneIfNotZero is 1 for n other than 0, else 0.
func oneIfNotZero(n uint32) int {
	if n != 0 {
		return 1
	}
	return 0
}

// advance computes block b's next column, for a text code point whose
// positions in the pattern are peq, with the horizontal delta hIn ∈
// {-1, 0, 1} from the block above, and returns the delta it passes down.
func (c *blocks) advance(peq []uint32, b, hIn int) int {
	pV, mV := c.p[b], c.m[b]
	var hInIsNegative uint32
	if hIn < 0 {
		hInIsNegative = 1
	}
	eq := peq[b] | hInIsNegative

	// horizontal deltas
	xV := eq | mV
	xH := ((eq & pV) + pV) ^ pV | eq
	pH := mV | ^(xH | pV)
	mH := pV & xH

	// the score of the block's last row
	hOut := oneIfNotZero(pH&c.lastRowMask[b]) - oneIfNotZero(mH&c.lastRowMask[b])

	// the vertical deltas for the next code point
	pH <<= 1
	mH <<= 1
	mH |= hInIsNegative
	if hIn > 0 {
		pH |= 1
	}
	pV = mH | ^(xV | pH)
	mV = pH & xV
	c.p[b], c.m[b] = pV, mV
	return hOut
}

// matchEnds finds the ends and errors of the matches of pattern in text
// with the lowest errors, at most maxErrors; their starts are not known
// (-1). With anchorStart, only matches that start at the text's start.
func matchEnds(text, pattern []rune, maxErrors int, anchorStart bool) []Match {
	if len(pattern) == 0 {
		return nil
	}
	// clamped, so the rows maxErrors and len(pattern) are in the same block
	maxErrors = min(maxErrors, len(pattern))
	var matches []Match
	bMax := (len(pattern)+w-1)/w - 1
	c := blocks{p: make([]uint32, bMax+1), m: make([]uint32, bMax+1), lastRowMask: make([]uint32, bMax+1)}
	for b := range c.lastRowMask {
		c.lastRowMask[b] = 1 << 31
	}
	c.lastRowMask[bMax] = 1 << ((len(pattern) - 1) % w)

	// the positions of each code point in the pattern, one bit per row
	emptyPeq := make([]uint32, bMax+1)
	peq := map[rune][]uint32{}
	for i, r := range pattern {
		charPeq, ok := peq[r]
		if !ok {
			charPeq = make([]uint32, bMax+1)
			peq[r] = charPeq
		}
		charPeq[i/w] |= 1 << (i % w)
	}

	// the last block worked in the column
	y := max(0, (maxErrors+w-1)/w-1)
	// the errors at the last row of each block, wrapping as the library's
	// Uint32Array does
	score := make([]uint32, bMax+1)
	for b := 0; b <= y; b++ {
		score[b] = uint32((b + 1) * w)
	}
	score[bMax] = uint32(len(pattern))
	for b := 0; b <= y; b++ {
		c.p[b] = ^uint32(0)
		c.m[b] = 0
	}

	for j, r := range text {
		charPeq, ok := peq[r]
		if !ok {
			charPeq = emptyPeq
		}
		// anchored at the start, each code point before a match costs one
		carry := 0
		if anchorStart {
			carry = 1
		}
		for b := 0; b <= y; b++ {
			carry = c.advance(charPeq, b, carry)
			score[b] += uint32(carry)
		}
		if int64(score[y])-int64(carry) <= int64(maxErrors) && y < bMax && (charPeq[y+1]&1 != 0 || carry < 0) {
			// the last block is under the threshold: work one more
			y++
			c.p[y] = ^uint32(0)
			c.m[y] = 0
			maxBlockScore := w
			if y == bMax && len(pattern)%w != 0 {
				maxBlockScore = len(pattern) % w
			}
			score[y] = score[y-1] + uint32(maxBlockScore) - uint32(carry) + uint32(c.advance(charPeq, y, carry))
		} else {
			// over it: work fewer blocks in the next column
			for y > 0 && int64(score[y]) >= int64(maxErrors+w) {
				y--
			}
		}
		if y == bMax && int64(score[y]) <= int64(maxErrors) {
			if int64(score[y]) < int64(maxErrors) {
				// earlier matches had more errors
				matches = matches[:0]
			}
			matches = append(matches, Match{Start: -1, End: j + 1, Errors: int(score[y])})
			// only the lowest errors are kept: the threshold comes down
			maxErrors = int(score[y])
		}
	}
	return matches
}
