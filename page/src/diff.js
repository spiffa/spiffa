import { parse } from "diff2html";
import hljs from "highlight.js/lib/common";

// Files with more changed lines than this show "Load diff" instead of their rows, as on GitHub.
export const LARGE_FILE_LINES = 400;

// A diff line's comment anchor: its new line number, or its old one when it has none (a deleted line).
export function anchorOf(row) {
  const side = row.new !== null ? "new" : "old";
  return { side, line: side === "new" ? row.new : row.old };
}

export const anchorKey = (side, line) => `${side}:${line}`;

// A thread keeps this much of its line's code, and stays on a line only while that line's code matches.
const CODE_KEPT = 500;
export const lineCode = (row) => row.code.slice(0, CODE_KEPT);

// A thread with no code, as an agent may write one, is on its line by the line number alone. Code an agent sent
// whole is compared as far as the page keeps it.
export const isOnLine = (file, root) => {
  const key = anchorKey(root.side, root.line);
  if (!file.anchors.has(key)) return false;
  return root.code == null || file.anchors.get(key) === root.code.slice(0, CODE_KEPT);
};

// A comment names a real path: the old one for a deleted line, the new one otherwise.
export const pathOn = (file, side) => (side === "old" ? file.oldName : file.newName);

function statusOf(f) {
  if (f.isNew) return "added";
  if (f.isDeleted) return "deleted";
  if (f.isRename) return "renamed";
  if (f.isCopy) return "copied";
  if (f.isBinary) return "binary";
  return "modified";
}

// git ends a name that holds a space with a tab on its ---/+++ line, and diff2html keeps it
const realName = (name) => name.replace(/\t$/, "");

// `tooBig` are the server's files sent without their patch, by their place in the diff, with their line counts.
export function parseDiff(text, tooBig = []) {
  const cut = new Map(tooBig.map((f) => [f.index, f]));
  return parse(text).map((f, index) => {
    const big = cut.get(index);
    const oldName = realName(f.oldName);
    const newName = realName(f.newName);
    const rows = [];
    for (const block of f.blocks) {
      if (block.header && block.header.startsWith("@@")) rows.push({ kind: "hunk", text: block.header });
      for (const l of block.lines) {
        rows.push({ kind: l.type, old: l.oldNumber ?? null, new: l.newNumber ?? null, mark: l.content[0], code: l.content.slice(1) });
      }
    }
    const anchors = new Map();
    for (const row of rows) {
      if (row.kind === "hunk") continue;
      const { side, line } = anchorOf(row);
      anchors.set(anchorKey(side, line), lineCode(row));
    }
    return {
      key: String(index),
      path: f.isDeleted ? oldName : newName,
      oldName,
      newName,
      // the file's blobs before and after, which change only when its own diff does
      blob: `${f.checksumBefore}..${f.checksumAfter}`,
      status: statusOf(f),
      binary: Boolean(f.isBinary),
      tooBig: Boolean(big),
      added: big ? big.added : f.addedLines,
      deleted: big ? big.deleted : f.deletedLines,
      rows,
      anchors,
    };
  });
}

// "3 files changed, 10 insertions(+), 2 deletions(-)" until the diff itself is loaded
export function parseStat(stat) {
  const num = (re) => Number((stat || "").match(re)?.[1] || 0);
  return { files: num(/(\d+) files? changed/), added: num(/(\d+) insertions?/), deleted: num(/(\d+) deletions?/) };
}

function languageOf(path) {
  const base = path.split("/").pop().toLowerCase();
  const ext = base.includes(".") ? base.split(".").pop() : base;
  return hljs.getLanguage(ext) ? ext : null;
}

// highlight.js escapes the text, so its HTML is safe to render
const highlighted = new Map();

export function highlightFile(sha, file) {
  const key = `${sha}:${file.path}`;
  if (!highlighted.has(key)) {
    const language = languageOf(file.path);
    highlighted.set(
      key,
      file.rows.map((row) => {
        if (row.kind === "hunk" || !language) return null;
        return hljs.highlight(row.code, { language, ignoreIllegals: true }).value;
      }),
    );
  }
  return highlighted.get(key);
}
