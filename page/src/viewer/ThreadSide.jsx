import { useId } from "react";
import { Button, Card, Chip, Description, Drawer, Header, Label, ListBox, ScrollShadow } from "@heroui/react";
import { relativeTime } from "../api.js";
import { firstLine, NoteHeader, OutdatedChip, Thread } from "../Thread.jsx";
import { pinTone } from "./Pins.jsx";

// Beside the viewer (ui-spec.md section 18, "Place" and "Pins"): the list of notes, and the note a pin or the list
// opened, or the composer of a new pin.
// In the right column (`column`: from 1280 px with 1 or 2 panels) it is a Card there; elsewhere a bottom Drawer, which
// `hidden` keeps closed (while a mark is drawn on the canvas under it) and whose dismiss calls onClose, unless it holds
// a composer (`composing`), which only its Cancel and Send close. `label` names the Drawer's dialog.
export default function ThreadSide({ column, hidden = false, composing = false, label, onClose, children }) {
  if (!children) return null;
  if (column) return composing ? <Card className="gap-3">{children}</Card> : children;
  return (
    <Drawer.Backdrop isOpen={!hidden} onOpenChange={(isOpen) => !isOpen && onClose()} isDismissable={!composing} isKeyboardDismissDisabled={composing}>
      <Drawer.Content placement="bottom">
        <Drawer.Dialog aria-label={label}>
          {!composing && <Drawer.CloseTrigger />}
          <Drawer.Body className="flex flex-col gap-3 text-foreground">{children}</Drawer.Body>
        </Drawer.Dialog>
      </Drawer.Content>
    </Drawer.Backdrop>
  );
}

// A note on the model, as a pin opens it: its thread with its picture, words and Outdated Chip over its comments, and
// Go to this note's view; while the camera is elsewhere and the note has marks on the canvas (a Screenshot's are in its
// picture), the line that says they show there. `n` is its number, `shown` the version on screen and `open` the open
// composers' keys (Thread).
export function NoteSide({ thread, n, shown, open, atView, onGoTo }) {
  const marked = !thread.anchor.screenshot && (thread.comments[0]?.data?.shapes?.length ?? 0) > 0;
  const goTo = thread.anchor.camera && (
    <span className="flex flex-wrap items-center gap-2 text-sm text-muted">
      {marked && !atView && "Marks show at the note's view"}
      <Button size="sm" variant="tertiary" onPress={onGoTo}>
        Go to this note's view
      </Button>
    </span>
  );
  return <Thread thread={thread} open={open} shown={shown} header={<NoteHeader thread={thread} n={n} goTo={goTo} />} />;
}

// The list of notes (ui-spec.md section 18, "Place" and "Pins"): a Card "Notes" in the right column (under the canvas
// where there is none) with a row for each note whose pin shows, its pin's number in the pin's colours, its first
// comment's first line, author and time, and Resolved or Outdated; choosing one opens it as a click on its pin does.
// `groups` are [{key, title, notes: [{id, n, resolved, outdated, thread, panel}]}], one for each panel, titled when
// more than one lists notes; `selected` is the id of the note beside the viewer; onSelect(id, panel). Nothing
// while no pin shows.
export function NoteList({ groups, selected, onSelect }) {
  const title = useId();
  const shown = groups.filter((group) => group.notes.length);
  if (!shown.length) return null;
  const panelOf = new Map(shown.flatMap((group) => group.notes.map((note) => [note.id, note.panel])));
  const rows = (notes) =>
    notes.map((note) => {
      const root = note.thread?.comments[0];
      return (
        <ListBox.Item key={note.id} id={note.id} textValue={`Note ${note.n}: ${root ? firstLine(root.body) : ""}`}>
          <span aria-hidden className={`grid size-6 shrink-0 place-items-center rounded-full text-xs font-medium tabular-nums ${pinTone(note)}`}>
            {note.n}
          </span>
          <div className="flex min-w-0 flex-1 flex-col">
            <Label elementType="span" className="truncate">
              {root ? firstLine(root.body) : `Note ${note.n}`}
            </Label>
            {root && <Description className="truncate">{`${root.author} · ${relativeTime(root.created)}`}</Description>}
          </div>
          {note.resolved && (
            <Chip size="sm" color="success" variant="soft">
              Resolved
            </Chip>
          )}
          {note.outdated && <OutdatedChip />}
          <ListBox.ItemIndicator />
        </ListBox.Item>
      );
    });
  return (
    <Card className="gap-2 p-4">
      <h3 id={title} className="text-sm font-medium">
        Notes
      </h3>
      <ScrollShadow size={24} className="-mx-2 max-h-64 overflow-y-auto">
        <ListBox
          aria-labelledby={title}
          selectionMode="single"
          selectedKeys={selected && panelOf.has(selected) ? [selected] : []}
          onSelectionChange={(keys) => {
            const [id] = keys === "all" ? [] : [...keys];
            if (id !== undefined) onSelect(String(id), panelOf.get(String(id)));
          }}
        >
          {shown.length === 1
            ? rows(shown[0].notes)
            : shown.map((group) => (
                <ListBox.Section key={group.key}>
                  <Header>{group.title}</Header>
                  {rows(group.notes)}
                </ListBox.Section>
              ))}
        </ListBox>
      </ScrollShadow>
    </Card>
  );
}
