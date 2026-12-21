import { api } from "../api.js";

// The source of a text file of version n of an asset, from the server's text route (GET …/versions/{n}/text), which
// reads it from its blob or from git and lets the browser keep it (its ETag names its bytes). It fails as api() does;
// a text over 2 MB with status 413.
export function textSource(slug, n, file) {
  const q = new URLSearchParams({ role: file.role, name: file.name });
  return api("GET", `/api/assets/${slug}/-/versions/${n}/text?${q}`);
}

// the most text the page draws (the server's service.MaxText): a larger one is downloaded, never shown
export const MAX_TEXT = 2 << 20;

// The source of a file of item `item` of a code review's version n, by its path, on its side ("new": at the item's
// head; "old": where the head left its base), from the server's item file route (GET …/versions/{n}/items/{item}/file),
// kept by the browser as the text route's is. It fails as api() does.
export function reviewSource(slug, n, item, { path, side }) {
  const q = new URLSearchParams({ path, side });
  return api("GET", `/api/assets/${slug}/-/versions/${n}/items/${item}/file?${q}`);
}
