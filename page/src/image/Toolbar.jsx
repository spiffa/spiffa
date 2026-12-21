import { Button, Description, Dropdown, Header, Kbd, Label, ListBox, Select, Slider, ToggleButton, Toolbar as Bar, Tooltip } from "@heroui/react";
import { ArrowsExpand, Camera, Comments, Droplet, EllipsisVertical, LayoutCells, MapPin } from "@gravity-ui/icons";
import { useMedia } from "../ui.jsx";
import { MODES_OF } from "../viewer/compare.js";
import { CompareControl, PanelsControl } from "../viewer/CompareControls.jsx";
import { fileParam } from "../views/index.js";
import { CHANNELS } from "./channels.jsx";

// below 640 px Channels, Tile 3 × 3, Read colour and Notes move into the More Dropdown at the toolbar's end, and
// Compare becomes a Select (ui-spec.md section 29, Toolbar)
const NARROW = "(max-width: 39.99rem)";

// a button of the toolbar with its tooltip: its words and key, or, disabled, the reason it cannot serve (a disabled
// button hears no hover and takes no focus, so the tooltip's own trigger, a wrapper the pointer and Tab reach, carries
// it; ui-spec.md section 18's rule)
function KeyButton({ label, shortcut, reason, toggle = false, children, ...props }) {
  const Of = toggle ? ToggleButton : Button;
  const button = (
    <Of size="sm" variant={toggle ? undefined : "tertiary"} aria-keyshortcuts={shortcut} isDisabled={Boolean(reason)} {...props}>
      {children}
    </Of>
  );
  return (
    <Tooltip delay={300}>
      {reason ? (
        <Tooltip.Trigger role="presentation" tabIndex={0} className="inline-flex">
          {button}
        </Tooltip.Trigger>
      ) : (
        button
      )}
      <Tooltip.Content className="flex items-center gap-2">
        {reason ?? (
          <>
            {label}
            <Kbd>
              <Kbd.Content>{shortcut}</Kbd.Content>
            </Kbd>
          </>
        )}
      </Tooltip.Content>
    </Tooltip>
  );
}

