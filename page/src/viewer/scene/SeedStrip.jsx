import { Button, ScrollShadow } from "@heroui/react";
import { drawListLabel } from "./drawlist.js";

// The seed strip (ui-spec.md section 19): under the toolbar, a ghost Button per draw list of the version on screen
// (`files`, drawlist.js drawListsOf), text only, the one shown (`chosen`, its role) the bg-default pill; hidden while
// the version has one draw list. onChoose(role) shows another.
export default function SeedStrip({ files, chosen, onChoose }) {
  if (files.length < 2) return null;
  return (
    <ScrollShadow orientation="horizontal" hideScrollBar size={24} className="-mx-1 overflow-x-auto px-1">
      <div role="group" aria-label="Draw lists" className="flex w-max items-center gap-1">
        {files.map((f) => (
          <Button
            key={f.role}
            size="sm"
            variant="ghost"
            aria-pressed={f.role === chosen}
            className={`rounded-full ${f.role === chosen ? "bg-default" : ""}`}
            onPress={() => f.role !== chosen && onChoose(f.role)}
          >
            {drawListLabel(f.role)}
          </Button>
        ))}
      </div>
    </ScrollShadow>
  );
}
