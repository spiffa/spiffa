#!/usr/bin/env node
// Writes THIRD_PARTY.md: every third-party dependency of Spiffa with its licence, and the ones whose licence is not
// plainly fine to distribute with Apache-2.0 software.
//   node tools/third-party.mjs            (in the checkout; writes THIRD_PARTY.md)
//   node tools/third-party.mjs --check    (exits 1 when THIRD_PARTY.md is not what it would write)
// It reads:
// - Go: the modules `go list -deps` compiles into the binary (.) and into its tests (-test ./...) on any of the systems
//   it is built for (GOOS linux, darwin, windows), each module's licence file classified by its text (go mod download
//   first, as `make check` does);
// - npm: page/, derive/ and app/ package-lock.json, every package with its `license` (production and dev), else the
//   package's own package.json or licence file in node_modules when installed;
// - Rust: `cargo metadata` of app/ (the desktop app's workspace, every platform its Cargo.lock names), each crate's
//   `license` field. CARGO names cargo (default `cargo`, then ~/.cargo/bin/cargo).
// A licence expression is fine when one of its alternatives is (OR) and all of its parts are (AND).
import { execFileSync } from "node:child_process";
import { existsSync, readdirSync, readFileSync, writeFileSync } from "node:fs";
import { homedir } from "node:os";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";

const SPIFFA = join(dirname(fileURLToPath(import.meta.url)), "..");
const OUT = join(SPIFFA, "THIRD_PARTY.md");

// The licences that are fine to distribute with Apache-2.0 software, and the ones to note: fine as Spiffa uses them,
// with a condition
const FINE = new Set([
  "MIT", "MIT-0", "Apache-2.0", "BSD-2-Clause", "BSD-3-Clause", "ISC", "0BSD", "Zlib", "Unlicense", "CC0-1.0",
  "BlueOak-1.0.0", "Unicode-3.0", "Unicode-DFS-2016", "BSL-1.0", "Python-2.0", "CC-BY-3.0", "CC-BY-4.0", "OFL-1.1",
]);
const NOTES = {
  "MPL-2.0": "weak copyleft per file: used unmodified, its files stay under MPL-2.0 and their source is public",
  "LGPL-3.0-or-later": "a shared library loaded at run time (dynamic linking), never linked statically into Spiffa",
  "LGPL-2.1-or-later": "a shared library loaded at run time (dynamic linking), never linked statically into Spiffa",
};
const LEVELS = ["fine", "note", "flag"];

// SPDX spellings seen in the wild, as SPDX ids
const ALIASES = { "Apache 2.0": "Apache-2.0", "Apache-2": "Apache-2.0", BSD: "BSD-3-Clause", "MIT/X11": "MIT", "LGPL-3.0": "LGPL-3.0-or-later" };

// verdict(expression) → "fine" | "note" | "flag": an SPDX expression (also with "/" for OR) judged
function verdict(expression) {
  if (!expression) return "flag";
  const tokens = expression
    .replace(/\s*\/\s*/g, " OR ")
    .replace(/[()]/g, (p) => ` ${p} `)
    .split(/\s+/)
    .filter(Boolean);
  let at = 0;
  const one = () => {
    const token = tokens[at++];
    if (token === "(") {
      const v = any();
      at++;
      return v;
    }
    if (tokens[at] === "WITH") at += 2;
    const id = ALIASES[token] ?? token.replace(/\+$/, "-or-later");
    return FINE.has(id) ? "fine" : NOTES[id] ? "note" : "flag";
  };
  const all = () => {
    let v = one();
    while (tokens[at] === "AND") {
      at++;
      const w = one();
      v = LEVELS[Math.max(LEVELS.indexOf(v), LEVELS.indexOf(w))];
    }
    return v;
  };
  const any = () => {
    let v = all();
    while (tokens[at] === "OR") {
      at++;
      const w = all();
      v = LEVELS[Math.min(LEVELS.indexOf(v), LEVELS.indexOf(w))];
    }
    return v;
  };
  return any();
}

// a licence file's text as an SPDX id, or null for one it does not know
function classify(text) {
  const t = text.replace(/\s+/g, " ");
  // MPL-2.0 names the GNU licences as its secondary licences, so it is read first
  if (/Mozilla Public License,? (Version|v\.?) ?2\.0/i.test(t)) return "MPL-2.0";
  if (/GNU AFFERO GENERAL PUBLIC LICENSE/i.test(t)) return "AGPL-3.0";
  if (/GNU LESSER GENERAL PUBLIC LICENSE/i.test(t)) return /Version 2\.1/i.test(t) ? "LGPL-2.1" : "LGPL-3.0";
  if (/GNU GENERAL PUBLIC LICENSE/i.test(t)) return /Version 3/i.test(t) ? "GPL-3.0" : "GPL-2.0";
  if (/Server Side Public License/i.test(t)) return "SSPL-1.0";
  if (/Apache License,? Version 2\.0/i.test(t)) return "Apache-2.0";
  if (/Permission is hereby granted, free of charge/i.test(t)) return "MIT";
  if (/Redistribution and use in source and binary forms/i.test(t)) {
    return /Neither the name|names of (its|the) contributors|name of the copyright holder/i.test(t) ? "BSD-3-Clause" : "BSD-2-Clause";
  }
  if (/Permission to use, copy, modify, and(\/or)? distribute this software for any purpose/i.test(t)) {
    return /provided that the above copyright notice/i.test(t) ? "ISC" : "0BSD";
  }
  if (/This is free and unencumbered software released into the public domain/i.test(t)) return "Unlicense";
  if (/This software is provided ['‘]as-is['’], without any express or implied warranty/i.test(t)) return "Zlib";
  return null;
}

