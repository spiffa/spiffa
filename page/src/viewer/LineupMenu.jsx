import { useEffect, useState } from "react";
import { Button, ComboBox, Description, Dropdown, Input, Label, ListBox, Modal, Select, toast } from "@heroui/react";
import { ChevronDown } from "@gravity-ui/icons";
import { api, sentence } from "../api.js";
import { fourSides, MOST_MEMBERS, withMember } from "./lineup.js";

// The toolbar's Lineup (ui-spec.md section 28): a Dropdown that sets the models drawn together in panel A, as the
// address's `line` (lineup.js):
//   - "With what it replaces", only while the asset has a replaces link: the replaced asset's newest version that is
//     neither a draft nor withdrawn, at the row's end;
//   - "Four sides": four of this version, turned 0, 90, 180 and −90 (disabled for a version with no model file: a
//     lineup's own version says "One model at a time", as Stats and Adjust do there);
//   - "Add a model…": a Modal with a ComboBox of the model assets and a Select of the chosen one's versions;
//   - "Clear lineup", while the address has a line.
// A lineup never lists a draft (the server refuses a lineup file that does: promoting a draft renumbers it), so
// nothing here offers one: Add a model… lists no draft, and on a draft version Four sides is disabled and a row
// starts without this version.
// A row made from the menu starts from the lineup shown (the address's line, or the version's lineup file's members),
// else this version alone.
//   row: the members drawn now (null: none); self: this version as a member ({asset, version, role?}), null when it
//   has no model file; draft: whether this version is a draft; lineupFile: whether this version is a lineup (holds a lineup file); replaces: the slug of the asset it replaces (null: none); line: whether the address has one;
//   onLine(members | null); anchor: {ref, isOpen, onOpenChange}, below 640 px (the toolbar's More Dropdown): no
//   button, the menu opens from that menu and hangs from the element ref holds

// why Four sides is off for a version with no model file, and for a lineup's own version (ui-spec.md section 28)
const NO_MODEL = "No model file in this version";
const ONE_AT_A_TIME = "One model at a time";
// why Four sides is off on a draft, and With what it replaces when there is no row to add to
const NO_DRAFTS = "A lineup never lists a draft";

// the newest version of an asset (api.AssetDetail) that is neither a draft nor withdrawn, null for none
const newestOf = (asset) => asset.versions.filter((v) => !v.draft && !v.withdrawn).reduce((newest, v) => (newest && newest.number > v.number ? newest : v), null);

// Add a model…'s Modal: an asset ComboBox of the model assets, read as it opens, then a version Select of the chosen
// asset's versions that are neither withdrawn nor drafts (its newest first chosen); Add appends it (onAdd(member))
function AddModel({ isOpen, onOpenChange, onAdd }) {
  const [assets, setAssets] = useState([]);
  const [slug, setSlug] = useState(null);
  // the chosen asset's versions to line up, null while they are read
  const [versions, setVersions] = useState(null);
  const [number, setNumber] = useState(null);
  useEffect(() => {
    if (!isOpen) return undefined;
    let live = true;
    setSlug(null);
    api("GET", "/api/assets?kind=model").then(
      (list) => live && setAssets(list),
      (e) => toast.danger("Couldn't read the models", { description: sentence(e.message) }),
    );
    return () => {
      live = false;
    };
  }, [isOpen]);
  useEffect(() => {
    setVersions(null);
    setNumber(null);
    if (!slug) return undefined;
    let live = true;
    api("GET", `/api/assets/${slug}`).then(
      (asset) => {
        if (!live) return;
        setVersions(asset.versions.filter((v) => !v.draft && !v.withdrawn).toSorted((a, b) => b.number - a.number));
        setNumber(newestOf(asset)?.number ?? null);
      },
      (e) => toast.danger("Couldn't read the model's versions", { description: sentence(e.message) }),
    );
    return () => {
      live = false;
    };
  }, [slug]);
  return (
    <Modal.Backdrop isOpen={isOpen} onOpenChange={onOpenChange}>
      <Modal.Container placement="center" size="sm">
        <Modal.Dialog>
          <Modal.CloseTrigger />
          <Modal.Header>
            <Modal.Heading>Add a model</Modal.Heading>
          </Modal.Header>
          <Modal.Body className="flex flex-col gap-4">
            <ComboBox selectedKey={slug} onSelectionChange={(key) => setSlug(key === null ? null : String(key))} fullWidth>
              <Label>Model</Label>
              <ComboBox.InputGroup>
                <Input variant="secondary" placeholder="Search models" />
                <ComboBox.Trigger />
              </ComboBox.InputGroup>
              <ComboBox.Popover>
                <ListBox aria-label="Models" items={assets.map((a) => ({ id: a.slug, ...a }))}>
                  {(a) => (
                    <ListBox.Item id={a.slug} textValue={a.slug}>
                      <div className="flex flex-col">
                        <Label>{a.slug}</Label>
                        {a.name && a.name !== a.slug && <Description>{a.name}</Description>}
                      </div>
                      <ListBox.ItemIndicator />
                    </ListBox.Item>
                  )}
                </ListBox>
              </ComboBox.Popover>
            </ComboBox>
            <Select selectedKey={number === null ? null : String(number)} onSelectionChange={(key) => setNumber(key === null ? null : Number(key))} isDisabled={!versions?.length} fullWidth>
              <Label>Version</Label>
              <Select.Trigger>
                <Select.Value />
                <Select.Indicator />
              </Select.Trigger>
              <Select.Popover>
                <ListBox aria-label="Versions">
                  {(versions ?? []).map((v) => (
                    <ListBox.Item key={v.number} id={String(v.number)} textValue={`v${v.number}`}>
                      {`v${v.number}${v.label ? ` · ${v.label}` : ""}`}
                      <ListBox.ItemIndicator />
                    </ListBox.Item>
                  ))}
                </ListBox>
              </Select.Popover>
              {slug && versions?.length === 0 && <Description>No version to line up: a lineup lists no draft and no withdrawn version</Description>}
            </Select>
          </Modal.Body>
          <Modal.Footer>
            <Button slot="close" variant="tertiary">
              Cancel
            </Button>
            <Button
              isDisabled={!slug || number === null}
              onPress={() => {
                onAdd({ asset: slug, version: number });
                onOpenChange(false);
              }}
            >
              Add
            </Button>
          </Modal.Footer>
        </Modal.Dialog>
      </Modal.Container>
    </Modal.Backdrop>
  );
}

