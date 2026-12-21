import { useEffect, useState } from "react";
import { Button } from "@heroui/react";
import { CommentPlus } from "@gravity-ui/icons";
import { rangeToSource } from "./sourcemap.js";

// A passage selected in the text (ui-spec.md section 30, "Passages"), and the Comment that opens its composer.

// The passage selected in root now, as its source range in code points ({start, end}: sourcemap.js rangeToSource) and
// where the selection ends on the screen ({x, y}: the right and the bottom of its last line); null while nothing of the
// text's own source is selected.
export function selectionIn(root) {
  const s = getSelection();
  if (!root || !s || s.rangeCount === 0 || s.isCollapsed) return null;
  const range = s.getRangeAt(0);
  if (!root.contains(range.commonAncestorContainer)) return null;
  const at = rangeToSource(root, range);
  if (!at) return null;
  const lines = range.getClientRects();
  const last = lines[lines.length - 1] ?? range.getBoundingClientRect();
  return { ...at, x: last.right, y: last.bottom };
}

// The passage selected in the text root (a ref) now (selectionIn), followed as the selection changes, with its end
// placed in the box (a ref) the Comment button is drawn in.
export function useSelection(root, box) {
  const [selection, setSelection] = useState(null);
  useEffect(() => {
    const follow = () => {
      const at = selectionIn(root.current);
      const frame = box.current?.getBoundingClientRect();
      setSelection(at && frame ? { ...at, x: at.x - frame.left, y: at.y - frame.top, width: frame.width } : null);
    };
    document.addEventListener("selectionchange", follow);
    return () => document.removeEventListener("selectionchange", follow);
  }, [root, box]);
  return selection;
}

// the half width the floating Comment keeps inside the box
const HALF = 56;

// Comment for the passage selected (useSelection's `selection`; nothing without one): a small floating primary Button
// under the selection's end, and on the phone a bar fixed to the bottom edge, above the browser's own menu. A press
// keeps the selection (its mousedown does not move it), and onComment() opens the composer.
export default function Selection({ selection, onComment }) {
  if (!selection) return null;
  // the selection stays while Comment is pressed
  const keep = (e) => e.preventDefault();
  const left = Math.min(Math.max(selection.x, HALF), selection.width - HALF);
  return (
    <>
      <div className="absolute z-10 -translate-x-1/2 pt-2 max-md:hidden" style={{ left, top: selection.y }} onMouseDown={keep}>
        <Button size="sm" className="shadow-md" onPress={onComment}>
          <CommentPlus aria-hidden />
          Comment
        </Button>
      </div>
      <div
        data-comment-bar
        className="fixed inset-x-0 bottom-0 z-30 flex justify-center bg-surface p-3 pb-[max(0.75rem,env(safe-area-inset-bottom))] shadow-overlay md:hidden"
        onMouseDown={keep}
      >
        <Button fullWidth onPress={onComment}>
          <CommentPlus aria-hidden />
          Comment
        </Button>
      </div>
    </>
  );
}
