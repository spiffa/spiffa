import { useEffect, useMemo, useRef, useState } from "react";
import { Button } from "@heroui/react";
import { alignBlocks, wordDiff, wordsOf } from "./diff.js";
import { paintChanges, unpaintChanges } from "./highlights.js";
import Markdown from "./Markdown.jsx";
import { sourceToRange } from "./sourcemap.js";

// Two versions of a text compared (ui-spec.md section 30, "Compare"): a summary line, then the blocks of the version
// on screen in order, each changed block beside the other version's (the other on the left; on the phone one above
// the other, the other first), its words added and removed highlighted, a block added or removed whole in those
// colours, and a run of more than 3 unchanged blocks folded into "Show 12 unchanged blocks".

// the most unchanged blocks in a row shown without a fold
const UNFOLDED = 3;
// the colours of the words added and removed (highlights.js paintChanges)
const COLOURS = "[&_*::highlight(spiffa-ins)]:bg-success/25 [&_*::highlight(spiffa-del)]:bg-danger/25 [&_*::highlight(spiffa-del)]:line-through";

const plural = (n, word) => `${n} ${word}${n === 1 ? "" : "s"}`;

// the words in [start, end) code-point ranges of text
const wordsIn = (text, ranges) => {
  const points = [...text];
  return ranges.reduce((n, [start, end]) => n + wordsOf(points.slice(start, end).join("")).length, 0);
};

// Each change of alignBlocks, a changed one with its words added and removed as code-point ranges in its new and old
// block; without words (added, removed, or a word comparison that ran out of time) a block shows whole.
function compared(before, after) {
  return alignBlocks(before, after).map((change) => {
    if (change.type !== "changed") return change;
    const words = wordDiff(change.old.text, change.new.text);
    return words.timedOut ? change : { ...change, words };
  });
}

// "4 blocks changed · 120 words added · 35 removed"
function summary(changes) {
  let blocks = 0;
  let added = 0;
  let removed = 0;
  for (const c of changes) {
    if (c.type === "same") continue;
    blocks++;
    if (c.words) {
      added += wordsIn(c.new.text, c.words.added);
      removed += wordsIn(c.old.text, c.words.removed);
    } else {
      if (c.new) added += wordsOf(c.new.text).length;
      if (c.old) removed += wordsOf(c.old.text).length;
    }
  }
  return `${plural(blocks, "block")} changed · ${plural(added, "word")} added · ${removed} removed`;
}

// The changes as rows to draw, in order: a change, or a fold of a run of more than 3 unchanged blocks (unless opened,
// by the index of its first change), each with its row in the wide grid (under the labels) and in the narrow one
// (where a changed block takes two).
function rowsOf(changes, opened) {
  const rows = [];
  let wide = 2;
  let narrow = 1;
  const row = (i) => {
    rows.push({ change: changes[i], key: i, wide: wide++, narrow });
    narrow += changes[i].type === "changed" ? 2 : 1;
  };
  for (let i = 0; i < changes.length;) {
    let run = 0;
    while (changes[i + run]?.type === "same") run++;
    if (run > UNFOLDED && !opened.has(i)) rows.push({ fold: i, count: run, wide: wide++, narrow: narrow++ });
    else for (let k = i; k < i + Math.max(run, 1); k++) row(k);
    i += Math.max(run, 1);
  }
  return rows;
}

// one block, drawn from its slice of the source with its stamps at its offsets in the whole
function Block({ block, markdown }) {
  if (markdown) return <Markdown source={block.text} base={block.start} />;
  return (
    <pre className="font-mono text-code whitespace-pre-wrap wrap-anywhere">
      <span data-s={block.start} data-e={block.end}>
        {block.text}
      </span>
    </pre>
  );
}

