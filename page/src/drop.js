// What files the owner drops or adds become (ui-spec.md section 32): the kind and roles Spiffa guesses, a slug from a
// name, the files a new version keeps of the one before, and the projects a new asset can go into.

// the kinds an owner's files make, each its first file's role
export const FILE_KINDS = ["image", "text", "model", "audio", "video"];

// the folder an asset comes from: a code review's checkout, else its project's folder (its git common dir without
// .git); "" when it has neither
export const folderOf = (a) => a.repo || a.project.replace(/\/\.git$/, "");

const extension = (name) => name.slice(name.lastIndexOf(".") + 1 || name.length).toLowerCase();
const stem = (name) => (name.lastIndexOf(".") > 0 ? name.slice(0, name.lastIndexOf(".")) : name);

// what one file is by its type, with its name for the types a browser often leaves out (.md, .txt, .glb); null for
// anything else
function fileKind({ name, type }) {
  const top = type.split("/")[0];
  if (top === "image" || top === "audio" || top === "video") return top;
  if (type === "text/markdown" || type === "text/plain") return "text";
  if (type === "model/gltf-binary") return "model";
  if (type) return null;
  return { md: "text", markdown: "text", txt: "text", glb: "model" }[extension(name)] ?? null;
}

// The kind of asset the files make: the first file's; null when it is none Spiffa guesses, and the dialog asks.
export const kindOf = (files) => (files.length ? fileKind(files[0]) : null);

// Each file's role in a version of `kind`: the kind's own role for the first file of that kind, reference for the
// others. (A role needs the whole list: the first file of the kind need not be the first file.)
export function rolesOf(files, kind) {
  const first = kind ? files.findIndex((f) => fileKind(f) === kind) : -1;
  return files.map((_, i) => (i === first ? kind : "reference"));
}

// A slug from a name: its stem in lowercase, accents folded ("ä" → "a"), any other character a dash, cut to the slug
// pattern (a letter or digit first, at most 120 characters, no dash or dot last).
export function slugFrom(name) {
  return stem(name.trim())
    .normalize("NFD")
    .replace(/\p{M}/gu, "")
    .toLowerCase()
    .replace(/[^a-z0-9._-]+/g, "-")
    .replace(/-{2,}/g, "-")
    .replace(/^[^a-z0-9]+/, "")
    .slice(0, 120)
    .replace(/[-._]+$/, "");
}

// The slug pattern the server checks (store.CheckSlug): lowercase letters, digits, '.', '_', '-' and '/', each part
// between slashes starting with a letter or a digit, at most 120 characters.
export const validSlug = (slug) => /^[a-z0-9][a-z0-9._/-]{0,119}$/.test(slug) && slug.split("/").every((part) => /^[a-z0-9]/.test(part));

// The files of the version before that a new one keeps (FileInput: hash, role, name) for an asset of `kind`: those
// still stored that no dropped file replaces. A kind's role (a file kind's, or the asset's own, as scene) holds one
// file, so a dropped file in it replaces the one before whatever its name; a file in any other role (reference) is
// replaced only by a dropped one of the same role and name.
export const keptFiles = (prev, dropped, kind) => {
  const single = new Set([...FILE_KINDS, kind]);
  const replaced = (f) => dropped.some((d) => d.role === f.role && (single.has(f.role) || d.name === f.name));
  return prev.filter((f) => !f.missing && !f.purged && !replaced(f)).map(({ hash, role, name }) => ({ hash, role, name }));
};

// The projects a new asset can go into: the distinct folders of the listed assets (folderOf), the newest asset's
// first; each {folder, label, handle}, label the folder's last part and handle its project's.
export function projectsOf(assets) {
  const folders = [...assets]
    .sort((a, b) => b.updated.localeCompare(a.updated))
    .map(folderOf)
    .filter(Boolean);
  const handles = new Map(assets.map((a) => [folderOf(a), a.handle ?? ""]));
  return [...new Set(folders)].map((folder) => ({ folder, label: folder.split("/").filter(Boolean).at(-1) ?? folder, handle: handles.get(folder) }));
}
