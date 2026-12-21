// Writes the parity fixture of Go's internal/textmatch from the JS library
// it ports, approx-string-match 2.0.3: the one source of the fixture, run
// by hand when the cases change:
//
//   node page/tests/textmatch-cases.mjs > internal/textmatch/testdata/cases.json
//
// The library counts UTF-16 units and the port counts code points, so each
// distinct code point of a case's text and pattern is mapped to its own BMP
// Private Use character (U+E000 plus its index) before the search: the
// expected start, end and errors are then code points. The file keeps the
// original strings.
import search from 'approx-string-match'

// at most this many distinct code points in one case: U+E000 to U+F8FF
const PRIVATE_USE = 6400

// rng is a small seeded generator (mulberry32), so the fixture is the same
// on every run.
function rng(seed) {
  return () => {
    seed = (seed + 0x6d2b79f5) | 0
    let t = Math.imul(seed ^ (seed >>> 15), 1 | seed)
    t = (t + Math.imul(t ^ (t >>> 7), 61 | t)) ^ t
    return ((t ^ (t >>> 14)) >>> 0) / 4294967296
  }
}

const random = rng(20261212)
const pick = (list) => list[Math.floor(random() * list.length)]

const WORDS = ['sauna', 'järvi', 'metsä', 'tie', 'kivi', 'SM:ssä', 'pölkky', 'ränni', 'koivu', 'kuusi', 'länsi',
  'the', 'plan', 'data', 'model', 'note', 'quote', 'passage', 'review', 'äiti', 'öljy', 'yö', 'ääni']
const EMOJI = ['🎩', '🌲', '🚗', '☕', '🔥', '👍🏽']

// prose is n code points of words, with a few emoji, cut to length.
function prose(n) {
  let out = []
  let count = 0
  while (count < n) {
    const word = random() < 0.08 ? pick(EMOJI) : pick(WORDS)
    out.push(word)
    count += [...word].length + 1
  }
  return [...out.join(' ')].slice(0, n).join('')
}

// typo is s with errors substitutions, insertions or deletions at random
// places, each of one code point.
function typo(s, errors) {
  const cps = [...s]
  for (let i = 0; i < errors; i++) {
    const at = 1 + Math.floor(random() * (cps.length - 2))
    switch (i % 3) {
      case 0: cps[at] = cps[at] === 'x' ? 'y' : 'x'; break
      case 1: cps.splice(at, 0, 'q'); break
      default: cps.splice(at, 1)
    }
  }
  return cps.join('')
}

// planted is a text of prose around pattern, the pattern at a random place.
function planted(pattern, around) {
  return prose(around) + ' ' + pattern + ' ' + prose(around)
}

function codePoints(text, pattern) {
  const map = new Map()
  for (const cp of [...text, ...pattern]) {
    if (!map.has(cp)) map.set(cp, String.fromCharCode(0xe000 + map.size))
  }
  if (map.size > PRIVATE_USE) throw new Error(`${map.size} distinct code points: at most ${PRIVATE_USE}`)
  const mapped = (s) => [...s].map((cp) => map.get(cp)).join('')
  return [mapped(text), mapped(pattern)]
}

const cases = []
function add(name, text, pattern, maxErrors) {
  const [t, p] = codePoints(text, pattern)
  const matches = search(t, p, maxErrors).map(({ start, end, errors }) => ({ start, end, errors }))
  cases.push({ name, text, pattern, maxErrors, matches })
}

add('exact, once', 'the quick brown fox jumps over the lazy dog', 'brown fox', 0)
add('exact, twice', 'the plan and the plan again', 'the plan', 0)
add('exact, overlapping', 'aaaaaa', 'aaa', 0)
add('exact with errors allowed', 'the quick brown fox', 'brown', 2)
add('one substitution', 'the quick brown fox', 'brawn fox', 1)
add('one insertion', 'the quick brown fox', 'brownn fox', 1)
add('one deletion', 'the quick brown fox', 'brwn fox', 1)
add('two errors', 'a passage about the data model of the review', 'pasage abot', 2)
add('three errors', 'a passage about the data model of the review', 'the dta modl of te', 3)
add('four errors', 'notes are carried over from one version to the next', 'note are caried ovr fom', 4)
add('five errors', 'notes are carried over from one version to the next', 'noes ar caried ovr frm', 5)
add('fewer errors allowed than needed', 'the quick brown fox', 'brxwn fxx', 1)
add('no match', 'the quick brown fox', 'zebra', 1)
add('no match in an empty text', '', 'zebra', 2)
add('max errors over the pattern', 'abc', 'xyz', 10)
add('Finnish, exact', 'Kilpailu ajettiin SM:ssä ja järvi jäätyi yöllä.', 'SM:ssä ja järvi', 0)
add('Finnish, a vowel changed', 'Kilpailu ajettiin SM:ssä ja järvi jäätyi yöllä.', 'SM:ssa ja jarvi', 2)
add('Finnish, ä for a', 'äiti ääni öljy', 'aiti', 1)
add('emoji, exact', 'the hat 🎩 is red 🔥 today', '🎩 is red 🔥', 0)
add('emoji substituted for another', 'the hat 🎩 is red 🔥 today', '🎩 is red 🌲', 1)
add('emoji with a skin tone', 'well done 👍🏽 crew', 'done 👍 crew', 1)
add('emoji deleted', 'coffee ☕ break now', 'coffee  break', 1)
add('repeated letters', 'mississippi mississippi', 'issip', 1)
add('ties at the lowest errors', 'abcXdef abcYdef', 'abcZdef', 1)
for (const n of [31, 32, 33, 64, 200, 2000]) {
  const pattern = prose(n)
  if ([...pattern].length !== n) throw new Error(`pattern of ${n}`)
  add(`pattern of ${n}, exact`, planted(pattern, Math.max(200, n)), pattern, Math.min(64, Math.floor(n / 4)))
  const errors = Math.min(5, Math.floor(n / 8))
  add(`pattern of ${n}, ${errors} errors`, planted(typo(pattern, errors), Math.max(200, n)), pattern, Math.min(64, Math.floor(n / 4)))
}
add('pattern of 2000, not there', prose(4000), prose(2000), 64)
const sixtyFour = prose(64)
add('pattern of 64, more errors than allowed', planted(typo(sixtyFour, 24), 300), sixtyFour, 16)
add('a long text, a short pattern', prose(5000), 'SM:ssä', 1)
add('pattern of 33 across a block edge', 'x'.repeat(40) + 'abcdefghijklmnopqrstuvwxyzABCDEFG' + 'y'.repeat(40), 'abcdefghijklmnopqrstuvwxyzABCDEFX', 1)

if (cases.length !== 40) throw new Error(`${cases.length} cases: the fixture has 40`)
process.stdout.write(JSON.stringify(cases, null, 1) + '\n')
