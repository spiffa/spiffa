// The project the page is in (ui-spec.md section 39): the handle of its address, /p/<handle>/…, and the one used last
// on this device, which / opens.

const KEY = "spiffa:project";

// the handle of the addresses of the assets in no project, /p/-/a/<slug> (the server's service.NoProjectRef), which no
// project takes: there the API finds an asset by its slug in no project alone, even when a project's asset has it too
export const NO_PROJECT = "-";

// the handle of the address the page is at, /p/<handle>/…, NO_PROJECT included; null outside one
export function addressHandle() {
  return globalThis.location?.pathname.match(/^\/p\/([^/]+)/)?.[1] ?? null;
}

// the project of the address the page is at, null outside a project and at the addresses of no project (/p/-/…)
export function currentHandle() {
  const h = addressHandle();
  return h === NO_PROJECT ? null : h;
}

// keeps h as the project used last on this device; a browser that keeps nothing keeps none
export function rememberHandle(h) {
  try {
    localStorage.setItem(KEY, h);
  } catch {
    // storage refused
  }
}

// the project used last on this device, null for none
export function lastHandle() {
  try {
    return localStorage.getItem(KEY);
  } catch {
    return null;
  }
}

// the address of a project's page: its assets, or `rest` in it ("requests", "settings", "a/<slug>")
export const projectUrl = (h, rest = "") => `/p/${h}/${rest}`;

// An asset's name by its project, whatever page names it: <project>:<slug> as it is, a slug alone in the address's
// project (NO_PROJECT outside one). What a note stores of the page it was made on (anchor.page) is named so, and an old
// note's slug alone is read as the page's.
export function absoluteName(name) {
  if (typeof name !== "string" || name.includes(":")) return name;
  return `${addressHandle() ?? NO_PROJECT}:${name}`;
}

// An asset's name as the page shows it: its slug, with its project for one named <project>:<slug>
export function assetName(name) {
  const at = typeof name === "string" ? name.indexOf(":") : -1;
  if (at < 0) return name;
  const project = name.slice(0, at);
  return `${name.slice(at + 1)} (${project === NO_PROJECT ? "no project" : project})`;
}

// Another asset, in the project with handle h ("" or null for none), as a link or a compare names it, whatever page
// names it: url(n) is its page (or version n's) in its own project, /p/-/a/<slug> for none, and api(rest) the API
// address /api/assets/<slug><rest> with that project, which api() keeps.
export function otherAsset(h, slug) {
  const project = h || NO_PROJECT;
  return {
    url: (n) => projectUrl(project, n ? `a/${slug}/v/${n}` : `a/${slug}`),
    api: (rest = "") => `/api/assets/${slug}${rest}${rest.includes("?") ? "&" : "?"}project=${project}`,
  };
}

// the address of the assets the page belongs to: the current project's, no project's (/assets) at /p/-/…, else / (which
// opens the one used last)
export const homeUrl = () => {
  const h = addressHandle();
  if (h === NO_PROJECT) return "/assets";
  return h ? projectUrl(h) : "/";
};
