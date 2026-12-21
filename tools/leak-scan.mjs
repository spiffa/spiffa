#!/usr/bin/env node
// Scans files for what Spiffa's repository must never hold: home folders, private network addresses, tunnel hosts,
// tokens and keys, email addresses, private names, the ids of plans, tasks, rulings and reviews, and the words of one
// kind of project that Spiffa's generic parts (its scenes most of all) must not take up.
//   node tools/leak-scan.mjs [--only RULE[,RULE]] [PATHSPEC...]
//       the checkout's tracked files and the untracked ones git does not ignore, from the repository's root, or only
//       the ones the pathspecs name
//   node tools/leak-scan.mjs [--only RULE[,RULE]] --dir DIR
//       every file under DIR but those in node_modules and .git
// Each finding is a line on stdout, path:line:column: rule: text; a summary and notes go to stderr. Exit 0: no
// findings; 1: findings; 2: bad arguments, no repository to read, a private-names list it cannot use, or a file it
// cannot read.
// Binaries (a NUL byte in the first 8000 bytes) and lockfiles are skipped. Every other file is read, this one and its
// test too: they describe the shapes in words and join their samples at run time.
//
// Before matching, the public spans of tools/about.mjs (the author, the address, the repository) are blanked to
// spaces, and for every rule but token and private-name so are placeholders in angle brackets (a word, digits,
// spaces, _ or -), so columns stay true. A line that holds the marker "leak-scan: allow" followed by rule names,
// comma-separated, is exempt from those rules, never from token or private-name.
// SPIFFA_LEAK_NAMES names a file, kept outside the repository, of names that must never appear: one a line, a line
// starting with # is a comment. A plain entry matches in any case where no letter, digit or _ touches it (at an end
// that is one itself); an entry starting with re: is a JavaScript regex. Unset, the private-name rule is skipped with
// a note; set but unreadable, or inside the repository, the scan exits 2. A token or a name is never printed: a token
// shows its kind and first four characters, a name its line in the list, and a finding of another rule on the same
// spot is left out.
import { execFileSync } from "node:child_process";
import { lstatSync, readdirSync, readFileSync, readlinkSync, realpathSync, statSync } from "node:fs";
import { basename, isAbsolute, join, relative, resolve, sep } from "node:path";
import { pathToFileURL } from "node:url";
import { EMAIL, PUBLIC } from "./about.mjs";

export const RULES = ["home-path", "private-ip", "tunnel-host", "token", "email", "private-name", "plan-ref", "project-word"];

// The values the scan allows
export const ALLOWED = {
  // the home folder names the docs and tests use as examples, then the shared folders beside the homes, no one's own
  homes: new Set([
    ...["u", "x", "r", "my", "100", "alex", "someone", "look-render", "you", "user", "runner"],
    ...["Public", "Shared", "linuxbrew"],
  ]),
  // a quick tunnel whose first label has at most this many hyphens is a test's: real ones join three or more words
  quickTunnelHyphens: 1,
  // the ngrok host the docs use as an example
  ngrokHosts: new Set(["example"]),
  // example and reserved mail domains, and the addresses that may appear
  emailDomains: /^(?:(?:[a-z0-9-]+\.)*example\.(?:com|org|net)|(?:[a-z0-9-]+\.)+(?:example|invalid|test|localhost))$/,
  emails: new Set(["git@github.com", EMAIL]),
  // a last label that is a file extension makes an image's name at a pixel ratio or a systemd unit's, not an email
  // address
  fileExtensions: new Set([
    ...["png", "jpg", "jpeg", "webp", "gif", "svg", "ico", "glb", "json", "js", "mjs", "md"],
    ...["service", "socket", "timer", "target"],
  ]),
};

const LOCKFILES = new Set(["go.sum", "package-lock.json", "Cargo.lock"]);
const PUBLIC_SPANS = [...PUBLIC].sort((a, b) => b.length - a.length);
const PLACEHOLDER = /<[A-Za-z][A-Za-z0-9 _-]*>/g;
const MARKER = /\bleak-scan: allow ([a-z-]+(?:, ?[a-z-]+)*)/g;
// the rules whose findings are redacted, and which no marker exempts
const SECRET = new Set(["token", "private-name"]);

