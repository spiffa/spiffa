// The listening room of a version (ui-spec.md section 34, Listening room), pure. Three kinds:
//   - mixes: a file of role mix:<mix> named <situation>.<ext> is a cell; rows are the situations in order of first
//     appearance, columns the mixes in file order, and a situation:<situation> sound is that row's Reference;
//   - candidates: with no mix:* files, two or more sounds among `audio`, `variant:*` and `reference` are one row,
//     "Candidates", a column per `audio` file (its name) and per variant ("A"–"D") in file order, then `reference`;
//   - compared: a version compared with another (?vs=) is a row per sound of this version and a column per version,
//     "A · v3" and "B · v4", B's cell the other version's file of the same role and name.

const isSound = (file) => file.mime?.startsWith("audio/");
// a file as the address names it (views/index.js fileParam)
const param = (file) => `${file.role}:${file.name}`;
const stem = (name) => name.replace(/\.[^.]*$/, "");
const unique = (list) => [...new Set(list)];
// the row of a room of candidates, and the column of a Reference
export const CANDIDATES = "Candidates";
export const REFERENCE = "Reference";

// labels made unique by a number after the second and later of the same: "Reference", "Reference 2"
function numbered(labels) {
  const seen = new Map();
  return labels.map((label) => {
    const n = (seen.get(label) ?? 0) + 1;
    seen.set(label, n);
    return n === 1 ? label : `${label} ${n}`;
  });
}

function mixRoom(sounds, mixes) {
  const rows = unique(mixes.map((f) => stem(f.name)));
  const cols = unique(mixes.map((f) => f.role.slice("mix:".length)));
  return {
    kind: "mixes",
    rows,
    cols,
    cell: (row, col) => mixes.find((f) => f.role === `mix:${col}` && stem(f.name) === row) ?? null,
    reference: (row) => sounds.find((f) => f.role === `situation:${row}`) ?? null,
  };
}

const CANDIDATE = /^(audio|variant:[a-d]|reference)$/;
function candidateRoom(sounds) {
  const files = sounds.filter((f) => CANDIDATE.test(f.role));
  const ordered = [...files.filter((f) => f.role !== "reference"), ...files.filter((f) => f.role === "reference")];
  if (ordered.length < 2) return null;
  const label = (f) => (f.role === "audio" ? f.name : f.role === "reference" ? REFERENCE : f.role.slice("variant:".length).toUpperCase());
  const cols = numbered(ordered.map(label));
  return { kind: "candidates", rows: [CANDIDATES], cols, cell: (row, col) => (row === CANDIDATES ? (ordered[cols.indexOf(col)] ?? null) : null), reference: () => null };
}

function comparedRoom(version, other, sounds) {
  if (sounds.length === 0) return null;
  const names = sounds.map((f) => f.name);
  const rows = sounds.map((f) => (names.indexOf(f.name) === names.lastIndexOf(f.name) ? f.name : param(f)));
  const cols = [`A · v${version.number}`, `B · v${other.number}`];
  const of = (row) => sounds[rows.indexOf(row)];
  return {
    kind: "compared",
    rows,
    cols,
    cell(row, col) {
      const a = of(row);
      if (!a || !cols.includes(col)) return null;
      return col === cols[0] ? a : (other.files.find((f) => isSound(f) && param(f) === param(a)) ?? null);
    },
    reference: () => null,
  };
}

// roomOf(version, other?) → {kind, rows, cols, cell(row, col) → file|null, reference(row) → file|null}, or null when
// there is nothing to switch between; `other` the version compared with it.
export function roomOf(version, other = null) {
  const sounds = version.files.filter(isSound);
  if (other) return comparedRoom(version, other, sounds);
  const mixes = sounds.filter((f) => f.role.startsWith("mix:"));
  return mixes.length ? mixRoom(sounds, mixes) : candidateRoom(sounds);
}

// The room as it is drawn and walked: {room, rows, cols, cells}, cols with a last "Reference" column when a row has one
// (a room of mixes), cells[row][col] a file or null.
export function gridOf(room) {
  const references = room.rows.map((row) => room.reference(row));
  const withReference = references.some(Boolean);
  return {
    room,
    rows: room.rows,
    cols: withReference ? [...room.cols, REFERENCE] : room.cols,
    cells: room.rows.map((row, r) => [...room.cols.map((col) => room.cell(row, col)), ...(withReference ? [references[r]] : [])]),
  };
}

// every file of the grid, row by row
export const filesOf = (grid) => grid.cells.flat().filter(Boolean);

// The cell of the file `id` in `grid`, {row, col, file, key}, or null: `key` is what the address's `cell` says of it
// (docs/automation.md): <mix>~<situation> for a mix's cell, vs~<role>:<name> for the compared version's, else null, as
// the address's `file` names it.
export function cellAt(grid, id) {
  for (const [row, files] of grid.cells.entries()) {
    const col = files.findIndex((f) => f?.id === id);
    if (col < 0) continue;
    const file = files[col];
    const { kind, rows, cols } = grid.room;
    const key = kind === "mixes" && col < cols.length ? `${cols[col]}~${rows[row]}` : kind === "compared" && col === 1 ? `vs~${param(file)}` : null;
    return { row, col, file, key };
  }
  return null;
}

// The file the address names in `grid` (`cell`, else `file`, as address.js reads them), else the grid's first.
export function addressed(grid, { cell, file }) {
  const files = filesOf(grid);
  const byCell = cell && files.find((f) => cellAt(grid, f.id).key === cell);
  // `file` names a file of this version: in a comparison, of column A
  const byFile = file && grid.cells.map((row) => row.find((f, col) => f && param(f) === file && !(grid.room.kind === "compared" && col === 1))).find(Boolean);
  return byCell || byFile || files[0] || null;
}

// The file a room key moves to from the file `id` (audio/keys.js's actions): mix {index} the column of the row,
// situation {by} the row before or after in the same column; null when there is none.
export function moveFrom(grid, id, action) {
  const at = cellAt(grid, id);
  if (!at) return null;
  if (action.type === "mix") return grid.cells[at.row][action.index] ?? null;
  if (action.type === "situation") return grid.cells[at.row + action.by]?.[at.col] ?? null;
  return null;
}
