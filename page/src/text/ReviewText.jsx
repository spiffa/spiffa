import { pathOn } from "../diff.js";
import { reviewSource } from "./fetch.js";
import { Body, TextNotes, useSource } from "./TextViewer.jsx";

// A markdown file of a code review drawn rendered (ui-spec.md section 31): Files.jsx loads this file only when a card
// shows its file rendered, so react-markdown never weighs on the diff.

// a file of the review as the text viewer draws it, by its path: markdown, as the server reads a .md or .markdown
const textFile = (path) => ({ name: path, mime: "text/markdown" });
// the left side of an added file
const NOTHING = { source: "", length: 0 };

// The source of one side of `file` (Files.jsx's diff file) of item `index` in version n of the code review `slug`
// (useSource); nothing is read for a side the file has not.
function useSide(slug, n, index, file, side, has) {
  const path = pathOn(file, side);
  return useSource(has ? JSON.stringify([slug, n, index, side, path]) : null, () => reviewSource(slug, n, index, { path, side }));
}

// The card's file rendered: section 30's Compare of its two sides (the base's on the left, under `labels.old`; an
// added file's left side is empty), with passage notes on the new side, which belong to the review (their anchor
// names the item, the path and side "new"); a deleted file's old side drawn alone, with no notes. `threads` are the
// review's (Thread.jsx threadOf), placed on the version on screen; `open` the open composers' keys.
export default function ReviewText({ slug, n, index, file, labels, threads, open }) {
  const deleted = file.status === "deleted";
  const added = file.status === "added";
  const before = useSide(slug, n, index, file, "old", !added);
  const after = useSide(slug, n, index, file, "new", !deleted);
  if (deleted) {
    return (
      <div className="max-w-[72ch]">
        <Body file={textFile(file.oldName)} read={before} />
      </div>
    );
  }
  const compare = {
    key: "base",
    label: labels.old,
    file: textFile(added ? file.newName : file.oldName),
    read: added ? NOTHING : before,
  };
  return (
    <TextNotes
      slug={slug}
      n={n}
      label={labels.new}
      file={textFile(file.newName)}
      read={after}
      target={{ item: index, path: file.newName, side: "new" }}
      threads={threads}
      open={open}
      resolved={false}
      compare={compare}
    />
  );
}
