import { useEffect, useRef, useState } from "react";
import { Button, CloseButton, FieldError, Input, Label, ListBox, Modal, Select, Switch, TextArea, TextField, toast } from "@heroui/react";
import { FileTrigger } from "react-aria-components/FileTrigger";
import { Plus } from "@gravity-ui/icons";
import { api, assetUrl, bytes, navigate } from "./api.js";
import { isUploading, sendFile, UploadLines, WAIT_FOR_UPLOADS, WaitTooltip } from "./Attachments.jsx";
import { KINDS } from "./Assets.jsx";
import { FILE_KINDS, keptFiles, kindOf, projectsOf, rolesOf, slugFrom, validSlug } from "./drop.js";
import { pending } from "./ui.jsx";
import { otherAsset } from "./project.js";
import { newId } from "./ids.js";

// The owner adds files (ui-spec.md section 32): a drop on the Assets list makes a new asset, a drop on an asset page
// publishes its next version, and Add files opens the same dialog where dropping is not possible (the phone).

const NO_PROJECT = "No project yet: an agent's first publish makes one";

// whether a drag carries files (not text or a link dragged within the page)
const carriesFiles = (e) => [...(e.dataTransfer?.types ?? [])].includes("Files");

// Files dragged over the page: while they are, an overlay reads `label`; dropped, they go to `onDrop(files)`. A
// disabled zone shows nothing and takes nothing, but still keeps the browser from opening a dropped file in place of
// the page (as while the dialog is open).
export function DropZone({ label, isDisabled = false, onDrop }) {
  const [over, setOver] = useState(false);
  const dropRef = useRef(onDrop);
  dropRef.current = onDrop;
  useEffect(() => {
    // dragenter and dragleave come for every element passed over: the drag is over the page while more came in
    let depth = 0;
    const enter = (e) => {
      if (!carriesFiles(e)) return;
      e.preventDefault();
      depth += 1;
      if (!isDisabled) setOver(true);
    };
    const overPage = (e) => {
      if (!carriesFiles(e)) return;
      e.preventDefault();
      e.dataTransfer.dropEffect = isDisabled ? "none" : "copy";
    };
    const leave = (e) => {
      if (!carriesFiles(e)) return;
      depth = Math.max(0, depth - 1);
      if (depth === 0) setOver(false);
    };
    const drop = (e) => {
      if (!carriesFiles(e)) return;
      e.preventDefault();
      depth = 0;
      setOver(false);
      const files = [...e.dataTransfer.files];
      if (!isDisabled && files.length) dropRef.current(files);
    };
    window.addEventListener("dragenter", enter);
    window.addEventListener("dragover", overPage);
    window.addEventListener("dragleave", leave);
    window.addEventListener("drop", drop);
    return () => {
      window.removeEventListener("dragenter", enter);
      window.removeEventListener("dragover", overPage);
      window.removeEventListener("dragleave", leave);
      window.removeEventListener("drop", drop);
    };
  }, [isDisabled]);
  if (!over) return null;
  return (
    // the page under it dimmed and blurred, and the words on an overlay surface: readable over any table, in either theme
    <div aria-hidden data-drop-zone className="pointer-events-none fixed inset-4 z-50 grid place-items-center rounded-3xl border-2 border-dashed border-accent bg-background/85 backdrop-blur-sm">
      <p className="rounded-2xl bg-overlay px-6 py-3 text-lg font-medium text-foreground shadow-overlay">{label}</p>
    </div>
  );
}

// Add files: the file picker for one file or more; with no `capture`, a phone offers its camera too.
export function AddFilesButton({ onSelect, className }) {
  return (
    <FileTrigger allowsMultiple onSelect={(list) => list?.length && onSelect([...list])}>
      <Button size="sm" variant="tertiary" className={className}>
        <Plus aria-hidden />
        Add files
      </Button>
    </FileTrigger>
  );
}

