// How the asset list groups and filters its rows by category (ui-spec.md section 37), apart from React. A row's
// `category` is a path such as environment/trees, a part's its root's, missing or "" for none.

// the group of the rows with no category, last
export const NONE = "";

// paths in order segment by segment, so each comes right before those under it (environment, environment/trees,
// then environment-sounds, though "-" sorts before "/")
const byPath = (a, b) => {
  const [x, y] = [a.replaceAll("/", "\0"), b.replaceAll("/", "\0")];
  return x < y ? -1 : x > y ? 1 : 0;
};

// whether a row is kept when `chosen` is the filter: the category itself and those under it ("environment" keeps
// "environment/trees", not "environmental"); "" keeps every row
export function inCategory(row, chosen) {
  if (!chosen) return true;
  const category = row.category ?? NONE;
  return category === chosen || category.startsWith(`${chosen}/`);
}

// the filter's options: every category of the rows and each path above one, sorted, each labelled by its last segment,
// `depth` its segments above it
export function categoryOptions(rows) {
  const paths = new Set();
  for (const { category } of rows) {
    if (!category) continue;
    const segments = category.split("/");
    for (let i = 1; i <= segments.length; i++) paths.add(segments.slice(0, i).join("/"));
  }
  return [...paths].sort(byPath).map((id) => {
    const segments = id.split("/");
    return { id, label: segments.at(-1), depth: segments.length - 1 };
  });
}

// The rows in groups, one per category path, sorted, "No category" (key "") last, each group's rows in the order
// given; null when no row has a category. `label` reads the path with " / " between its segments.
export function groupRows(rows) {
  if (!rows.some((r) => r.category)) return null;
  const groups = new Map();
  for (const row of rows) {
    const key = row.category || NONE;
    groups.set(key, [...(groups.get(key) ?? []), row]);
  }
  const keys = [...groups.keys()].filter((k) => k !== NONE).sort(byPath);
  if (groups.has(NONE)) keys.push(NONE);
  return keys.map((key) => ({ key, label: key === NONE ? "No category" : key.split("/").join(" / "), rows: groups.get(key) }));
}