// A cell of the grid: a block of one side at its rows, with its version's label above it on the phone when it changed.
function Cell({ row, side, label, cells, markdown }) {
  const block = row.change[side];
  const old = side === "old";
  // on the phone the other version's block comes first, then the one on screen's
  const narrow = row.narrow + (!old && row.change.type === "changed" ? 1 : 0);
  return (
    <div
      ref={(el) => (el ? cells.set(`${side}:${row.key}`, el) : cells.delete(`${side}:${row.key}`))}
      data-change={row.change.type}
      className={`row-start-(--narrow) col-start-1 flex min-w-0 flex-col gap-2 lg:row-start-(--wide) ${old ? "" : "lg:col-start-2"}`}
      style={{ "--wide": row.wide, "--narrow": narrow }}
    >
      {row.change.type !== "same" && <p className="text-xs text-muted lg:hidden">{label}</p>}
      <Block block={block} markdown={markdown} />
    </div>
  );
}

// The comparison of the other version's source (`before`: {source, label}) with the one on screen's (`after`), as
// markdown or plain text. `root` (a ref) is set to the element that holds the version on screen's blocks only, with
// their stamped source offsets, so its passages take notes as the text viewer's do (TextViewer.jsx); `onDrawn` is called
// when a fold opens, so the notes are painted on its blocks too.
export default function Compare({ before, after, markdown, root, onDrawn }) {
  const changes = useMemo(() => compared(before.source, after.source), [before.source, after.source]);
  const [opened, setOpened] = useState(() => new Set());
  const rows = useMemo(() => rowsOf(changes, opened), [changes, opened]);
  const cells = useRef(new Map()).current;

  // the words added and removed, and the blocks added or removed whole, painted in their cells
  useEffect(() => {
    const ins = [];
    const del = [];
    const mark = (to, el, block, ranges) => {
      for (const [start, end] of ranges) {
        const range = el && sourceToRange(el, block.start + start, block.start + end);
        if (range) to.push(range);
      }
    };
    const whole = (block) => [[0, block.end - block.start]];
    for (const { change, key } of rows) {
      if (!change || change.type === "same") continue;
      if (change.old) mark(del, cells.get(`old:${key}`), change.old, change.words ? change.words.removed : whole(change.old));
      if (change.new) mark(ins, cells.get(`new:${key}`), change.new, change.words ? change.words.added : whole(change.new));
    }
    paintChanges(ins, del);
  }, [rows]);
  useEffect(() => unpaintChanges, []);

  const open = (fold) => {
    setOpened((was) => new Set(was).add(fold));
    onDrawn?.();
  };
  return (
    <div className={`flex flex-col gap-4 ${COLOURS}`}>
      <p className="text-sm" data-compare-summary>
        {summary(changes)}
      </p>
      <div className="grid gap-x-8 gap-y-4 lg:grid-cols-2">
        <p className="row-start-1 hidden text-sm text-muted lg:block">{before.label}</p>
        <p className="row-start-1 col-start-2 hidden text-sm text-muted lg:block">{after.label}</p>
        <div className="contents" data-compare-old>
          {rows
            .filter((row) => row.change?.old && row.change.type !== "same")
            .map((row) => (
              <Cell key={row.key} row={row} side="old" label={before.label} cells={cells} markdown={markdown} />
            ))}
        </div>
        <div className="contents" ref={root} data-text-root>
          {rows.map((row) =>
            row.fold === undefined ? (
              row.change.new && <Cell key={row.key} row={row} side="new" label={after.label} cells={cells} markdown={markdown} />
            ) : (
              <div
                key={`fold:${row.fold}`}
                className="row-start-(--narrow) col-start-1 lg:row-start-(--wide) lg:col-start-2"
                style={{ "--wide": row.wide, "--narrow": row.narrow }}
              >
                <Button size="sm" variant="ghost" onPress={() => open(row.fold)}>
                  {`Show ${plural(row.count, "unchanged block")}`}
                </Button>
              </div>
            ),
          )}
        </div>
      </div>
    </div>
  );
}