export default function LineupMenu({ row, self, draft = false, lineupFile = false, replaces, line, onLine, anchor = null }) {
  const [adding, setAdding] = useState(false);
  const base = row ?? (self && !draft ? [self] : []);
  const full = base.length >= MOST_MEMBERS;
  async function withReplaced() {
    try {
      const newest = newestOf(await api("GET", `/api/assets/${replaces}`));
      if (newest) onLine(withMember(base, { asset: replaces, version: newest.number }));
      else toast(`${replaces} has no version to line up`);
    } catch (e) {
      toast.danger(`Couldn't read ${replaces}`, { description: sentence(e.message) });
    }
  }
  const act = (key) => {
    if (key === "replaces") withReplaced();
    else if (key === "four") onLine(fourSides(self));
    else if (key === "add") setAdding(true);
    else if (key === "clear") onLine(null);
  };
  const disabled = [(!self || draft) && "four", (full || !base.length) && "replaces", full && "add", !line && "clear"].filter(Boolean);
  return (
    <>
      <Dropdown isOpen={anchor?.isOpen} onOpenChange={anchor?.onOpenChange}>
        {!anchor && (
          <Button size="sm" variant="secondary">
            Lineup
            <ChevronDown aria-hidden />
          </Button>
        )}
        <Dropdown.Popover placement={anchor ? "bottom end" : "bottom start"} triggerRef={anchor?.ref} className="max-w-[calc(100vw-2rem)]">
          <Dropdown.Menu aria-label="Lineup" disabledKeys={disabled} onAction={act}>
            {replaces && (
              <Dropdown.Item id="replaces" textValue="With what it replaces">
                <div className="flex flex-col">
                  <Label>With what it replaces</Label>
                  <Description>{draft && !base.length ? NO_DRAFTS : replaces}</Description>
                </div>
              </Dropdown.Item>
            )}
            <Dropdown.Item id="four" textValue="Four sides">
              <div className="flex flex-col">
                <Label>Four sides</Label>
                {!self ? <Description>{lineupFile ? ONE_AT_A_TIME : NO_MODEL}</Description> : draft && <Description>{NO_DRAFTS}</Description>}
              </div>
            </Dropdown.Item>
            <Dropdown.Item id="add" textValue="Add a model…">
              <Label>Add a model…</Label>
            </Dropdown.Item>
            <Dropdown.Item id="clear" textValue="Clear lineup">
              <Label>Clear lineup</Label>
            </Dropdown.Item>
          </Dropdown.Menu>
        </Dropdown.Popover>
      </Dropdown>
      <AddModel isOpen={adding} onOpenChange={setAdding} onAdd={(member) => onLine(withMember(base, member))} />
    </>
  );
}
