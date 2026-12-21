import { useEffect, useState } from "react";
import { AlertDialog, Button, Chip, Link, ListBox, Select, toast, Tooltip } from "@heroui/react";
import { Meta } from "./AssetHeading.jsx";
import { api, assetUrl, deleteDecision, relativeTime, setEntryUse } from "./api.js";
import { elsewhereWords, entryLines, pendingNote, USES, writtenElsewhere } from "./entry.js";
import { pending } from "./ui.jsx";

// The side panel's assets.json and Decisions sections (ui-spec.md section 24), under Linked.

const Title = ({ id, children }) => (
  <h2 id={id} className="px-2 text-nav font-medium text-muted">
    {children}
  </h2>
);

// The entry's use, which the owner changes; a refusal is a toast, and the Select keeps the use the main folder's file
// has. The server writes the checkout of the asset's latest version, which may be a worktree's: then a toast says where
// the use was set, since the Select still shows the main folder's
function UseSelect({ asset, use, onChanged }) {
  const [saving, setSaving] = useState(false);
  const choose = async (key) => {
    if (key === null || key === use) return;
    setSaving(true);
    try {
      const written = await setEntryUse(asset.slug, key);
      const elsewhere = writtenElsewhere(asset, key, written);
      if (elsewhere) toast.success(elsewhere.title, { description: elsewhere.description, timeout: 10000 });
      onChanged();
    } catch (e) {
      toast.danger("Couldn't change the use", { description: e.message, timeout: 10000 });
    }
    setSaving(false);
  };
  return (
    <Select aria-label="Use" selectedKey={use} onSelectionChange={choose} isDisabled={saving} className="w-40">
      <Select.Trigger className="h-8 min-h-0 items-center py-0">
        <Select.Value />
        <Select.Indicator />
      </Select.Trigger>
      <Select.Popover>
        <ListBox aria-label="Uses">
          {USES.map((u) => (
            <ListBox.Item key={u} id={u} textValue={u}>
              {u}
              <ListBox.ItemIndicator />
            </ListBox.Item>
          ))}
        </ListBox>
      </Select.Popover>
    </Select>
  );
}

// The muted note on the asset's change held for a branch, its tooltip what changed, why and when
function PendingNote({ asset }) {
  const note = pendingNote(asset);
  if (!note) return null;
  return (
    <Tooltip delay={300}>
      <Tooltip.Trigger data-pending-note className="self-start text-xs text-muted wrap-anywhere">
        {note.text}
      </Tooltip.Trigger>
      <Tooltip.Content>
        <p className="text-xs">{note.changes}</p>
        <p className="text-xs text-muted">{`${note.why} · ${relativeTime(note.at)}`}</p>
      </Tooltip.Content>
    </Tooltip>
  );
}

// The asset's entry in its project's main folder's assets.json as Spiffa sees it (with the change held for a branch laid
// on it), what other checkouts hold of it, the files that are not the accepted version's, and what is wrong with the
// file; none of them, no section
function EntrySection({ asset, onChanged }) {
  const e = asset.entry;
  const elsewhere = asset.elsewhere ?? [];
  const warnings = asset.fileWarnings ?? [];
  if (!e && !asset.fileProblem && elsewhere.length === 0 && !asset.pending) return null;
  const [use, ...lines] = entryLines(asset);
  return (
    <section aria-labelledby="entry-title" className="flex flex-col gap-2">
      <Title id="entry-title">assets.json</Title>
      <div className="flex flex-col gap-3 px-2">
        {e && (
          <>
            <dl className="flex flex-col gap-3">
              <Meta label={use.label}>
                <UseSelect asset={asset} use={use.value} onChanged={onChanged} />
              </Meta>
              {lines.map((l) => (
                <Meta key={l.label} label={l.label}>
                  <span className="text-sm tabular-nums">{l.value}</span>
                </Meta>
              ))}
            </dl>
            <p className="truncate text-xs text-muted" title={e.folder}>
              {e.folder}
            </p>
            {e.uncommitted && (
              <Chip size="sm" color="warning" variant="soft" className="self-start">
                Not committed yet
              </Chip>
            )}
          </>
        )}
        <PendingNote asset={asset} />
        {elsewhere.map((c) => (
          <p key={c.folder} className={`text-xs wrap-anywhere ${c.error ? "text-danger" : "text-muted"}`}>
            {elsewhereWords(c)}
          </p>
        ))}
        {warnings.map((w) => (
          <p key={w} className="text-xs text-warning wrap-anywhere">
            {w}
          </p>
        ))}
        {asset.fileProblem && (
          <p role="alert" className="text-xs text-danger wrap-anywhere">
            {asset.fileProblem}
          </p>
        )}
      </div>
    </section>
  );
}

