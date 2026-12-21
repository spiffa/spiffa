import { useState } from "react";
import { Button, Description, Dropdown, Header, Kbd, Label, Modal } from "@heroui/react";
import { ChevronDown } from "@gravity-ui/icons";
import { bookmarkWords, freeSlot, SLOTS } from "./bookmarks.js";

// The toolbar's Views (ui-spec.md section 27; a scene's "Cameras", section 19): a Dropdown of the content's named
// views in its groups, then the asset's bookmarks that are set and the owner's Save this view as a bookmark, which
// takes the next free slot; when all nine are set a Modal asks which to replace. The views are read as the menu
// opens: a view the content cannot give now (null) is disabled with its group's words for why, and a view's own note
// is its description.
//   label: the button's and the menu's name ("Views", "Cameras")
//   groups: [{title (null: none), items: [[name, words, why it may be missing?]]}] (content.js cameraGroups)
//   read() → {name: {camera, note?, ps?} | null} | null: the views as panel A shows now (null: none yet)
//   bookmarks: the asset's saved views by slot ({"3": {camera, view}}); names: what bookmarkWords names them with
//   onChoose(name), onRecall(key), onSave(key)
export default function ViewsMenu({ label, groups, read, bookmarks, names, onChoose, onRecall, onSave }) {
  const [views, setViews] = useState(null);
  const [replacing, setReplacing] = useState(false);
  const set = SLOTS.filter((key) => bookmarks[key]);
  const disabled = groups.flatMap(({ items }) => items.filter(([name]) => !views?.[name]).map(([name]) => name));
  function act(key) {
    const id = String(key);
    if (id.startsWith("bookmark:")) onRecall(id.slice("bookmark:".length));
    else if (id === "save") {
      const free = freeSlot(bookmarks);
      if (free) onSave(free);
      else setReplacing(true);
    } else onChoose(id);
  }
  return (
    <>
      <Dropdown onOpenChange={(open) => open && setViews(read())}>
        <Button size="sm" variant="secondary">
          {label}
          <ChevronDown aria-hidden />
        </Button>
        <Dropdown.Popover placement="bottom start" className="max-w-[calc(100vw-2rem)]">
          <Dropdown.Menu aria-label={label} disabledKeys={disabled} onAction={act}>
            {groups.map(({ title, items }) => (
              <Dropdown.Section key={title ?? label} aria-label={title ?? label}>
                {title && <Header>{title}</Header>}
                {items.map(([name, words, missing]) => {
                  const about = views && (views[name] ? views[name].note : missing);
                  return (
                    <Dropdown.Item key={name} id={name} textValue={words}>
                      <div className="flex flex-col">
                        <Label>{words}</Label>
                        {about && <Description>{about}</Description>}
                      </div>
                    </Dropdown.Item>
                  );
                })}
              </Dropdown.Section>
            ))}
            <Dropdown.Section aria-label="Bookmarks">
              <Header>Bookmarks</Header>
              {set.map((key) => (
                <Dropdown.Item key={key} id={`bookmark:${key}`} textValue={bookmarkWords(key, bookmarks[key], names)}>
                  <Label>{bookmarkWords(key, bookmarks[key], names)}</Label>
                  <Kbd className="ms-auto">
                    <Kbd.Content>{key}</Kbd.Content>
                  </Kbd>
                </Dropdown.Item>
              ))}
              <Dropdown.Item id="save" textValue="Save this view as a bookmark">
                <Label>Save this view as a bookmark</Label>
              </Dropdown.Item>
            </Dropdown.Section>
          </Dropdown.Menu>
        </Dropdown.Popover>
      </Dropdown>
      <Modal.Backdrop isOpen={replacing} onOpenChange={setReplacing}>
        <Modal.Container placement="center" size="sm">
          <Modal.Dialog>
            <Modal.CloseTrigger />
            <Modal.Header>
              <Modal.Heading>Replace which bookmark?</Modal.Heading>
            </Modal.Header>
            <Modal.Body>
              <p className="text-sm text-muted">All nine are set. This view replaces the one you choose.</p>
              <div className="flex flex-col gap-1">
                {set.map((key) => (
                  <Button
                    key={key}
                    variant="tertiary"
                    className="justify-start"
                    onPress={() => {
                      setReplacing(false);
                      onSave(key);
                    }}
                  >
                    {bookmarkWords(key, bookmarks[key], names)}
                  </Button>
                ))}
              </div>
            </Modal.Body>
          </Modal.Dialog>
        </Modal.Container>
      </Modal.Backdrop>
    </>
  );
}
