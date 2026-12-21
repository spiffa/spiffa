import { Chip, Label, ListBox, Select, Switch } from "@heroui/react";
import { STATUS } from "./Assets.jsx";
import { relativeTime } from "./api.js";
import { entryVersionChip } from "./entry.js";

// "2 hours ago · Claude Code · In review": a version as the picker and the compare list word it
export function versionWords(v) {
  return [relativeTime(v.created), v.author, v.draft ? "Draft" : STATUS[v.status]?.[0]].filter(Boolean).join(" · ");
}

// A small accent dot: this version holds the owner's unsent comments
function DraftDot({ n }) {
  return (
    <>
      <span className="size-2 shrink-0 rounded-full bg-accent" aria-hidden />
      <span className="sr-only">{`v${n} has your unsent comments`}</span>
    </>
  );
}

// The version on screen (ui-spec.md section 4): every version newest first, drafts while the Drafts switch is on, never
// a withdrawn one (section 21), and the one on screen always; "latest" on the newest that is neither, a dot on each
// version in `withDrafts`, the numbers of those that hold the owner's unsent general or line comments, and on the
// trigger while another one does; "v<N> in assets.json" on a version the asset's entry maps to its version N.
// `onPick(n)` goes to version n.
export default function VersionPicker({ versions, shown, latest, drafts, withDrafts = new Set(), onDrafts, onPick }) {
  const current = versions.find((v) => v.number === shown);
  const listed = versions.filter((v) => v.number === shown || (!v.withdrawn && (drafts || !v.draft)));
  const elsewhere = [...withDrafts].find((n) => n !== shown);
  return (
    <Select
      aria-label="Version"
      selectedKey={String(shown)}
      onSelectionChange={(key) => key !== null && Number(key) !== shown && onPick(Number(key))}
      className="w-44"
    >
      {/* as tall as the small buttons beside it */}
      <Select.Trigger className="h-9 min-h-0 items-center py-0 md:h-8">
        <Select.Value>
          {() => (
            <span className="flex items-center gap-2">
              <span className="tabular-nums">{`v${shown}`}</span>
              {current?.draft && <Chip size="sm">Draft</Chip>}
              {elsewhere !== undefined && <DraftDot n={elsewhere} />}
            </span>
          )}
        </Select.Value>
        <Select.Indicator />
      </Select.Trigger>
      <Select.Popover className="w-96 max-w-[calc(100vw-2rem)]">
        {versions.some((v) => v.draft) && (
          <Switch size="sm" isSelected={drafts} onChange={onDrafts} className="px-3 pt-3 pb-1">
            <Switch.Content>
              <Switch.Control>
                <Switch.Thumb />
              </Switch.Control>
              <Label className="text-sm">Drafts</Label>
            </Switch.Content>
          </Switch>
        )}
        <ListBox aria-label="Versions">
          {listed.map((v) => (
            <ListBox.Item key={v.number} id={String(v.number)} textValue={`v${v.number}`}>
              <span className="min-w-0 flex-1 truncate text-sm">
                <span className="tabular-nums">{`v${v.number}`}</span>
                <span className="text-muted">{` · ${versionWords(v)}`}</span>
              </span>
              {withDrafts.has(v.number) && <DraftDot n={v.number} />}
              {entryVersionChip(v) && (
                <Chip size="sm" color="success" variant="soft" className="shrink-0">
                  {entryVersionChip(v)}
                </Chip>
              )}
              {v.number === latest && (
                <Chip size="sm" color="accent" variant="soft" className="shrink-0">
                  latest
                </Chip>
              )}
              <ListBox.ItemIndicator />
            </ListBox.Item>
          ))}
        </ListBox>
      </Select.Popover>
    </Select>
  );
}
