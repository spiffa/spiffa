// ui.mjs: draws the desktop app's own page into ../ui: index.html from ../ui-src/Page.jsx and page.css from
// ../ui-src/page.css, with the review page's components, theme, fonts and logo, as page/node_modules has them (npm ci
// in page). The files are committed, as the app is also built where no Node is; fallback.js and theme.js in ../ui are
// written by hand. With --check it only tells which files are not as drawn, and fails.
//   node app/tools/ui.mjs [--check]
import { execFileSync } from "node:child_process";
import { mkdtempSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { createRequire } from "node:module";
import { dirname, join } from "node:path";
import { fileURLToPath, pathToFileURL } from "node:url";

const top = join(dirname(fileURLToPath(import.meta.url)), "..", "..");
const source = join(top, "app", "ui-src");
const page = join(top, "page");
const modules = join(page, "node_modules");
const require = createRequire(join(page, "package.json"));

/** The page's markup: its components run once, here. */
async function markup(scratch) {
  const entry = `import { renderToStaticMarkup } from "react-dom/server";
import { createElement } from "react";
import Page from ${JSON.stringify(join(source, "Page.jsx"))};
export default renderToStaticMarkup(createElement(Page));`;
  const built = join(scratch, "page.cjs");
  await require("esbuild").build({
    stdin: { contents: entry, resolveDir: page },
    bundle: true, platform: "node", format: "cjs", jsx: "automatic", nodePaths: [modules], outfile: built, logLevel: "warning",
    define: { "process.env.NODE_ENV": '"production"' },
  });
  return (await import(pathToFileURL(built))).default.default;
}

function html(body) {
  // a section a line, so that a change shows as one
  const lines = body.replaceAll("<section ", "\n<section ").replaceAll("</section>", "</section>\n").replace(/\n+/g, "\n");
  return `<!doctype html>
<!-- drawn by app/tools/ui.mjs from app/ui-src: change it there -->
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>Spiffa</title>
<script src="theme.js"></script>
<link rel="stylesheet" href="page.css">
<script src="fallback.js" defer></script>
</head>
<body>
${lines}
</body>
</html>
`;
}

function styles(scratch) {
  const out = join(scratch, "page.css");
  const cli = join(dirname(require.resolve("@tailwindcss/cli/package.json")), require("@tailwindcss/cli/package.json").bin.tailwindcss);
  // Tailwind looks for what page.css imports from where that is, and page/node_modules is elsewhere
  execFileSync(process.execPath, [cli, "-i", join(source, "page.css"), "-o", out, "--minify"], { cwd: page, env: { ...process.env, NODE_PATH: modules }, stdio: ["ignore", "ignore", "pipe"] });
  return readFileSync(out);
}

/** Every file that is drawn or copied, by its name in ../ui. */
export async function files() {
  const scratch = mkdtempSync(join(page, "node_modules", ".app-ui-"));
  try {
    const font = (name) => readFileSync(join(modules, "@fontsource-variable", name, "files", `${name}-latin-wght-normal.woff2`));
    return {
      "index.html": Buffer.from(html(await markup(scratch))),
      "page.css": styles(scratch),
      "inter.woff2": font("inter"),
      "geist-mono.woff2": font("geist-mono"),
      "logo-light.svg": readFileSync(join(top, "docs", "img", "logo-light.svg")),
      "logo-dark.svg": readFileSync(join(top, "docs", "img", "logo-dark.svg")),
    };
  } finally {
    rmSync(scratch, { recursive: true, force: true });
  }
}

/** The names of the files in ../ui that are not as drawn. */
export async function stale() {
  const drawn = await files();
  return Object.keys(drawn).filter((name) => {
    try {
      return !readFileSync(join(top, "app", "ui", name)).equals(drawn[name]);
    } catch {
      return true;
    }
  });
}

if (process.argv[1] === fileURLToPath(import.meta.url)) {
  if (process.argv.includes("--check")) {
    const old = await stale();
    if (old.length) {
      console.error(`app/ui is not as app/ui-src draws it: ${old.join(", ")}; run: node app/tools/ui.mjs`);
      process.exit(1);
    }
  } else {
    for (const [name, data] of Object.entries(await files())) writeFileSync(join(top, "app", "ui", name), data);
  }
}
