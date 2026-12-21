// The viewer's keys (ui-spec.md section 18, Keys): one keydown handler for every key of the table, models' and scenes'.
// bindViewerKeys(target, {canvas, key}) listens on target (the document) and answers the call that stops it. Each key
// goes to key(name, event) by its name: digits (the number row and the keypad) and Space by key position
// (event.code: "1" to "9", "0", "Space"), so they work on any layout and Shift+digit is the digit; letters by the
// character they type, in lower case (event.key: no key needs AltGr); any other key by event.key ("Escape",
// "ArrowUp"). key answers whether it acted, and then the browser's own action is prevented.
//
// No key acts with Ctrl, ⌘ or Alt, nor while the focus is where keys are typed or have their own meaning: an input, a
// text area, a select, an editable element, a slider, a list box or menu, or anything inside a dialog (a Modal, the
// Screenshot overlay with its drawing surface, a Drawer) or a part marked data-viewer-keys="off" (a composer, the
// Adjust card). ↑ ↓ ← → act only while the canvas (`canvas()`, the viewer's box) has the focus, so the page scrolls
// elsewhere; Space, Enter, Backspace and Esc not on a button, link or other control, whose own they are.

const DIGIT = /^(?:Digit|Numpad)([0-9])$/;
const ARROWS = new Set(["ArrowUp", "ArrowDown", "ArrowLeft", "ArrowRight"]);
const CONTROL_KEYS = new Set(["Space", "Enter", "Backspace", "Escape"]);
const TYPING = [
  "input",
  "textarea",
  "select",
  "[contenteditable]:not([contenteditable=false])",
  "[role=slider]",
  "[role=listbox]",
  "[role=menu]",
  "[role=dialog]",
  "[role=alertdialog]",
  "[data-viewer-keys=off]",
].join(", ");
const CONTROLS = "button, a[href], [role=button], [role=link], [role=switch], [role=checkbox], [role=radio], [role=tab], [role=option], [role=menuitem]";

// the key's name, as key(name) hears it
export function keyName(e) {
  const digit = DIGIT.exec(e.code ?? "");
  if (digit) return digit[1];
  if (e.code === "Space") return "Space";
  return e.key.length === 1 ? e.key.toLowerCase() : e.key;
}

export function bindViewerKeys(target, { canvas, key }) {
  const onKeyDown = (e) => {
    if (e.defaultPrevented || e.ctrlKey || e.metaKey || e.altKey) return;
    const at = e.target instanceof Element ? e.target : null;
    if (at?.closest(TYPING)) return;
    const name = keyName(e);
    if (ARROWS.has(name) && at !== canvas()) return;
    if (CONTROL_KEYS.has(name) && at?.closest(CONTROLS)) return;
    if (key(name, e)) e.preventDefault();
  };
  target.addEventListener("keydown", onKeyDown);
  return () => target.removeEventListener("keydown", onKeyDown);
}