// The 2D viewer's toolbar (ui-spec.md section 29, Toolbar) above the canvas, section 18's: a row of controls that wraps
// where they do not fit, at every width, so each is in view on the phone too. Left to right: File, a Select of the
// version's `pictures` (shown with more than one), `file` the one on screen and onFile(key) another
// (views/index.js fileParam); Fit (0) and 1:1 (1), onFit() and onOneToOne(), disabled with `reason` while the canvas
// cannot serve them (null: it can); the `zoom` (picture pixels per CSS pixel; null while there is none to read);
// Channels, a Select of `channel` (channels.jsx CHANNELS' ids), onChannel(id); Tile 3 × 3 (T), `tiled` and onTile(on);
// Read colour (I), `reading` and onRead(on); the three disabled with `reason` too, and below 640 px in the More Dropdown.
// At the right: Panels, `panels` of 1 to `most`, onPanels(n); with 2 of them Compare, the mode `cmp` of the image
// modes (compare.js MODES_OF), each disabled with its reason in `reasons`, onCmp(id), below 640 px a Select; while
// Onion skin, the Slider of B's opacity `onion`, onOnion(v); then Pin (N), Pin mode `pin` and onPin(on), disabled with
// `reason`, and Notes, whether resolved and outdated notes show, `notes` and onNotes(on), below 640 px in the More
// Dropdown; without onPin neither shows; then Screenshot, onScreenshot() (without it, none); below 640 px last the More
// Dropdown.
export default function Toolbar(props) {
  const { pictures, file, onFile, onFit, onOneToOne, zoom, reason, channel, onChannel, tiled, onTile, reading, onRead } = props;
  const { panels, most, onPanels, cmp, reasons, onCmp, onion, onOnion, pin, onPin, notes, onNotes, onScreenshot } = props;
  const narrow = useMedia(NARROW);
  return (
    <div className="py-1">
      <Bar aria-label="2D viewer" className="flex w-full flex-wrap items-center">
        {pictures.length > 1 && (
          <Select aria-label="File" selectedKey={fileParam(file)} onSelectionChange={(key) => key !== null && onFile(key)} className="w-48">
            {/* as tall as the small buttons beside it */}
            <Select.Trigger className="h-9 min-h-0 items-center py-0 md:h-8">
              {/* the name alone, its role in the list */}
              <Select.Value>{({ selectedText }) => selectedText}</Select.Value>
              <Select.Indicator />
            </Select.Trigger>
            <Select.Popover>
              <ListBox aria-label="Pictures">
                {pictures.map((f) => (
                  <ListBox.Item key={fileParam(f)} id={fileParam(f)} textValue={f.name}>
                    <div className="flex min-w-0 flex-col">
                      <Label className="truncate">{f.name}</Label>
                      <span className="truncate font-mono text-xs text-muted">{f.role}</span>
                    </div>
                    <ListBox.ItemIndicator />
                  </ListBox.Item>
                ))}
              </ListBox>
            </Select.Popover>
          </Select>
        )}
        <KeyButton label="Fit" shortcut="0" reason={reason} isIconOnly aria-label="Fit" onPress={onFit}>
          <ArrowsExpand aria-hidden />
        </KeyButton>
        <KeyButton label="Pixels 1:1" shortcut="1" reason={reason} onPress={onOneToOne}>
          1:1
        </KeyButton>
        {/* as wide as "1600 %", the most, so the toolbar's rows never change as the zoom does */}
        <span data-image-zoom className="w-12 shrink-0 font-mono text-xs text-muted tabular-nums">
          {zoom === null ? "—" : `${Math.round(zoom * 100)} %`}
        </span>
        {!narrow && (
          <>
            <Select
              aria-label="Channels"
              selectedKey={channel}
              onSelectionChange={(key) => key !== null && onChannel(key)}
              isDisabled={Boolean(reason)}
              className="w-28"
            >
              <Select.Trigger className="h-9 min-h-0 items-center py-0 md:h-8">
                <Select.Value />
                <Select.Indicator />
              </Select.Trigger>
              <Select.Popover>
                <ListBox aria-label="Channels">
                  {CHANNELS.map(([id, name]) => (
                    <ListBox.Item key={id} id={id} textValue={name}>
                      {name}
                      <ListBox.ItemIndicator />
                    </ListBox.Item>
                  ))}
                </ListBox>
              </Select.Popover>
            </Select>
            <KeyButton toggle label="Tile 3 × 3" shortcut="T" reason={reason} isSelected={tiled} onChange={onTile}>
              <LayoutCells aria-hidden />
              Tile 3 × 3
            </KeyButton>
            <KeyButton toggle label="Read the exact colour" shortcut="I" reason={reason} isSelected={reading} onChange={onRead}>
              <Droplet aria-hidden />
              Read colour
            </KeyButton>
          </>
        )}
        {/* at the right, together on whichever row they reach (below 640 px wrapping at its right where they do not fit):
            Panels, then Compare with 2 of them, the onion's Slider */}
        <div className="ms-auto flex shrink-0 items-center gap-2 max-sm:shrink max-sm:flex-wrap max-sm:justify-end">
          <PanelsControl panels={panels} most={most} onView={({ panels: n }) => onPanels(n)} />
          {panels === 2 &&
            (narrow ? (
              <CompareSelect cmp={cmp} reasons={reasons} onCmp={onCmp} />
            ) : (
              <CompareControl modes={MODES_OF.image} cmp={cmp} reasons={reasons} onView={({ cmp: id }) => onCmp(id)} />
            ))}
          {panels === 2 && cmp === "onion" && (
            <Slider
              minValue={0}
              maxValue={1}
              step={0.05}
              value={onion}
              onChange={onOnion}
              formatOptions={{ style: "percent" }}
              className="w-40 grid-cols-[auto_minmax(0,1fr)_auto] items-center gap-x-2 [grid-template-areas:'label_track_output']"
            >
              <Label className="text-sm font-normal">B</Label>
              <Slider.Output className="min-w-10 text-end text-xs text-muted tabular-nums" />
              <Slider.Track>
                <Slider.Fill />
                <Slider.Thumb />
              </Slider.Track>
            </Slider>
          )}
          {onPin && (
            <>
              <KeyButton toggle label="Pin a note" shortcut="N" reason={reason} isSelected={pin} onChange={onPin}>
                <MapPin aria-hidden />
                Pin
              </KeyButton>
              {!narrow && (
                <Tooltip delay={300}>
                  <ToggleButton size="sm" isSelected={notes} onChange={onNotes}>
                    <Comments aria-hidden />
                    Notes
                  </ToggleButton>
                  <Tooltip.Content>Show resolved and outdated notes</Tooltip.Content>
                </Tooltip>
              )}
            </>
          )}
          {onScreenshot && (
            <Button size="sm" variant="secondary" onPress={onScreenshot}>
              <Camera aria-hidden />
              Screenshot
            </Button>
          )}
          {narrow && (
            <More
              channel={channel}
              onChannel={onChannel}
              tiled={tiled}
              onTile={onTile}
              reading={reading}
              onRead={onRead}
              notes={onPin ? notes : null}
              onNotes={onNotes}
              reason={reason}
            />
          )}
        </div>
      </Bar>
    </div>
  );
}

