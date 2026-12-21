import { useState } from "react";
import { CircleInfo } from "@gravity-ui/icons";
import { Button, Popover } from "@heroui/react";
import { madeWords } from "./profile-choice.js";

// The profile popover (ui-spec.md section 18, "Profile popover"), from an info Button beside the Profile select: what
// draws the view. The build's note for people (the profile, when it was built, and the module's meta.source, else a
// recording's note, else the folder's branch and commit), the backend, with the presentation config's words for it,
// then the detected table in words (render/panel.js features()), the line of a browser that lets Spiffa read no canvas of
// the look muted, then the panel's own words.

// "game · built 12-08 14:02 · copy of mygame main c93bd31": the build drawn, by its profile, when it was made and
// where from (profile-choice.js madeWords; metaSource: the module's meta.source when the build's note has none yet)
const sourceNote = (build, metaSource) => [build.profile, ...madeWords(build, metaSource)].join(" · ");

// `look` is viewer/look.js useLook's; about() answers the panel on screen's {rows (features()), backend, metaSource},
// or null while there is none, read as the popover opens
export default function ProfilePopover({ look, about }) {
  const [shown, setShown] = useState(null);
  const drawn = look.ref ? look.build : null;
  const backend = shown && shown.backend + (look.profile?.ui?.backends?.[shown.backend] ? ` (${look.profile.ui.backends[shown.backend]})` : "");
  return (
    <Popover onOpenChange={(open) => open && setShown(about())}>
      <Button isIconOnly size="sm" variant="tertiary" aria-label="About this look">
        <CircleInfo aria-hidden />
      </Button>
      <Popover.Content placement="bottom start" className="w-96 max-w-[calc(100vw-2rem)]">
        <Popover.Dialog aria-label="About this look" className="flex flex-col gap-3">
          <Popover.Heading className="text-sm font-medium">{drawn ? look.profile?.title || drawn.profile : "Three.js"}</Popover.Heading>
          {drawn && <p className="text-sm">{sourceNote(drawn, shown?.metaSource)}</p>}
          {shown ? (
            <ul className="flex flex-col gap-1 text-sm">
              <li>{`Backend: ${backend}`}</li>
              {shown.rows.map((row, i) => (
                <li key={`${row.key}-${i}`} className={row.key === "canvas" ? "text-muted" : undefined}>
                  {row.words}
                </li>
              ))}
            </ul>
          ) : (
            <p className="text-sm text-muted">The view is not drawn yet.</p>
          )}
        </Popover.Dialog>
      </Popover.Content>
    </Popover>
  );
}
