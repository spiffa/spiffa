// The files a model's look is given (render-profiles.md, ctx.files): every file of its version the page can load, by
// role, as URLs. No React, so that node's tests read it.

// the files of `files` (api.File) that urlOf(file) gives a URL for, by role. Of the files of one role, the one whose
// meta.models names `drawn`, the role of the model the panel draws, is the role's, as a version with several flow maps
// names in each the models it paints (spiffa publish --file-meta, the import's meta.models); else the role's last file
export function lookFilesOf(files, drawn, urlOf) {
  const paints = (f) => Array.isArray(f.meta?.models) && f.meta.models.includes(drawn);
  const loadable = files.map((f) => [f, urlOf(f)]).filter(([, url]) => url);
  // those that paint the model drawn come last, so that each is its role's
  const ordered = [...loadable.filter(([f]) => !paints(f)), ...loadable.filter(([f]) => paints(f))];
  return Object.fromEntries(ordered.map(([f, url]) => [f.role, url]));
}

// As in the game, the files the look is given for each role of `roles` (the model and LOD roles its pickLod may choose),
// each with the flow map that paints that role's model (lookFilesOf): the panel hands a file it swaps to its own
// (render/panel.js setModels, filesFor)
export function lookFilesByRole(files, roles, urlOf) {
  return Object.fromEntries(roles.map((role) => [role, lookFilesOf(files, role, urlOf)]));
}

// The levels a panel's model draws among (render/panel.js setModels items' levels): the version's LOD levels
// (api.Levels, `lod`) whose files `lookFiles` gives a URL for, nearest first, each {key, label?, role (its file's role),
// file (its URL), paths, from?, size?}; null for a version with none the page can load
export function itemLevels(lod, lookFiles) {
  const levels = (lod?.levels ?? [])
    .filter((l) => lookFiles[l.file])
    .map((l) => ({
      key: l.key,
      ...(l.label && { label: l.label }),
      role: l.file,
      file: lookFiles[l.file],
      paths: l.paths ?? [],
      ...(typeof l.from === "number" && { from: l.from }),
      ...(typeof l.size === "number" && { size: l.size }),
    }));
  return levels.length ? levels : null;
}
