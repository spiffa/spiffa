// What the asset page (ui-spec.md section 24) shows of an asset's assets.json entry (api.AssetEntry), apart from React.

// the uses an entry may have, as the server's assetsfile.Uses
export const USES = ["game", "marketing", "store", "reference"];

// The entry's Use, Status and Version, as {label, value}; none without an entry
export function entryLines(asset) {
  const e = asset.entry;
  if (!e) return [];
  return [
    { label: "Use", value: e.use },
    { label: "Status", value: e.status },
    { label: "Version", value: e.version ? `v${e.version}` : "none" },
  ];
}

// What another checkout holds of the asset (api.EntryCopy), as the server's EntryCopyWords: "on <branch>: <status>
// v<N>, not merged", and ", not committed yet" when it is not; a file that cannot be read, "on <branch>: <its error>";
// a detached checkout named by its folder
export const elsewhereWords = (c) =>
  c.error
    ? `on ${c.branch || c.folder}: ${c.error}`
    : `on ${c.branch || c.folder}: ${c.status} v${c.version}, not merged${c.uncommitted ? ", not committed yet" : ""}`;

// The toast an approve's write to assets.json (the verdict's api.AssetsWrite) needs, as {danger, title, description}:
// a write that failed, with its error, or one that went to another checkout's file, since the version's own has none
// (its target), with its message; null for none, for a write where it was meant to go or nothing to write
export function approveNote(written) {
  if (written?.held) return null; // the asset's assets.json section says it waits for a branch (pendingNote)
  if (written?.error) return { danger: true, title: "Approved, but assets.json was not updated", description: written.error };
  if (written?.target) return { danger: false, title: "Approved; assets.json updated in another checkout", description: written.message };
  return null;
}

// "v8 in assets.json" for a version the entry maps to one of its versions, else null
export const entryVersionChip = (brief) => (brief.entryVersion ? `v${brief.entryVersion} in assets.json` : null);

// Whether the asset has a decision log to read: a whole asset of a project, not a code review or a text in git (the
// server's writable)
export const keepsDecisions = (asset) => asset.kind !== "code" && !asset.meta?.git && !asset.slug.includes("/") && Boolean(asset.project);

// The note a use change (setEntryUse's api.AssetsWrite) needs when it was written to another checkout's assets.json
// than the main folder's the panel shows, as {title, description}; null when it went to the main folder's. The
// checkout is named by its branch when the asset's elsewhere knows it, else by its folder.
export function writtenElsewhere(asset, use, written) {
  if (!written?.folder || written.folder === asset.entry?.folder) return null;
  const copy = (asset.elsewhere ?? []).find((c) => c.folder === written.folder);
  const where = copy?.branch || written.folder;
  return {
    title: `Use set to ${use} on ${where}`,
    description: `This panel shows the main folder's assets.json, which keeps ${asset.entry?.use ?? "its use"} until ${where} is merged.`,
  };
}

// The muted note on the asset's change of assets.json held for a branch (api.PendingChange), since Spiffa never writes
// the main checkout, as {text, changes, why, at}: "assets.json: 1 change waiting for a branch", or once an agent picked
// it, "assets.json: 1 change picked into <branch>, waiting for its merge", the branch of the checkout it went into,
// else its folder; null for none
export function pendingNote(asset) {
  const p = asset.pending;
  if (!p) return null;
  const where = p.pickedBranch || p.pickedFolder;
  const text = p.picked ? `assets.json: 1 change picked into ${where}, waiting for its merge` : "assets.json: 1 change waiting for a branch";
  return { text, changes: p.changes, why: p.why, at: p.updated || p.held };
}