// one regex from the sources of several (regexes or strings), so that a long one reads in pieces
const regex = (flags, ...parts) => new RegExp(parts.map((p) => (typeof p === "string" ? p : p.source)).join(""), flags);

// home-path: a Linux, macOS, Windows or WSL-mounted Windows home folder, and the name after it
const HOME = regex(
  "g",
  /(?:\/home\/|\/Users\/|\/mnt\/[a-z]\/[Uu]sers\/|(?<![A-Za-z0-9])[A-Za-z]:\\{1,2}[Uu]sers\\{1,2})/,
  /([A-Za-z0-9][A-Za-z0-9._-]*)/,
);

// private-ip: four octets with no digit or dotted digit beside them, and IPv6 unique local addresses
const IPV4 = /(?<!\d)(?<!\d\.)(\d{1,3})\.(\d{1,3})\.(\d{1,3})\.(\d{1,3})(?!\d)(?!\.\d)/g;
const IPV6 = /(?<![0-9A-Za-z:])f[cd][0-9a-f]{2}(?::[0-9a-f]{0,4}){2,7}(?![0-9A-Za-z:])/gi;
const privateV4 = (a, b) =>
  a === 10 ||
  (a === 172 && b >= 16 && b <= 31) ||
  (a === 192 && b === 168) ||
  (a === 100 && b >= 64 && b <= 127) ||
  (a === 169 && b === 254);

// tunnel-host: a quick tunnel's words, a named tunnel's id, a tailnet's name, an ngrok host; [regex, keep?]
const TUNNELS = [
  [
    regex(
      "gi",
      /(?<![A-Za-z0-9-])[a-z0-9]+/,
      `(?:-[a-z0-9]+){${ALLOWED.quickTunnelHyphens + 1},}`,
      /\.trycloudflare\.com(?![A-Za-z0-9-])/,
    ),
  ],
  [/(?<![A-Za-z0-9-])[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}\.cfargotunnel\.com(?![A-Za-z0-9-])/gi],
  [/(?<![A-Za-z0-9.-])(?:[A-Za-z0-9-]+\.)*tail[0-9a-f]{4,}\.ts\.net(?![A-Za-z0-9-])/gi],
  [
    /(?<![A-Za-z0-9.-])([A-Za-z0-9-]+(?:\.[A-Za-z0-9-]+)*)\.ngrok(?:-free)?\.(?:app|dev|io)(?![A-Za-z0-9-])/gi,
    (m) => !ALLOWED.ngrokHosts.has(m[1].toLowerCase()),
  ],
];