// The slugs of the project's assets by the id of the entry each is bound to, read once a decision names references
function useRefSlugs(project, wanted) {
  const [slugs, setSlugs] = useState(() => new Map());
  useEffect(() => {
    if (!wanted || !project) return undefined;
    let live = true;
    api("GET", `/api/assets?project=${encodeURIComponent(project)}`).then(
      (list) => live && setSlugs(new Map(list.filter((a) => a.entryId).map((a) => [a.entryId, a.slug]))),
      () => {},
    );
    return () => {
      live = false;
    };
  }, [project, wanted]);
  return slugs;
}

// The decision log: each decision oldest first, read-only, with what it refers to and the threads it came from, and its
// Delete, which asks first
function Decisions({ asset, decisions, onChanged }) {
  const [target, setTarget] = useState(null);
  const [deleting, setDeleting] = useState(false);
  const refs = decisions.flatMap((d) => d.refs).join(" ");
  const slugs = useRefSlugs(asset.project, refs);
  if (decisions.length === 0) return null;
  const confirm = async () => {
    setDeleting(true);
    try {
      await deleteDecision(asset.slug, target.id);
      onChanged();
    } catch (e) {
      toast.danger("Couldn't delete the decision", { description: e.message, timeout: 10000 });
    }
    setDeleting(false);
    setTarget(null);
  };
  const oldestFirst = decisions.toSorted((a, b) => a.at.localeCompare(b.at));
  return (
    <section aria-labelledby="decisions-title" className="flex flex-col gap-2">
      <Title id="decisions-title">Decisions</Title>
      <ul className="flex flex-col gap-3 px-2">
        {oldestFirst.map((d) => (
          <li key={d.id} data-decision={d.id} className="flex items-start gap-2">
            <div className="flex min-w-0 flex-1 flex-col gap-1">
              <p className="text-sm wrap-anywhere">{d.text}</p>
              <p className="text-xs text-muted">{`by ${d.by.agent} · ${relativeTime(d.updated || d.at)}`}</p>
              {(d.refs.length > 0 || d.from.length > 0) && (
                <p className="flex flex-wrap gap-x-2 text-xs">
                  {d.refs.map((id) =>
                    slugs.has(id) ? (
                      <Link key={id} href={assetUrl(slugs.get(id))} className="text-xs">
                        {slugs.get(id)}
                      </Link>
                    ) : (
                      <span key={id} className="font-mono text-muted">
                        {id.slice(0, 8)}
                      </span>
                    ),
                  )}
                  {d.from.map((id) => (
                    <Link key={id} href={`#t-${id.slice(0, 8)}`} className="text-xs">
                      {`Thread ${id.slice(0, 8)}`}
                    </Link>
                  ))}
                </p>
              )}
            </div>
            <Button size="sm" variant="ghost" aria-label={`Delete the decision ${d.text}`} onPress={() => setTarget(d)}>
              Delete
            </Button>
          </li>
        ))}
      </ul>
      <AlertDialog.Backdrop isOpen={Boolean(target)} onOpenChange={(isOpen) => !isOpen && setTarget(null)} isKeyboardDismissDisabled={false}>
        <AlertDialog.Container placement="center">
          <AlertDialog.Dialog className="sm:max-w-[400px]">
            <AlertDialog.CloseTrigger />
            <AlertDialog.Header>
              <AlertDialog.Icon status="danger" />
              <AlertDialog.Heading>Delete this decision?</AlertDialog.Heading>
            </AlertDialog.Header>
            <AlertDialog.Body>
              <p className="text-sm text-muted">It is removed from assets.json.</p>
            </AlertDialog.Body>
            <AlertDialog.Footer>
              <Button slot="close" variant="tertiary">
                Cancel
              </Button>
              <Button variant="danger" isPending={deleting} onPress={confirm}>
                {pending("Delete decision")}
              </Button>
            </AlertDialog.Footer>
          </AlertDialog.Dialog>
        </AlertDialog.Container>
      </AlertDialog.Backdrop>
    </section>
  );
}

// `decisions` are the asset's decision log (api.DecisionLog's), null when it has none to read; `onChanged` reads the
// page again after a change here.
export default function Entry({ asset, decisions, onChanged }) {
  return (
    <>
      <EntrySection asset={asset} onChanged={onChanged} />
      {decisions && <Decisions asset={asset} decisions={decisions} onChanged={onChanged} />}
    </>
  );
}
