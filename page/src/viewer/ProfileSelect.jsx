import { useState } from "react";
import { Button, Chip, ListBox, Select, Separator } from "@heroui/react";

// The toolbar's Profile select (ui-spec.md section 18, "Toolbar"): Three.js, every profile registered for the asset's
// kind, and As reviewed when the version recorded a build; under the list the owner's Use as this asset's default; beside
// it a Chip while the chosen look's build is being made or failed.

// `look` is viewer/look.js useLook's; `reviewed` whether the address chose As reviewed (and the version recorded a
// build); onChoose(key) chooses "three", a profile's id or "reviewed"
export default function ProfileSelect({ look, version, reviewed, onChoose }) {
  const [open, setOpen] = useState(false);
  const chosen = reviewed ? "reviewed" : (look.choice?.id ?? null);
  const status = look.state === "failed" ? "Failed" : look.state === "queued" || look.state === "running" ? "Building" : null;
  const useAsOwn = async () => {
    await look.useAsOwn();
    setOpen(false);
  };
  return (
    <>
      <Select
        aria-label="Profile"
        // while the profiles are read
        placeholder="Profile"
        selectedKey={chosen}
        onSelectionChange={(key) => key !== null && onChoose(key)}
        isOpen={open}
        onOpenChange={setOpen}
        className="w-44"
      >
        {/* as tall as the small buttons beside it */}
        <Select.Trigger className="h-9 min-h-0 items-center py-0 md:h-8">
          <Select.Value />
          <Select.Indicator />
        </Select.Trigger>
        <Select.Popover>
          <ListBox aria-label="Profiles">
            <ListBox.Item id="three" textValue="Three.js">
              Three.js
              <ListBox.ItemIndicator />
            </ListBox.Item>
            {(look.profiles ?? []).map((p) => (
              <ListBox.Item key={p.id} id={p.id} textValue={p.title || p.id}>
                {p.title || p.id}
                <ListBox.ItemIndicator />
              </ListBox.Item>
            ))}
            {version.build && (
              <ListBox.Item id="reviewed" textValue="As reviewed">
                As reviewed
                <ListBox.ItemIndicator />
              </ListBox.Item>
            )}
          </ListBox>
          {/* the owner's: the look chosen, drawn when the address names none (not while the profiles cannot be read, when
              Three.js draws in place of the look chosen) */}
          <Separator />
          <div className="px-2 pt-2 pb-2">
            <Button size="sm" variant="tertiary" fullWidth isDisabled={!look.choice || look.unread || look.own === look.choice.id} onPress={useAsOwn}>
              Use as this asset's default
            </Button>
          </div>
        </Select.Popover>
      </Select>
      {status && (
        <Chip size="sm" color={status === "Failed" ? "danger" : "accent"} className="self-center">
          {status}
        </Chip>
      )}
    </>
  );
}
