import { useRef } from "react";
import { Button, Chip, Kbd, ToggleButton, ToggleButtonGroup, Tooltip } from "@heroui/react";
import { WIPE_STEP } from "./compare.js";

// The compare controls both viewers share (ui-spec.md section 18, Panels and Compare modes; section 29, Compare), with
// no three in them: the toolbar's Panels and Compare, the wipe divider and the A/B flip's Chip.

// The toolbar's Panels (ui-spec.md section 18): 1 to `most` panels, `panels` of them now; onView({panels}) changes it
export function PanelsControl({ panels, most, onView }) {
  return (
    <ToggleButtonGroup
      aria-label="Panels"
      size="sm"
      selectionMode="single"
      disallowEmptySelection
      selectedKeys={[String(panels)]}
      onSelectionChange={(keys) => {
        const [next] = [...keys];
        if (next) onView({ panels: Number(next) });
      }}
    >
      {["1", "2", "3", "4"].slice(0, most).map((n, i) => (
        <ToggleButton key={n} id={n} aria-label={n === "1" ? "1 panel" : `${n} panels`}>
          {i > 0 && <ToggleButtonGroup.Separator />}
          {n}
        </ToggleButton>
      ))}
    </ToggleButtonGroup>
  );
}

// The toolbar's Compare with 2 panels (ui-spec.md sections 18 and 29, Compare modes): the content's `modes` (compare.js
// MODES_OF), the mode `cmp`, onView({cmp}) changes it; a mode that cannot serve is disabled with its reason (`reasons`,
// {id: reason}; null or absent: it can)
export function CompareControl({ modes, cmp, reasons = {}, onView }) {
  return (
    <ToggleButtonGroup
      aria-label="Compare"
      size="sm"
      selectionMode="single"
      disallowEmptySelection
      selectedKeys={[cmp]}
      onSelectionChange={(keys) => {
        const [next] = [...keys];
        if (next) onView({ cmp: next });
      }}
    >
      {modes.map(([id, name], i) => {
        const button = (
          <ToggleButton key={id} id={id} isDisabled={Boolean(reasons[id])}>
            {i > 0 && <ToggleButtonGroup.Separator />}
            {name}
          </ToggleButton>
        );
        if (!reasons[id]) return button;
        // a disabled button hears no hover and takes no focus: the tooltip's own trigger, a wrapper the pointer and Tab
        // reach, carries the reason
        return (
          <Tooltip key={id} delay={300}>
            <Tooltip.Trigger role="presentation" className="inline-flex">
              {button}
            </Tooltip.Trigger>
            <Tooltip.Content>{reasons[id]}</Tooltip.Content>
          </Tooltip>
        );
      })}
    </ToggleButtonGroup>
  );
}

// The wipe divider (ui-spec.md section 18, Compare modes): a 2 px accent line with a 24 px round handle at `at` % of
// the stacked panels' width, dragged, or moved with ← and → by WIPE_STEP; onMove(at) moves it
export function WipeDivider({ at, onMove }) {
  const ref = useRef(null);
  const drag = (e) => {
    const box = ref.current.parentElement.getBoundingClientRect();
    onMove(Math.round(Math.min(100, Math.max(0, ((e.clientX - box.left) / box.width) * 100))));
  };
  return (
    <div
      ref={ref}
      className="absolute inset-y-0 z-10 w-6 -translate-x-1/2 cursor-ew-resize touch-none"
      style={{ left: `${at}%` }}
      onPointerDown={(e) => {
        e.currentTarget.setPointerCapture(e.pointerId);
        drag(e);
      }}
      onPointerMove={(e) => e.currentTarget.hasPointerCapture(e.pointerId) && drag(e)}
    >
      <div className="absolute inset-y-0 left-1/2 w-0.5 -translate-x-1/2 bg-accent" />
      <div
        role="slider"
        tabIndex={0}
        aria-label="Wipe"
        aria-orientation="horizontal"
        aria-valuemin={0}
        aria-valuemax={100}
        aria-valuenow={at}
        aria-valuetext={`${at} %`}
        onKeyDown={(e) => {
          const step = e.key === "ArrowLeft" ? -WIPE_STEP : e.key === "ArrowRight" ? WIPE_STEP : 0;
          if (!step) return;
          e.preventDefault();
          onMove(Math.min(100, Math.max(0, at + step)));
        }}
        className="absolute top-1/2 left-1/2 size-6 -translate-x-1/2 -translate-y-1/2 rounded-full border-2 border-accent bg-background outline-none focus-visible:status-focused"
      />
    </div>
  );
}

// The A/B flip's accent Chip, "A" or "B", and the button that switches (as Space does)
export function FlipChip({ shown, onFlip }) {
  return (
    <div className="absolute bottom-2 left-1/2 z-10 flex -translate-x-1/2 items-center gap-2">
      <Chip size="sm" color="accent" variant="primary" data-flip>
        <Chip.Label>{shown}</Chip.Label>
      </Chip>
      <Button size="sm" variant="secondary" onPress={onFlip} aria-keyshortcuts="Space">
        {`Show ${shown === "A" ? "B" : "A"}`}
        <Kbd>
          <Kbd.Content>Space</Kbd.Content>
        </Kbd>
      </Button>
    </div>
  );
}
