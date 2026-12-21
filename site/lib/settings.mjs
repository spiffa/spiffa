// The site's one setting: where it lives, the repository and the author, all read from tools/about.mjs, the one source
// of who made Spiffa and where it lives. There is no settings file of the site's own.
import { createRequire } from "node:module";
import { resolve } from "node:path";

const require = createRequire(import.meta.url);

// loadSettings(root) → {url, base, repo, author: {name, url}, siteUrl} from <root>/tools/about.mjs: siteUrl is its
// HOMEPAGE, url that address's origin and base its path without the trailing slash ("" at a domain's root, /docs under
// one); repo is its REPOSITORY, and the author is its AUTHOR, linked to AUTHOR_URL
export function loadSettings(root) {
  const { AUTHOR, AUTHOR_URL, HOMEPAGE, REPOSITORY } = require(resolve(root, "tools", "about.mjs"));
  const home = new URL(HOMEPAGE);
  return {
    url: home.origin,
    base: home.pathname.replace(/\/$/, ""),
    repo: REPOSITORY,
    author: { name: AUTHOR, url: AUTHOR_URL },
    siteUrl: HOMEPAGE,
  };
}

// cnameFor(settings) → the host a CNAME file names when the site is on a domain of its own, null on *.github.io
export function cnameFor({ url }) {
  const host = new URL(url).hostname;
  return host.endsWith(".github.io") ? null : host;
}