// the licence of the files in `dir` named LICENSE, LICENCE, COPYING (or with an extension): the first one's, read
const LICENCE_FILE = /^(licen[cs]e|copying)(\.(md|txt|markdown))?$/i;
function licenceOfDir(dir) {
  if (!dir || !existsSync(dir)) return null;
  const file = readdirSync(dir).find((name) => LICENCE_FILE.test(name));
  return file ? classify(readFileSync(join(dir, file), "utf8")) : null;
}

const run = (cmd, args, cwd, env = {}) =>
  execFileSync(cmd, args, { cwd, env: { ...process.env, ...env }, encoding: "utf8", maxBuffer: 1 << 28, stdio: ["ignore", "pipe", "pipe"] });

// The systems the Go code is built for: a module only one of them compiles in, such as go-winio on Windows, is listed
const GO_SYSTEMS = ["linux", "darwin", "windows"];

// Go: the modules compiled into the binary and into its tests, on any of GO_SYSTEMS
function goModules() {
  const format = "{{with .Module}}{{if not .Main}}{{.Path}}\t{{if .Replace}}{{.Replace.Version}}\t{{.Replace.Dir}}{{else}}{{.Version}}\t{{.Dir}}{{end}}{{end}}{{end}}";
  const list = (...args) =>
    new Map(
      GO_SYSTEMS.flatMap((goos) =>
        run("go", ["list", "-deps", "-f", format, ...args], SPIFFA, { GOOS: goos })
          .split("\n")
          .filter(Boolean)
          .map((line) => line.split("\t"))
          .map(([path, version, dir]) => [path, { name: path, version, dir }]),
      ),
    );
  const binary = list(".");
  const tests = list("-test", "./...");
  return [...tests.values()]
    .map((m) => ({ ...m, scope: binary.has(m.name) ? "binary" : "tests", licence: licenceOfDir(m.dir) }))
    .sort((a, b) => a.name.localeCompare(b.name));
}

// npm: every package of a project's lockfile
function npmPackages(project) {
  const lock = JSON.parse(readFileSync(join(SPIFFA, project, "package-lock.json"), "utf8"));
  const seen = new Map();
  for (const [key, p] of Object.entries(lock.packages ?? {})) {
    if (!key || p.link) continue;
    const name = p.name ?? key.slice(key.lastIndexOf("node_modules/") + "node_modules/".length);
    const id = `${name}@${p.version}`;
    if (seen.has(id)) continue;
    let licence = typeof p.license === "string" ? p.license : (p.license?.type ?? null);
    const dir = join(SPIFFA, project, key);
    if (!licence && existsSync(join(dir, "package.json"))) {
      const own = JSON.parse(readFileSync(join(dir, "package.json"), "utf8"));
      licence = typeof own.license === "string" ? own.license : (own.license?.type ?? own.licenses?.map((l) => l.type ?? l).join(" OR ") ?? null);
    }
    licence ??= licenceOfDir(dir);
    seen.set(id, { name, version: p.version, scope: p.dev ? "dev" : p.devOptional ? "dev (optional)" : p.optional ? "production (optional)" : "production", licence });
  }
  return [...seen.values()].sort((a, b) => a.name.localeCompare(b.name) || a.version.localeCompare(b.version));
}

// Rust: every crate of app/'s workspace but its own, with its kind: normal (built into the app), build (run while it
// builds) or dev (its tests'), by the edges from the workspace's members
function rustCrates() {
  const cargo = process.env.CARGO ?? (existsSync(join(homedir(), ".cargo/bin/cargo")) ? join(homedir(), ".cargo/bin/cargo") : "cargo");
  const meta = JSON.parse(run(cargo, ["metadata", "--format-version", "1", "--locked"], join(SPIFFA, "app")));
  const members = new Set(meta.workspace_members);
  const nodes = new Map(meta.resolve.nodes.map((n) => [n.id, n]));
  const kinds = new Map();
  const walk = (id, kind) => {
    const have = kinds.get(id) ?? new Set();
    if (have.has(kind)) return;
    have.add(kind);
    kinds.set(id, have);
    for (const dep of nodes.get(id)?.deps ?? []) {
      for (const k of dep.dep_kinds) {
        // a crate a build script or a test of a crate needs is that kind's, and so is all it needs
        const next = kind !== "normal" ? kind : k.kind === "build" ? "build" : k.kind === "dev" ? "dev" : "normal";
        if (k.kind === "dev" && !members.has(id)) continue;
        walk(dep.pkg, next);
      }
    }
  };
  for (const id of members) walk(id, "normal");
  return meta.packages
    .filter((p) => !members.has(p.id))
    .map((p) => {
      const k = kinds.get(p.id) ?? new Set(["unused"]);
      const scope = k.has("normal") ? "app" : k.has("build") ? "build" : k.has("dev") ? "tests" : "not built";
      return { name: p.name, version: p.version, scope, licence: p.license ?? (p.license_file ? "see its licence file" : null) };
    })
    .sort((a, b) => a.name.localeCompare(b.name) || a.version.localeCompare(b.version));
}

