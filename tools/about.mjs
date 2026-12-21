// Who made Spiffa and where it lives: the one source of these facts. Every manifest, NOTICE and doc that names the
// author, the repository or the website says the same, and the leak scan (tools/leak-scan.mjs) never flags the
// public spans in PUBLIC.
export const AUTHOR = "Timo Korkalainen";
export const EMAIL = "timo@timokorkalainen.net";
// the author's own page, where the site's footer links his name
export const AUTHOR_URL = "https://github.com/timokorkalainen";
export const REPOSITORY = "https://github.com/spiffa/spiffa";
export const HOMEPAGE = "https://spiffa.github.io/";
// the repository the website is published from (site/publish.mjs), its branch gh-pages
export const SITE_REPOSITORY = "https://github.com/spiffa/spiffa.github.io";
// the Go module path: the repository without its scheme
export const MODULE = REPOSITORY.replace(/^https:\/\//, "");
export const COPYRIGHT = `Copyright 2026 ${AUTHOR}`;
// the spans of text that name the author or where Spiffa lives
export const PUBLIC = [`${AUTHOR} <${EMAIL}>`, EMAIL, AUTHOR, AUTHOR_URL, MODULE, new URL(HOMEPAGE).host];
