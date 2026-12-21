import { useEffect, useRef } from "react";
import { Button, Kbd, Label, Switch, ToggleButton, ToggleButtonGroup, Tooltip } from "@heroui/react";
import { Camera, Comments, GeoPolygons, Hand, HandPointUp, MapPin, Route } from "@gravity-ui/icons";
import { api } from "../../api.js";
import { AdjustForm } from "./AdjustProp.jsx";
import { areaWords } from "./anchors.js";
import { readoutWords } from "./Readout.jsx";

// A scene's note tools (ui-spec.md sections 19 and 20): in its toolbar the tools ToggleButtonGroup, Look (Esc), Pin
// (N), Span (S), Area (A) and Adjust (J, enabled while a prop is selected in Look), each an icon with its Tooltip, and
// at the right, Notes and Screenshot; in the composer, under its title, a pin's readout, an area's size, a span's Both
// sides and an Adjust's fields. The address keeps the tool (tool=pin|span|area|adjust; none is Look), and Pin is the viewer's
// own Pin mode, which a pin placed or N turns off and on: the two are one.

// the tools, in the group's order: id, name, key, what its Tooltip says, icon
export const TOOLS = [
  ["look", "Look", "Esc", "Look and select a prop", HandPointUp],
  ["pin", "Pin", "N", "Pin a note", MapPin],
  ["span", "Span", "S", "Note a stretch of the path", Route],
  ["area", "Area", "A", "Note an area", GeoPolygons],
  ["adjust", "Adjust", "J", "Move and turn the selected prop", Hand],
];
// why Adjust is off, and why Span is
const NO_PROP = "Select a prop in Look to adjust it";
export const NO_PATH = "This scene has no path to note a stretch of";

// The tools group: `tool` the one on (null: Look), `canAdjust` whether a prop is selected in Look, `canSpan` whether
// the scene has a path; onTool(id) chooses one. `pin` is the viewer's Pin mode and onPin(on) turns it: the tool follows
// it, and it follows the tool.
export function ToolGroup({ tool, canAdjust, canSpan = true, onTool, pin, onPin }) {
  // the Pin mode the tool last agreed with: a change of it is the viewer's (a pin placed, N), else the tool's
  const was = useRef(pin);
  useEffect(() => {
    if (pin !== was.current) {
      was.current = pin;
      if (pin !== (tool === "pin")) onTool(pin ? "pin" : "look");
    } else if ((tool === "pin") !== pin) onPin(tool === "pin");
    // onTool and onPin change with each render; the two values are what agree
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [pin, tool]);
  return (
    <ToggleButtonGroup
      aria-label="Tools"
      size="sm"
      selectionMode="single"
      disallowEmptySelection
      selectedKeys={[tool ?? "look"]}
      disabledKeys={[...(canAdjust ? [] : ["adjust"]), ...(canSpan ? [] : ["span"])]}
      onSelectionChange={(keys) => {
        const [next] = [...keys];
        if (next) onTool(next);
      }}
    >
      {TOOLS.map(([id, name, key, words, Icon], i) => {
        const off = (id === "adjust" && !canAdjust) || (id === "span" && !canSpan);
        const button = (
          <ToggleButton key={id} id={id} isIconOnly aria-label={name} aria-keyshortcuts={key === "Esc" ? "Escape" : key}>
            {i > 0 && <ToggleButtonGroup.Separator />}
            <Icon aria-hidden />
          </ToggleButton>
        );
        return (
          <Tooltip key={id} delay={300}>
            {/* a disabled button hears no hover and takes no focus: the tooltip's own trigger carries the reason */}
            {off ? (
              <Tooltip.Trigger role="presentation" className="inline-flex">
                {button}
              </Tooltip.Trigger>
            ) : (
              button
            )}
            <Tooltip.Content className="flex items-center gap-2">
              {off ? (id === "span" ? NO_PATH : NO_PROP) : words}
              {!off && (
                <Kbd>
                  <Kbd.Content>{key}</Kbd.Content>
                </Kbd>
              )}
            </Tooltip.Content>
          </Tooltip>
        );
      })}
    </ToggleButtonGroup>
  );
}

// Notes (whether resolved notes show; an outdated one never shows on the canvas, ui-spec.md section 20) and
// Screenshot, at the toolbar's right
export function NotesControls({ notes, onNotes, onScreenshot }) {
  return (
    <>
      <Tooltip delay={300}>
        <ToggleButton size="sm" isSelected={notes} onChange={onNotes}>
          <Comments aria-hidden />
          Notes
        </ToggleButton>
        <Tooltip.Content>Show resolved notes</Tooltip.Content>
      </Tooltip>
      <Button size="sm" variant="secondary" onPress={onScreenshot}>
        <Camera aria-hidden />
        Screenshot
      </Button>
    </>
  );
}

// A span's composer's header (ui-spec.md section 20, Span): the Switch "Both sides", which puts the draft under
// `draftKey` on both sides of the path or back on its first click's side (kept in the draft's data meanwhile, which
// its Send leaves out). Fixed while its Send got no answer.
export function SpanSides({ draftKey, draft }) {
  const onChange = (both) => {
    const now = api.drafts.peek(draftKey);
    if (!now) return;
    const first = now.data?.side ?? now.anchor.span.side;
    api.drafts.put(draftKey, { ...now, anchor: { ...now.anchor, span: { ...now.anchor.span, side: both ? "both" : first } }, data: { ...now.data, side: first } });
  };
  return (
    <Switch size="sm" isSelected={draft.anchor.span.side === "both"} isDisabled={Boolean(draft.data?.unanswered)} onChange={onChange}>
      <Switch.Content>
        <Switch.Control>
          <Switch.Thumb />
        </Switch.Control>
        <Label className="text-sm">Both sides</Label>
      </Switch.Content>
    </Switch>
  );
}

// What the composer shows under its title for a scene note's draft (content.js Compose): a pin's readout, a span's
// Both sides, an area's size, an Adjust's fields
export function Compose({ draftKey, draft }) {
  const { anchor } = draft;
  if (anchor.shape === "span") return <SpanSides draftKey={draftKey} draft={draft} />;
  if (anchor.shape === "adjust") return <AdjustForm draftKey={draftKey} draft={draft} />;
  const words = anchor.shape === "area" ? areaWords(anchor) : anchor.point && anchor.target ? readoutWords(anchor) : null;
  return (
    words && (
      <p data-readout className="font-mono text-code text-muted">
        {words}
      </p>
    )
  );
}