const esc = (s) => String(s ?? "none").replace(/\|/g, "\\|");
function table(rows) {
  return ["| Package | Version | Used in | Licence |", "|---|---|---|---|", ...rows.map((r) => `| ${esc(r.name)} | ${esc(r.version)} | ${r.scope} | ${esc(r.licence)} |`)].join("\n");
}

const sections = [
  ["Go modules", "The modules compiled into the `spiffa` binary and into its tests on Linux, macOS or Windows (`go list -deps`), each licence read from the module's licence file.", goModules()],
  ["npm: page/", "The review page (`page/package-lock.json`). Its production packages are bundled into the page build, which the binary embeds.", npmPackages("page")],
  ["npm: derive/", "The thumbnail tools (`derive/package-lock.json`), installed beside the binary with `make derive`.", npmPackages("derive")],
  ["npm: app/", "The desktop app's icon tool (`app/package-lock.json`), used only to draw the tray icons.", npmPackages("app")],
  ["Rust crates: app/", "The desktop app's crates (`app/Cargo.lock`, every platform it names): `app` is built into it, `build` runs while it builds, `tests` its tests'.", rustCrates()],
];
const all = sections.flatMap(([title, , rows]) => rows.map((r) => ({ ...r, section: title, verdict: verdict(r.licence) })));
const listed = (level) =>
  all
    .filter((r) => r.verdict === level)
    .map((r) => {
      const ids = (r.licence ?? "").match(/[A-Za-z0-9.+-]+/g) ?? [];
      const why = ids.map((id) => NOTES[ALIASES[id] ?? id.replace(/\+$/, "-or-later")]).find(Boolean);
      return `- ${r.section}: ${r.name} ${r.version} (${r.scope}): ${r.licence ?? "no licence found"}${level === "note" && why ? `: ${why}` : ""}`;
    });

const flags = listed("flag");
const notes = listed("note");
const text = `# Third-party software

Generated by \`node tools/third-party.mjs\` from the lockfiles and modules; do not edit by hand. Spiffa itself is
under the Apache License 2.0 (\`LICENSE\`, \`NOTICE\`).

Spiffa's source holds one piece of third-party code: \`internal/textmatch/search.go\` is a port of approx-string-match
2.0.3 (Robert Knight, MIT License; its licence is in the file). The wordmark in \`docs/img/logo-*.svg\` is set in
Fredoka (The Fredoka Project Authors, SIL Open Font License 1.1), its letters drawn as outlines. Everything else below is a dependency, fetched by
\`go\`, \`npm ci\` or \`cargo\`, not kept in this repository. The \`spiffa\` binary carries the Go modules marked
\`binary\` and, in its embedded page build, page/'s \`production\` packages: a copy of the binary passes their notices on.

A licence is fine when it may be distributed with Apache-2.0 software (${[...FINE].join(", ")}); an expression is
fine when one of its alternatives is (OR) and all of its parts are (AND). Notes are licences that are fine as Spiffa uses
them, with a condition; flags are any other licence, an unknown one or none.

${all.length} packages: ${all.filter((r) => r.verdict === "fine").length} fine, ${notes.length} notes, ${flags.length} flags.

## Flags

${flags.length ? flags.join("\n") : "None."}

## Notes

${notes.length ? notes.join("\n") : "None."}

${sections.map(([title, about, rows]) => `## ${title}\n\n${about} ${rows.length} packages.\n\n${table(rows)}`).join("\n\n")}
`;

if (process.argv.includes("--check")) {
  const now = existsSync(OUT) ? readFileSync(OUT, "utf8") : "";
  if (now !== text) {
    console.error("THIRD_PARTY.md is out of date: run node tools/third-party.mjs");
    process.exit(1);
  }
  console.log(`THIRD_PARTY.md is up to date: ${all.length} packages, ${notes.length} notes, ${flags.length} flags`);
} else {
  writeFileSync(OUT, text);
  console.log(`wrote THIRD_PARTY.md: ${all.length} packages, ${notes.length} notes, ${flags.length} flags`);
  for (const line of [...flags, ...notes]) console.log(line);
}