// token: the providers' published key shapes, by kind; at one spot the first kind listed wins
const TOKENS = [
  ["private-key", /-----BEGIN (?:[A-Z0-9]+ )*PRIVATE KEY-----/g],
  ["github", /(?<![A-Za-z0-9])gh[pousr]_[A-Za-z0-9]{36,}/g],
  ["github", /(?<![A-Za-z0-9])github_pat_[A-Za-z0-9_]{20,}/g],
  ["anthropic", /(?<![A-Za-z0-9])sk-ant-[A-Za-z0-9_-]{20,}/g],
  ["openai", /(?<![A-Za-z0-9])sk-(?:proj-)?[A-Za-z0-9_-]{32,}/g],
  ["aws", /(?<![A-Za-z0-9])(?:AKIA|ASIA)[A-Z0-9]{16}(?![A-Za-z0-9])/g],
  ["slack", /(?<![A-Za-z0-9])xox[abprs]-[A-Za-z0-9-]{10,}/g],
  ["google", /(?<![A-Za-z0-9])AIza[0-9A-Za-z_-]{35}(?![0-9A-Za-z_-])/g],
  ["npm", /(?<![A-Za-z0-9])npm_[A-Za-z0-9]{36,}/g],
  ["tailscale", /(?<![A-Za-z0-9])tskey-(?:auth|api|client)-[A-Za-z0-9-]{10,}/g],
  ["jwt", /(?<![A-Za-z0-9_-])eyJ[A-Za-z0-9_-]+\.eyJ[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+/g],
  // a cloudflared tunnel token: base64 of a JSON object whose first key is a one-letter account field
  ["cloudflared", /(?<![A-Za-z0-9+/])eyJhIjoi[A-Za-z0-9+/=_-]{20,}/g],
  ["bearer", /\bBearer [A-Za-z0-9._~+/=-]{32,}/g],
];

// email: a local part, an at sign and a domain whose last label is two or more letters
const EMAIL_RE = /(?<![A-Za-z0-9._%+-])[A-Za-z0-9._%+-]+@((?:[A-Za-z0-9-]+\.)+([A-Za-z]{2,}))(?![A-Za-z0-9-])/g;

// plan-ref: the ids of plans, tasks, rulings, calls, lanes, phases, reviews and spikes, dated plan file names, and
// sections of a design note or spec the repository does not hold (its own documents' are named "section N").
// They take the shapes those ids have, not ordinary words beside them (a code page, a codec, a review's findings, a
// queue's lane), and each is written so that this file's own text does not match it.
const PLAN_REF = new RegExp(
  [
    /[Oo]wner['’]?s? ruling|[Oo]wner['’]s (?:PC|machine)|\([Oo]wner[ ]decision/,
    /\b[Rr]uling \d+\b|\bTasks? \d+[a-z]?\b|\bH-(?!26\d)\d{3}\b|\bCalls? \d+(?=[)'’;,:]|[-–]\d| to \d)/,
    /\b[Ll]ane (?:L\d+\b|go(?=\)|['’]s))|\b[Pp]hases? \d[a-z]?\b(?!\.\d)/,
    /\b(?:2a-[12]|2a|2b|3b)'s\b|\b2a-[12]\b|\bplan[ ]2a\b|\ba[ ]2a build\b/,
    /\bB\d+ M\d+\b|\bcp\d+-cp\d+\b|\bCP\d{1,2}\b|\b[Ff]inal review [A-Z]\d|\([Ff]inal review\b/,
    /\b[Rr]eview (?:finding \d|focus \d|M\d)/,
    /\bT\d+-C\d+\b|\b\d+\.\d+\.\d+-p\d+[a-z]*\b|\b[Ss]pike S\d\b|\b\d{4}-\d{2}-\d{2}-[a-z0-9-]+\.md\b/,
    /\b[Dd]esign(?: note| doc| spec)?,?[ ]§ ?\d|(?<=\()spec,?[ ]§ ?\d|(?<=[(;,] ?)design \d+\.\d+/,
  ]
    .map((r) => r.source)
    .join("|"),
  "g",
);

// project-word: the words of one kind of project, which Spiffa's generic parts must not take up. A scene is placed props
// with, at most, a generic path; it is never laid out along a carriageway with chainage marks, and no sporting event
// names its parts. Each word is joined from pieces, so that this file's own text does not match it.
const PROJECT_WORDS = [
  ["ro", "ad"],
  ["ro", "ads"],
  ["ro", "adside"],
  ["ro", "adZ"],
  ["sta", "tion"],
  ["sta", "tions"],
  ["ral", "ly"],
  ["ral", "lies"],
  ["hair", "pin"],
  ["hair", "pins"],
  ["motor", "sport"],
  ["driv", "ing direction"],
  ["level laid", " out"],
].map((parts) => parts.join(""));
const PROJECT_WORD = new RegExp(`(?<![A-Za-z0-9_])(?:${PROJECT_WORDS.join("|")})(?![A-Za-z0-9_])`, "gi");

// [{index, length}] of the matches of a global regex that keep accepts, empty ones left out
function matches(re, text, keep = () => true) {
  const out = [];
  for (const m of text.matchAll(re)) if (m[0].length && keep(m)) out.push({ index: m.index, length: m[0].length });
  return out;
}

const WORD = /[\p{L}\p{N}_]/u;
const escapeRegExp = (s) => s.replace(/[\\^$.*+?()[\]{}|/]/g, "\\$&");
const compiled = new WeakMap();

// the list's names as global regexes: a plain entry in any case, with no letter, digit or _ touching its word ends
function nameRegexes(names) {
  let out = compiled.get(names);
  if (!out) {
    out = names.map(({ line, text, re }) => {
      if (re) return { line, re: new RegExp(re.source, re.flags.includes("g") ? re.flags : `${re.flags}g`) };
      const before = WORD.test(text[0]) ? String.raw`(?<![\p{L}\p{N}_])` : "";
      const after = WORD.test(text.at(-1)) ? String.raw`(?![\p{L}\p{N}_])` : "";
      return { line, re: new RegExp(before + escapeRegExp(text) + after, "giu") };
    });
    compiled.set(names, out);
  }
  return out;
}

// The rules: each finds its spans in a file's text (no pattern above crosses a line's end); a span may carry the text
// to print in place of the file's own
const TABLE = {
  "home-path": (text) => {
    const out = [];
    for (const m of text.matchAll(HOME)) {
      const name = m[1].replace(/[._-]+$/, "");
      if (!ALLOWED.homes.has(name)) out.push({ index: m.index, length: m[0].length - (m[1].length - name.length) });
    }
    return out;
  },
  "private-ip": (text) => [
    ...matches(IPV4, text, (m) => m.slice(1).every((o) => Number(o) <= 255) && privateV4(Number(m[1]), Number(m[2]))),
    ...matches(IPV6, text, (m) => m[0].split(":").filter(Boolean).length >= 3),
  ],
  "tunnel-host": (text) => TUNNELS.flatMap(([re, keep]) => matches(re, text, keep)),
  token: (text) =>
    TOKENS.flatMap(([kind, re]) =>
      matches(re, text).map((s) => ({ ...s, text: `token (${kind}) ${text.slice(s.index, s.index + 4)}…` })),
    ),
  email: (text) =>
    matches(
      EMAIL_RE,
      text,
      (m) =>
        !ALLOWED.fileExtensions.has(m[2].toLowerCase()) &&
        !ALLOWED.emails.has(m[0].toLowerCase()) &&
        !ALLOWED.emailDomains.test(m[1].toLowerCase()),
    ),
  "private-name": (text, names) =>
    nameRegexes(names).flatMap(({ line, re }) =>
      matches(re, text).map((s) => ({ ...s, text: `private name (list line ${line})` })),
    ),
  "plan-ref": (text) => matches(PLAN_REF, text),
  "project-word": (text) => matches(PROJECT_WORD, text),
};

const overlaps = (a, b) => a.index < b.index + b.length && b.index < a.index + a.length;
const blank = (s) => " ".repeat(s.length);

// the spans by where they start, each one that overlaps a span kept before it left out (at one spot, the one found
// first is kept)
function separate(spans) {
  const kept = [];
  let end = 0;
  const ordered = spans.map((s, i) => [s, i]).sort(([a, i], [b, k]) => a.index - b.index || i - k);
  for (const [s] of ordered) {
    if (s.index < end) continue;
    kept.push(s);
    end = s.index + s.length;
  }
  return kept;
}

// the index of the line (from 0) that holds the character at index, given where each line starts
function lineAt(starts, index) {
  let lo = 0;
  let hi = starts.length - 1;
  while (lo < hi) {
    const mid = (lo + hi + 1) >> 1;
    if (starts[mid] <= index) lo = mid;
    else hi = mid - 1;
  }
  return lo;
}

// scanText(path, text, {names, only}) → [{path, line, column, rule, text}]: the findings of the rules in only, by line
// and column (both from 1). names are the private names as loadNames reads them.
export function scanText(path, text, { names = [], only = RULES } = {}) {
  const want = new Set(only);
  const starts = [0];
  for (let at = text.indexOf("\n"); at !== -1; at = text.indexOf("\n", at + 1)) starts.push(at + 1);
  // the rules each line's marker exempts
  const exempt = new Map();
  for (const m of text.matchAll(MARKER)) {
    const line = lineAt(starts, m.index);
    const rules = exempt.get(line) ?? new Set();
    for (const rule of m[1].split(/, ?/)) if (!SECRET.has(rule)) rules.add(rule);
    exempt.set(line, rules);
  }
  const open = PUBLIC_SPANS.reduce((t, s) => t.replaceAll(s, blank(s)), text);
  const plain = open.replace(PLACEHOLDER, blank);
  // tokens and names are found whatever only says, so that no finding of another rule prints them
  const secrets = [...SECRET].flatMap((rule) => separate(TABLE[rule](open, names)).map((s) => ({ rule, ...s })));
  const found = secrets.filter((s) => want.has(s.rule));
  for (const rule of RULES) {
    if (SECRET.has(rule) || !want.has(rule)) continue;
    for (const s of separate(TABLE[rule](plain, names))) {
      if (exempt.get(lineAt(starts, s.index))?.has(rule)) continue;
      if (!secrets.some((k) => overlaps(k, s))) found.push({ rule, ...s });
    }
  }
  found.sort((a, b) => a.index - b.index || RULES.indexOf(a.rule) - RULES.indexOf(b.rule));
  return found.map(({ rule, index, length, text: shown }) => {
    const line = lineAt(starts, index);
    const column = index - starts[line] + 1;
    return { path, line: line + 1, column, rule, text: shown ?? text.slice(index, index + length) };
  });
}

// loadNames(env, repoRoot) → {names, note}: the private names from the file SPIFFA_LEAK_NAMES names, each with its
// line in the list, or none and a note when it is not set. It throws, naming SPIFFA_LEAK_NAMES but never the file's
// path or its contents, when the file cannot be read or is inside repoRoot.
export function loadNames(env = process.env, repoRoot) {
  const file = env.SPIFFA_LEAK_NAMES;
  if (!file) {
    return {
      names: [],
      note:
        "private-name skipped: SPIFFA_LEAK_NAMES is not set " +
        "(a file, outside the repository, of names that must never appear)",
    };
  }
  const unreadable = (e) => new Error(`SPIFFA_LEAK_NAMES is set, but its file cannot be read (${e.code ?? "error"})`);
  let real;
  try {
    real = realpathSync(resolve(file));
  } catch (e) {
    throw unreadable(e);
  }
  let top = resolve(repoRoot);
  try {
    top = realpathSync(top);
  } catch {
    // a root that does not exist holds no list
  }
  const rel = relative(top, real);
  if (rel === "" || (rel !== ".." && !rel.startsWith(`..${sep}`) && !isAbsolute(rel))) {
    throw new Error("SPIFFA_LEAK_NAMES names a file inside the repository: keep the private-names list outside it");
  }
  let text;
  try {
    text = readFileSync(real, "utf8");
  } catch (e) {
    throw unreadable(e);
  }
  const names = [];
  text.split("\n").forEach((raw, i) => {
    const entry = raw.trim();
    if (!entry || entry.startsWith("#")) return;
    if (!entry.startsWith("re:")) return names.push({ line: i + 1, text: entry });
    try {
      names.push({ line: i + 1, re: new RegExp(entry.slice(3)) });
    } catch {
      throw new Error(`SPIFFA_LEAK_NAMES: list line ${i + 1} is not a valid JavaScript regex`);
    }
  });
  return { names, note: null };
}

const USAGE = [
  "usage: node tools/leak-scan.mjs [--only RULE[,RULE]] [PATHSPEC...]",
  "       node tools/leak-scan.mjs [--only RULE[,RULE]] --dir DIR",
  `rules: ${RULES.join(", ")}`,
].join("\n");

class UsageError extends Error {}

function parseArgs(argv) {
  const o = { only: RULES, dir: null, pathspecs: [], help: false };
  for (let i = 0; i < argv.length; i++) {
    const a = argv[i];
    const value = () => {
      if (i + 1 >= argv.length) throw new UsageError(`${a} needs a value`);
      return argv[++i];
    };
    if (a === "--only") {
      o.only = value().split(",").filter(Boolean);
      const unknown = o.only.filter((r) => !RULES.includes(r));
      if (!o.only.length || unknown.length) throw new UsageError(`unknown rule "${unknown.join(",")}"`);
    } else if (a === "--dir") o.dir = value();
    else if (a === "--help" || a === "-h") o.help = true;
    else if (a === "--") {
      o.pathspecs.push(...argv.slice(i + 1));
      break;
    } else if (a.startsWith("-")) throw new UsageError(`unknown option ${a}`);
    else o.pathspecs.push(a);
  }
  if (o.dir !== null && o.pathspecs.length) throw new UsageError("--dir takes no pathspecs");
  return o;
}

// git mode's files, named from the repository's root: tracked, and untracked but not ignored
function gitFiles(root, pathspecs) {
  const args = ["ls-files", "-z", "--cached", "--others", "--exclude-standard", "--full-name", "--"];
  const out = execFileSync("git", [...args, ...(pathspecs.length ? pathspecs : [":/"])], {
    encoding: "utf8",
    maxBuffer: 1 << 28,
    stdio: ["ignore", "pipe", "pipe"],
  });
  return [...new Set(out.split("\0").filter(Boolean))].map((name) => ({ show: name, abs: join(root, name) }));
}

// every file under dir, in name order, but node_modules and .git
function dirFiles(dir) {
  const files = [];
  const walk = (at) => {
    const entries = readdirSync(at, { withFileTypes: true });
    entries.sort((a, b) => (a.name < b.name ? -1 : a.name > b.name ? 1 : 0));
    for (const e of entries) {
      if (e.name === "node_modules" || e.name === ".git") continue;
      const path = join(at, e.name);
      if (e.isDirectory()) walk(path);
      else files.push({ show: path, abs: path });
    }
  };
  walk(dir);
  return files;
}

// a file's text to scan; "gone" for an entry that is missing or a folder (a nested repository), "skip" for a binary
// or a lockfile. A symbolic link is its target's path, as git stores it.
function textOf(abs) {
  const st = lstatSync(abs, { throwIfNoEntry: false });
  if (!st || st.isDirectory()) return "gone";
  if (st.isSymbolicLink()) return { text: readlinkSync(abs) };
  if (!st.isFile()) return "gone";
  if (LOCKFILES.has(basename(abs))) return "skip";
  const bytes = readFileSync(abs);
  if (bytes.subarray(0, 8000).includes(0)) return "skip";
  return { text: bytes.toString("utf8") };
}

function main(argv) {
  const fail = (message) => {
    process.stderr.write(`leak scan: ${message}\n`);
    return 2;
  };
  let o;
  try {
    o = parseArgs(argv);
  } catch (e) {
    if (e instanceof UsageError) return fail(`${e.message}\n${USAGE}`);
    throw e;
  }
  if (o.help) {
    process.stdout.write(`${USAGE}\n`);
    return 0;
  }
  let root = null;
  try {
    const git = ["rev-parse", "--show-toplevel"];
    root = execFileSync("git", git, { encoding: "utf8", stdio: ["ignore", "pipe", "ignore"] }).trim();
  } catch {
    // not inside a repository
  }
  if (o.dir !== null) {
    if (!statSync(o.dir, { throwIfNoEntry: false })?.isDirectory()) return fail(`--dir ${o.dir} is not a folder`);
    root ??= resolve(o.dir);
  } else if (!root) return fail("not inside a git repository: give --dir DIR to scan a folder");

  let names;
  try {
    const loaded = loadNames(process.env, root);
    names = loaded.names;
    if (loaded.note && o.only.includes("private-name")) process.stderr.write(`leak scan: ${loaded.note}\n`);
  } catch (e) {
    return fail(e.message);
  }

  let files;
  try {
    files = o.dir !== null ? dirFiles(o.dir) : gitFiles(root, o.pathspecs);
  } catch (e) {
    return fail(`cannot list the files: ${String(e.stderr || e.message).trim()}`);
  }
  let read = 0;
  let skipped = 0;
  let withFindings = 0;
  const unreadable = [];
  const out = [];
  for (const { show, abs } of files) {
    let got;
    try {
      got = textOf(abs);
    } catch (e) {
      unreadable.push(`${show} (${e.code ?? "error"})`);
      continue;
    }
    if (got === "gone") continue;
    if (got === "skip") {
      skipped++;
      continue;
    }
    read++;
    const findings = scanText(show, got.text, { names, only: o.only });
    if (findings.length) withFindings++;
    for (const f of findings) out.push(`${f.path}:${f.line}:${f.column}: ${f.rule}: ${f.text}\n`);
  }
  process.stdout.write(out.join(""));
  const n = out.length;
  const what = n
    ? `${n} finding${n === 1 ? "" : "s"} in ${withFindings} of ${read} files`
    : `no findings in ${read} files`;
  const rules = o.only.length < RULES.length ? `; rules: ${o.only.join(", ")}` : "";
  process.stderr.write(`leak scan: ${what} (${skipped} binaries and lockfiles not read)${rules}\n`);
  if (unreadable.length) return fail(`cannot read ${unreadable.join(", ")}`);
  return n ? 1 : 0;
}

const entry = (() => {
  try {
    return process.argv[1] && pathToFileURL(realpathSync(process.argv[1])).href;
  } catch {
    return null;
  }
})();
if (entry === import.meta.url) {
  try {
    process.exitCode = main(process.argv.slice(2));
  } catch (e) {
    process.stderr.write(`leak scan: ${e?.message ?? e}\n`);
    process.exitCode = 2;
  }
}