// The dialog's files on their way to the server, each {id, file, role, sent, state, from, hash, refused} (sendFile):
// each starts uploading as the dialog opens; a file over the server's uploadMax is refused in its row in planUpload's
// words and never sent; one that ends without its blob keeps its state until `retry(id)`; `remove(id)` takes one off
// (stopping it and deleting it on the server), and closing the dialog stops them all.
function useDialogFiles(files, roles) {
  const [rows, setRows] = useState(() =>
    files.map((file, i) => ({ id: newId(), file, name: file.name, size: file.size, role: roles[i], sent: 0, state: "uploading", from: null, hash: null, refused: null })),
  );
  const stops = useRef(new Map());
  // `update(row)` answers the fields of row `id` that change
  const change = (id, update) => setRows((list) => list.map((r) => (r.id === id ? { ...r, ...update(r) } : r)));
  const start = (row) => {
    const stop = new AbortController();
    stops.current.set(row.id, stop);
    change(row.id, () => ({ state: "uploading" }));
    sendFile(row.file, {
      signal: stop.signal,
      change: (update) => change(row.id, update),
      refuse: (refused) => change(row.id, () => ({ refused, state: null })),
    }).then((blob) => blob && !stop.signal.aborted && change(row.id, () => ({ hash: blob.hash, state: null })));
  };
  useEffect(() => {
    // started here, so a remount (React's strict checks) starts again what its cleanup stopped
    for (const row of rows) if (!row.refused && !row.hash) start(row);
    const all = stops.current;
    return () => {
      for (const stop of all.values()) stop.abort();
      all.clear();
    };
    // once, as the dialog opens
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);
  return {
    rows,
    setRoles: (next) => setRows((list) => list.map((r, i) => ({ ...r, role: next[i] }))),
    setRole: (id, role) => change(id, () => ({ role })),
    retry: (id) => start(rows.find((r) => r.id === id)),
    remove: (id) => {
      stops.current.get(id)?.abort();
      setRows((list) => list.filter((r) => r.id !== id));
    },
  };
}

// A role Select's choices: the file kinds' roles and reference, with `extra` (an asset's own kind role, as scene)
const roleChoices = (extra) => [...new Set([...FILE_KINDS, extra, "reference"].filter(Boolean))];

// A file's row: its name and size, its role, and under them its UploadLines while it uploads or once it ended without
// its blob; a refused one says why.
function FileRow({ row, choices, onRole, onRetry, onRemove }) {
  const { file } = row;
  return (
    <li className="flex flex-col gap-2 py-3" data-file={file.name}>
      <div className="flex items-center gap-3">
        <div className="flex min-w-0 flex-1 flex-col">
          <span className="truncate text-sm font-medium">{file.name}</span>
          <span className="text-xs text-muted tabular-nums">{bytes(file.size)}</span>
        </div>
        <Select variant="secondary" aria-label={`Role of ${file.name}`} selectedKey={row.role} onSelectionChange={(key) => key !== null && onRole(String(key))} className="w-36 shrink-0">
          <Select.Trigger className="h-8 min-h-0 items-center py-0">
            <Select.Value />
            <Select.Indicator />
          </Select.Trigger>
          <Select.Popover>
            <ListBox aria-label="Roles">
              {choices.map((role) => (
                <ListBox.Item key={role} id={role} textValue={role}>
                  <span className="font-mono text-sm">{role}</span>
                  <ListBox.ItemIndicator />
                </ListBox.Item>
              ))}
            </ListBox>
          </Select.Popover>
        </Select>
        <CloseButton aria-label={`Remove ${file.name}`} onPress={onRemove} />
      </div>
      {row.refused ? <p className="text-xs text-danger">{row.refused}</p> : !row.hash && <UploadLines upload={row} onRetry={onRetry} />}
    </li>
  );
}

// The next number a version of the asset takes: one past its highest, drafts too, as the server numbers them
const nextNumber = (asset) => Math.max(0, ...asset.versions.map((v) => v.number)) + 1;

// The words a drop over the asset page reads, or null where files go to no version (a code review, a text kept in git)
export const dropLabel = (asset) => (asset.kind !== "code" && !asset.meta?.git ? `Drop to publish v${nextNumber(asset)}` : null);

// The dialog for `files` (File objects) the owner dropped or picked. With `asset` (an asset page's detail) it
// publishes that asset's next version, keeping the newest version's other files unless the owner says not to; without
// it makes a new asset whose v1 holds them, in a project of the assets there are, its slug none of theirs (archived
// ones too). `onClose()` closes it; a published version is opened.
export function AddFilesDialog({ files, asset = null, onClose }) {
  const [name, setName] = useState(() => (files[0]?.name ?? "").replace(/\.[^.]+$/, ""));
  const [kind, setKind] = useState(() => (asset ? asset.kind : kindOf(files)));
  const [slug, setSlug] = useState(() => slugFrom(files[0]?.name ?? ""));
  // every asset there is, archived ones too, whatever the list's search shows (a slug must be none of theirs, and the
  // projects are theirs): {assets, slugs}; null while they load, {error} when they could not be read
  const [known, setKnown] = useState(null);
  const projects = known?.assets ? projectsOf(known.assets) : [];
  // the project the owner chose; until then the newest asset's
  const [chosenProject, setProject] = useState(null);
  const project = chosenProject ?? projects[0]?.folder ?? null;
  const [note, setNote] = useState("");
  const [keep, setKeep] = useState(true);
  const [sending, setSending] = useState(false);
  // the newest version's files, which the next one keeps: null while they load, {error} when they could not be read
  const [before, setBefore] = useState(asset?.latest ? null : []);
  const uploads = useDialogFiles(files, rolesOf(files, kind));
  const { rows } = uploads;

  useEffect(() => {
    if (asset) return undefined;
    let current = true;
    Promise.all([api("GET", "/api/assets"), api("GET", "/api/assets?archived=1")]).then(
      ([listed, archived]) => current && setKnown({ assets: listed, slugs: new Set([...listed, ...archived].map((a) => a.slug)) }),
      (e) => current && setKnown({ error: e.message }),
    );
    return () => {
      current = false;
    };
  }, [asset]);

  const latest = asset?.latest?.number;
  useEffect(() => {
    if (!latest) return undefined;
    let current = true;
    api("GET", `/api/assets/${asset.slug}/-/versions/${latest}`).then(
      (v) => current && setBefore(v.files),
      (e) => current && setBefore({ error: e.message }),
    );
    return () => {
      current = false;
    };
  }, [asset?.slug, latest]);

  const slugError = asset
    ? null
    : !validSlug(slug)
      ? "Use lowercase letters, digits, '.', '_', '-' and '/', each part starting with a letter or digit"
      : known?.error
        ? `Couldn't read the assets to check the slug: ${known.error}`
        : known?.slugs.has(slug)
          ? "Another asset has this slug"
          : null;
  const uploaded = rows.length > 0 && rows.every((r) => r.hash);
  // a version that keeps the files before it waits for them, so none is left out unasked
  const ready = uploaded && (asset ? !keep || Array.isArray(before) : Boolean(name.trim() && kind && known?.slugs && !slugError && project));
  const target = asset ? asset.slug : slug;
  const action = asset ? `Publish v${nextNumber(asset)}` : "Create";

  const chooseKind = (next) => {
    setKind(next);
    uploads.setRoles(rolesOf(rows.map((r) => r.file), next));
  };
  const send = async () => {
    setSending(true);
    const dropped = rows.map((r) => ({ hash: r.hash, role: r.role, name: r.file.name }));
    const body = asset
      ? { files: [...dropped, ...(keep ? keptFiles(before, dropped, asset.kind) : [])], note }
      : { kind, name: name.trim(), project, files: dropped, note };
    try {
      // a new asset is published in the project chosen, named by its folder, never the page's (on /assets, none)
      const where = asset ? "" : `?project=${encodeURIComponent(project)}`;
      const v = await api("POST", `/api/assets/${target}/-/versions${where}`, body);
      onClose();
      // a new asset opens in the project it was made in, wherever the page was
      const made = asset ? null : projects.find((p) => p.folder === project);
      navigate(made ? otherAsset(made.handle, target).url(v.number) : assetUrl(target, v.number));
    } catch (e) {
      toast.danger(asset ? `Couldn't publish ${asset.name}` : `Couldn't create ${name.trim() || slug}`, { description: e.message, timeout: 10000 });
      setSending(false);
    }
  };

  // why Create or Publish waits: a row still uploading, or no project to put a new asset in
  const waitsFor = rows.some(isUploading) ? WAIT_FOR_UPLOADS : !asset && known?.assets && projects.length === 0 ? NO_PROJECT : null;
  const createButton = (
    <Button isDisabled={!ready} isPending={sending} onPress={send}>
      {pending(action)}
    </Button>
  );
  return (
    <Modal.Backdrop isOpen isDismissable={!sending} isKeyboardDismissDisabled={sending} onOpenChange={(open) => !open && onClose()}>
      <Modal.Container placement="center" size="md" scroll="inside">
        <Modal.Dialog aria-label={asset ? `New version of ${asset.name}` : "New asset"}>
          <Modal.CloseTrigger />
          <Modal.Header>
            <Modal.Heading>{asset ? `New version of ${asset.name}` : "New asset"}</Modal.Heading>
          </Modal.Header>
          <Modal.Body className="flex flex-col gap-4">
            {!asset && (
              <>
                <TextField value={name} onChange={setName}>
                  <Label>Name</Label>
                  <Input variant="secondary" autoComplete="off" />
                </TextField>
                <Select variant="secondary" selectedKey={kind} onSelectionChange={(key) => key !== null && chooseKind(String(key))} placeholder="Choose a kind">
                  <Label>Kind</Label>
                  <Select.Trigger>
                    <Select.Value />
                    <Select.Indicator />
                  </Select.Trigger>
                  <Select.Popover>
                    <ListBox aria-label="Kinds">
                      {FILE_KINDS.map((k) => (
                        <ListBox.Item key={k} id={k} textValue={KINDS[k].noun}>
                          {KINDS[k].noun}
                          <ListBox.ItemIndicator />
                        </ListBox.Item>
                      ))}
                    </ListBox>
                  </Select.Popover>
                </Select>
                <TextField value={slug} onChange={setSlug} isInvalid={Boolean(slugError)}>
                  <Label>Slug</Label>
                  <Input variant="secondary" className="font-mono" autoComplete="off" spellCheck={false} />
                  <FieldError>{slugError}</FieldError>
                </TextField>
                <Select variant="secondary" selectedKey={project} onSelectionChange={(key) => key !== null && setProject(String(key))} placeholder="No project yet" isDisabled={projects.length === 0}>
                  <Label>Project</Label>
                  <Select.Trigger>
                    {/* the folder's name; its whole path in the list, where a phone has room for it */}
                    <Select.Value>{({ isPlaceholder, defaultChildren }) => (isPlaceholder ? defaultChildren : projects.find((p) => p.folder === project)?.label)}</Select.Value>
                    <Select.Indicator />
                  </Select.Trigger>
                  <Select.Popover>
                    <ListBox aria-label="Projects">
                      {projects.map((p) => (
                        <ListBox.Item key={p.folder} id={p.folder} textValue={p.label}>
                          <div className="flex min-w-0 flex-col">
                            <span className="truncate text-sm">{p.label}</span>
                            <span className="truncate text-xs text-muted">{p.folder}</span>
                          </div>
                          <ListBox.ItemIndicator />
                        </ListBox.Item>
                      ))}
                    </ListBox>
                  </Select.Popover>
                </Select>
              </>
            )}
            <ul aria-label="Files" className="flex flex-col divide-y divide-separator">
              {rows.map((row) => (
                <FileRow
                  key={row.id}
                  row={row}
                  choices={roleChoices(asset?.kind)}
                  onRole={(role) => uploads.setRole(row.id, role)}
                  onRetry={() => uploads.retry(row.id)}
                  onRemove={() => uploads.remove(row.id)}
                />
              ))}
            </ul>
            {latest && (
              <Switch isSelected={keep} onChange={setKeep}>
                <Switch.Content>
                  <Switch.Control>
                    <Switch.Thumb />
                  </Switch.Control>
                  <Label className="text-sm">{`Keep the other files of v${latest}`}</Label>
                </Switch.Content>
              </Switch>
            )}
            {keep && before?.error && <p className="text-xs text-danger">{`Couldn't read the files of v${latest}: ${before.error}`}</p>}
            <TextField value={note} onChange={setNote}>
              <Label>Note</Label>
              <TextArea variant="secondary" rows={2} placeholder="What this is (optional)" />
            </TextField>
          </Modal.Body>
          <Modal.Footer>
            <Button slot="close" variant="tertiary" isDisabled={sending}>
              Cancel
            </Button>
            <WaitTooltip reason={waitsFor}>{createButton}</WaitTooltip>
          </Modal.Footer>
        </Modal.Dialog>
      </Modal.Container>
    </Modal.Backdrop>
  );
}