// Below 640 px, Compare as a Select of the image modes, too wide for the phone as a row of buttons: `cmp` the mode,
// onCmp(id); a mode that cannot serve is disabled, its reason (`reasons`) under it
function CompareSelect({ cmp, reasons, onCmp }) {
  const disabled = MODES_OF.image.filter(([id]) => reasons[id]).map(([id]) => id);
  return (
    <Select
      aria-label="Compare"
      selectedKey={cmp}
      disabledKeys={disabled}
      onSelectionChange={(key) => key !== null && onCmp(String(key))}
      className="w-36"
    >
      <Select.Trigger className="h-9 min-h-0 items-center py-0">
        <Select.Value />
        <Select.Indicator />
      </Select.Trigger>
      <Select.Popover>
        <ListBox aria-label="Compare modes">
          {MODES_OF.image.map(([id, name]) => (
            <ListBox.Item key={id} id={id} textValue={name}>
              <div className="flex min-w-0 flex-col">
                <Label>{name}</Label>
                {reasons[id] && <Description>{reasons[id]}</Description>}
              </div>
              <ListBox.ItemIndicator />
            </ListBox.Item>
          ))}
        </ListBox>
      </Select.Popover>
    </Select>
  );
}

// Below 640 px, Channels, Tile 3 × 3, Read colour and Notes (`notes` null: none) in one Dropdown at the toolbar's end:
// the channels one of five, the others switched on and off in place; while the canvas cannot serve (`reason`), all but
// Notes disabled
function More({ channel, onChannel, tiled, onTile, reading, onRead, notes, onNotes, reason }) {
  const disabled = reason ? [...CHANNELS.map(([id]) => id), "tile", "read"] : [];
  return (
    <Dropdown>
      <Button isIconOnly size="sm" variant="tertiary" aria-label="More" isDisabled={Boolean(reason) && notes === null}>
        <EllipsisVertical aria-hidden />
      </Button>
      <Dropdown.Popover placement="bottom end">
        <Dropdown.Menu aria-label="More" disabledKeys={disabled}>
          <Dropdown.Section
            aria-label="Channels"
            selectionMode="single"
            selectedKeys={[channel]}
            onSelectionChange={(keys) => {
              const [key] = [...keys];
              if (key) onChannel(String(key));
            }}
          >
            <Header>Channels</Header>
            {CHANNELS.map(([id, name]) => (
              <Dropdown.Item key={id} id={id} textValue={name}>
                <Dropdown.ItemIndicator />
                <Label>{name}</Label>
              </Dropdown.Item>
            ))}
          </Dropdown.Section>
          <Dropdown.Section
            aria-label="Switches"
            selectionMode="multiple"
            selectedKeys={[tiled && "tile", reading && "read", notes && "notes"].filter(Boolean)}
            onSelectionChange={(keys) => {
              const on = (key) => keys === "all" || keys.has(key);
              if (on("tile") !== tiled) onTile(on("tile"));
              if (on("read") !== reading) onRead(on("read"));
              if (notes !== null && on("notes") !== notes) onNotes(on("notes"));
            }}
          >
            <Dropdown.Item id="tile" textValue="Tile 3 × 3">
              <Dropdown.ItemIndicator />
              <Label>Tile 3 × 3</Label>
            </Dropdown.Item>
            <Dropdown.Item id="read" textValue="Read colour">
              <Dropdown.ItemIndicator />
              <Label>Read colour</Label>
            </Dropdown.Item>
            {notes !== null && (
              <Dropdown.Item id="notes" textValue="Notes">
                <Dropdown.ItemIndicator />
                <Label>Notes</Label>
              </Dropdown.Item>
            )}
          </Dropdown.Section>
        </Dropdown.Menu>
      </Dropdown.Popover>
    </Dropdown>
  );
}
