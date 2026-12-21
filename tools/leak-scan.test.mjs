// The leak scan's rules: what each one flags, what it leaves alone, and that its output never repeats a token or a
// private name.
//   node --test tools/leak-scan.test.mjs
// The scan reads this file like any other, so every sample that is a leak is joined from pieces at run time, and the
// private names here are made up.
import assert from "node:assert/strict";
import { execFileSync, spawnSync } from "node:child_process";
import { chmodSync, mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { test } from "node:test";
import { fileURLToPath } from "node:url";
import { AUTHOR, EMAIL, HOMEPAGE, MODULE, REPOSITORY } from "./about.mjs";
import { loadNames, RULES, scanText } from "./leak-scan.mjs";

const SCAN = fileURLToPath(new URL("./leak-scan.mjs", import.meta.url));
const j = (...p) => p.join("");
const rules = (text, o) => scanText("x.md", text, o).map((f) => f.rule);
// each sample gives exactly the rules want
const each = (samples, want, o) => {
  for (const s of samples) assert.deepEqual(rules(s, o), want, s);
};
const IP = j("192.168.", "1.20");

// a scratch folder, removed after the test
function scratch(t) {
  const dir = mkdtempSync(join(tmpdir(), "leak-scan-"));
  t.after(() => rmSync(dir, { recursive: true, force: true }));
  return dir;
}

// the CLI in cwd with only the environment given: no SPIFFA_LEAK_NAMES unless env sets it, and git never looks for a
// repository above the scratch folder
function cli(cwd, args, env = {}) {
  return spawnSync(process.execPath, [SCAN, ...args], {
    cwd,
    encoding: "utf8",
    env: { PATH: process.env.PATH, HOME: process.env.HOME, GIT_CEILING_DIRECTORIES: tmpdir(), ...env },
  });
}

test("the rules", () => {
  assert.deepEqual(RULES, ["home-path", "private-ip", "tunnel-host", "token", "email", "private-name", "plan-ref", "project-word"]);
});

test("one kind of project's words are leaks: Spiffa's scenes are generic", () => {
  each(
    [
      j("a ro", "ad scene"),
      j("Ro", "ads"),
      j("the ro", "adside"),
      j("its ro", "adZ"),
      j("sta", "tion 54.2 m"),
      j("the sta", "tions"),
      j("a ral", "ly stage"),
      j("hair", "pin"),
      j("the driv", "ing direction"),
      j("a level laid", " out along it"),
    ],
    ["project-word"],
  );
  each(["a path, a track, a street", "broad", "broadcast", "workstations", "crossroads0", "a railroad_x", "stage", "the level"], []);
});

test("home paths outside the examples are leaks", () => {
  each(
    [j("/ho", "me/jdoe/x"), j("/Us", "ers/jdoe"), j("C:\\Us", "ers\\jdoe\\AppData"), j("/mnt/c/Us", "ers/jdoe")],
    ["home-path"],
  );
  each(["/home/u/.spiffa", "/home/alex/lantern", "~/.spiffa", "/home/my user/bin", "/home/<you>"], []);
});

test("private addresses are leaks, documentation and loopback ones are not", () => {
  each(
    [
      j("10.1.", "2.3"),
      j("172.16.", "0.5"),
      j("172.31.", "255.1"),
      IP,
      j("100.64.", "0.1"),
      j("169.254.", "1.1"),
      j("fd7a:", "115c:a1e0::1"),
      j("at ", IP, "."),
    ],
    ["private-ip"],
  );
  each(
    ["127.0.0.1", "203.0.113.7", "192.0.2.1", "172.32.0.1", "100.128.0.1", "10.0.26100", "10.0.19045.3803"],
    [],
  );
  assert.deepEqual(rules(j("19", "2.168.1.300")), [], "an octet over 255");
});

test("real tunnel hosts are leaks, the tests' and placeholders are not", () => {
  each(
    [
      j("amber-cobalt-", "harbor-mint.trycloudflare.com"),
      j("1b4e28ba-2fa1-11d2-883f-", "0016d3cca427.cfargotunnel.com"),
      j("box.tail", "1a2b3c.ts.net"),
      j("abc123.", "ngrok-free.app"),
    ],
    ["tunnel-host"],
  );
  each(
    [
      "first.trycloudflare.com",
      "spiffa-test.trycloudflare.com",
      "old-address.trycloudflare.com",
      "https://<random>.trycloudflare.com",
      "machine.tailnet-name.ts.net",
      "example.ngrok.app",
    ],
    [],
  );
});

test("tokens are leaks and never printed", () => {
  const samples = [
    j("gh", "p_", "a".repeat(36)),
    j("github", "_pat_", "f".repeat(40)),
    j("sk-", "ant-", "b".repeat(30)),
    j("sk-", "proj-", "g".repeat(40)),
    j("AK", "IA", "ABCDEFGHIJKLMNOP"),
    j("xo", "xb-", "1234567890ab"),
    j("AI", "za", "c".repeat(35)),
    j("np", "m_", "h".repeat(36)),
    j("tskey-", "auth-", "k".repeat(20)),
    j("eyJh", "Ijoi", "m".repeat(40)),
    j("-----BEGIN ", "OPENSSH PRIVATE KEY-----"),
    j("Bearer ", "d".repeat(43)),
    j("ey", "JhbGciOiJIUzI1NiJ9.", "ey", "JzdWIiOiIxMjM0NTY3ODkwIn0.", "e".repeat(20)),
  ];
  for (const s of samples) {
    const found = scanText("x", s);
    assert.equal(found.length, 1, s);
    const [f] = found;
    assert.equal(f.rule, "token", s);
    assert.match(f.text, /^token \([a-z-]+\) .{4}…$/, s);
    assert.ok(!f.text.includes(s.slice(6)), "redacted");
  }
});

test("foreign emails are leaks, examples and the author's are not", () => {
  // a foreign address, the author's at another top-level domain, and another mailbox at the author's domain
  const nearMisses = [EMAIL.replace(/\.net$/, ".org"), EMAIL.replace(/^[^@]+/, "jdoe")];
  each([j("jane", "@company.io"), ...nearMisses], ["email"]);
  each(
    [
      `${AUTHOR} <${EMAIL}>`,
      "alex@example.com",
      "smoke@example.invalid",
      "git@github.com:x/y.git",
      "128x128@2x.png",
      "three@0.187.0",
    ],
    [],
  );
});

test("private names match whole words, case-insensitively, and are never printed", () => {
  const names = [{ line: 1, text: "larkspur" }, { line: 2, re: /\bDESKTOP-[A-Z0-9]{5,}\b/ }];
  const [f] = scanText("x", "LARKSPUR cars", { names });
  assert.deepEqual([f.rule, f.text, f.column], ["private-name", "private name (list line 1)", 1]);
  assert.deepEqual(rules(j("DESKTOP-", "AB12CD3"), { names }), ["private-name"]);
  // the author's handle as a private name: the public spans that hold it are never flagged
  const withAuthor = [...names, { line: 3, text: MODULE.split("/")[1] }];
  each(["larkspurs", "#desktop-app", MODULE, HOMEPAGE, REPOSITORY], [], { names: withAuthor });
});

test("a spot that holds a private name prints only the name's list line", () => {
  const names = [{ line: 4, text: j("/home/", "kestrel") }, { line: 5, text: "kestrel.lan" }];
  for (const s of [j("/home/", "kestrel/spiffa"), j("ops", "@kestrel.lan")]) {
    const found = scanText("x", s, { names });
    assert.deepEqual(found.map((f) => f.rule), ["private-name"], s);
    assert.ok(found.every((f) => !f.text.includes("kestrel")), "redacted");
  }
});

test("plan references are leaks; the role and in-repo references are not", () => {
  each(
    [
      j("(H-", "024)"),
      j("Task", " 13"),
      j("Rul", "ing 4"),
      j("lane ", "L6"),
      j("phase", " 1's"),
      j("2a", "-1's"),
      j("final ", "review S3"),
      j("(Ca", "ll 7)"),
      j("Ca", "lls 9 to 11"),
      j("(lane", " go's part)"),
      j("Review", " focus 5"),
      j("0.8.0", "-p3"),
      j("2026-12-13-spiffa-", "x-design.md"),
      j("(owner ", "ruling)"),
      j("(design", " §3, Panels)"),
      j("design note", " §4.3"),
      j("(spec", " §6.6)"),
      j("(design", " 6.4)"),
      j("section 18; design", " 7.5: a rule"),
    ],
    ["plan-ref"],
  );
  each(
    [
      "the Windows task",
      "the owner's verdict",
      "the owner's decision on a request",
      "ui-spec.md section 34",
      "a phase",
      'plan.md lines 120–122, §6.4 "the hat is red"',
      "docs/x.md lines 12–13 (new) at 3f2a9c1, §2",
      "a design 1.5 m wide; the design system, version 3.2; the glTF spec, §3.9",
      "code pages CP437 and CP1252; H-264 video; cells A1-C3; phase 1.5 of the wave",
      "the final review of a version, each review finding a thread; review focus and zoom",
      "Calls 2 hooks, then lets the lane go on; an owner decision in assets.json",
    ],
    [],
  );
});

test("an allow marker exempts its rules on its line, never tokens or names", () => {
  assert.deepEqual(rules(j(IP, " // leak-scan: allow private-ip")), []);
  assert.deepEqual(rules(j(IP, " /home/", "jdoe // leak-scan: allow home-path,private-ip")), []);
  assert.deepEqual(rules(j(IP, " // leak-scan: allow home-path")), ["private-ip"]);
  const next = scanText("x", j(IP, " // leak-scan: allow private-ip\n", IP));
  assert.deepEqual(next.map((f) => [f.rule, f.line]), [["private-ip", 2]], "only its own line");
  assert.deepEqual(rules(j("gh", "p_", "a".repeat(36), " // leak-scan: allow token")), ["token"]);
  const names = [{ line: 1, text: "larkspur" }];
  assert.deepEqual(rules("larkspur # leak-scan: allow private-name", { names }), ["private-name"]);
});

test("look-alikes are not leaks", () => {
  each(
    [
      "128x128@2x.png",
      "icons/128x128@2x.png",
      "10.0.26100",
      "Windows 10.0.19045.3803",
      "first.trycloudflare.com",
      "spiffa-test.trycloudflare.com",
      "/home/u",
      "/home/alex",
      "/home/linuxbrew/.linuxbrew/bin",
      "/Users/Shared/spiffa",
      "C:\\Users\\Public\\Desktop",
      "user@1000.service",
      "<random>",
      "https://<random>.trycloudflare.com",
    ],
    [],
  );
  const env = readFileSync(new URL("../page/src/render/neutral-env.js", import.meta.url), "utf8");
  assert.deepEqual(scanText("page/src/render/neutral-env.js", env), [], "the base64 of the neutral light");
});

test("the scanner, its test and about.mjs hold no leak of their own", () => {
  for (const name of ["leak-scan.mjs", "leak-scan.test.mjs", "about.mjs"]) {
    assert.deepEqual(scanText(name, readFileSync(new URL(`./${name}`, import.meta.url), "utf8")), [], name);
  }
});

test("findings carry the path, the line and a column true to the line as written", () => {
  const text = j("ok\n", `${AUTHOR} <${EMAIL}> at `, IP, "\r\n");
  const column = `${AUTHOR} <${EMAIL}> at `.length + 1;
  assert.deepEqual(scanText("docs/a.md", text), [{ path: "docs/a.md", line: 2, column, rule: "private-ip", text: IP }]);
  assert.deepEqual(rules(j(IP, " /home/", "jdoe"), { only: ["home-path"] }), ["home-path"]);
});

test("loadNames: unset skips with a note; missing or in-repo throws; comments ignored", (t) => {
  const dir = scratch(t);
  const repo = join(dir, "repo");
  mkdirSync(repo);
  for (const env of [{}, { SPIFFA_LEAK_NAMES: "" }]) {
    const { names, note } = loadNames(env, repo);
    assert.deepEqual(names, []);
    assert.match(note, /skipped/);
    assert.match(note, /SPIFFA_LEAK_NAMES/);
  }

  const list = join(dir, "names.txt");
  writeFileSync(list, "# names\n\nlarkspur\n  re:\\bBOX-\\d+\\b  \n\t# indented comment\n");
  const { names, note } = loadNames({ SPIFFA_LEAK_NAMES: list }, repo);
  assert.equal(note, null);
  assert.deepEqual(names.map((n) => n.line), [3, 4]);
  assert.equal(names[0].text, "larkspur");
  assert.ok(names[1].re instanceof RegExp && names[1].re.test(j("BOX-", "12")));

  // the error names the variable, never the file's path
  const named = (e) => /SPIFFA_LEAK_NAMES/.test(e.message) && !e.message.includes(dir);
  const fails = (env, what) => assert.throws(() => loadNames(env, repo), named, what);
  fails({ SPIFFA_LEAK_NAMES: join(dir, "missing.txt") }, "a missing list");
  fails({ SPIFFA_LEAK_NAMES: dir }, "a folder");
  writeFileSync(join(repo, "names.txt"), "larkspur\n");
  fails({ SPIFFA_LEAK_NAMES: join(repo, "names.txt") }, "a list inside the repository");
  writeFileSync(list, "larkspur\nre:(\n");
  assert.throws(() => loadNames({ SPIFFA_LEAK_NAMES: list }, repo), /SPIFFA_LEAK_NAMES.*line 2/);
});

test("the CLI: exit 0 clean, 1 on findings, 2 on a bad list; binaries and lockfiles skipped", (t) => {
  const dir = scratch(t);
  const site = join(dir, "site");
  mkdirSync(join(site, "node_modules", "dep"), { recursive: true });
  mkdirSync(join(site, "img"));
  writeFileSync(join(site, "index.html"), "<p>clean</p>\n");
  writeFileSync(join(site, "go.sum"), `x ${IP}\n`);
  writeFileSync(join(site, "package-lock.json"), `"${IP}"\n`);
  writeFileSync(join(site, "img", "pixel.bin"), Buffer.concat([Buffer.from([0x89, 0]), Buffer.from(IP)]));
  writeFileSync(join(site, "node_modules", "dep", "index.js"), IP);

  let r = cli(dir, ["--dir", "site"]);
  assert.equal(r.status, 0, r.stderr);
  assert.equal(r.stdout, "");
  assert.match(r.stderr, /skipped: SPIFFA_LEAK_NAMES is not set/);

  writeFileSync(join(site, "img", "notes.md"), `ok\nx ${IP}\n`);
  r = cli(dir, ["--dir", "site"]);
  assert.equal(r.status, 1, r.stderr);
  assert.equal(r.stdout, `site/img/notes.md:2:3: private-ip: ${IP}\n`);
  assert.equal(cli(dir, ["--only", "email,token", "--dir", "site"]).status, 0);

  const bad = [
    ["--only", "nope", "--dir", "site"],
    ["--dir"],
    ["--dir", "site", "docs"],
    ["--dir", "absent"],
    ["--bogus"],
  ];
  for (const args of bad) assert.equal(cli(dir, args).status, 2, args.join(" "));
  r = cli(dir, ["--dir", "site"], { SPIFFA_LEAK_NAMES: join(dir, "missing.txt") });
  assert.equal(r.status, 2);
  assert.match(r.stderr, /SPIFFA_LEAK_NAMES/);
  assert.equal(r.stdout, "");

  writeFileSync(join(dir, "names.txt"), "# made up\nkestrel\n");
  writeFileSync(join(site, "about.md"), "the Kestrel crew\n");
  r = cli(dir, ["--dir", "site", "--only", "private-name"], { SPIFFA_LEAK_NAMES: join(dir, "names.txt") });
  assert.equal(r.status, 1);
  assert.equal(r.stdout, "site/about.md:1:5: private-name: private name (list line 2)\n");
  assert.ok(!/kestrel/i.test(r.stdout + r.stderr), "the name is never printed");
  assert.doesNotMatch(r.stderr, /skipped/);
  r = cli(dir, ["--dir", "site"], { SPIFFA_LEAK_NAMES: join(site, "about.md") });
  assert.equal(r.status, 2, "outside a repository, a list inside the scanned folder is inside the repository");

  if (process.getuid?.() !== 0) {
    rmSync(join(site, "about.md"));
    rmSync(join(site, "img", "notes.md"));
    writeFileSync(join(site, "locked.md"), "fine\n");
    chmodSync(join(site, "locked.md"), 0);
    r = cli(dir, ["--dir", "site"]);
    assert.equal(r.status, 2, "a file it cannot read is an error, not a finding");
    assert.match(r.stderr, /cannot read site\/locked\.md/);
  }
});

test("git mode reads tracked and unignored untracked files from the root, and skips nested repositories", (t) => {
  const dir = scratch(t);
  const repo = join(dir, "repo");
  mkdirSync(join(repo, "sub", "inner"), { recursive: true });
  const git = (cwd, ...args) => execFileSync("git", args, { cwd, stdio: "ignore" });
  git(repo, "init", "-q");
  git(join(repo, "sub", "inner"), "init", "-q");
  writeFileSync(join(repo, ".gitignore"), "ignored.md\n");
  writeFileSync(join(repo, "ignored.md"), `x ${IP}\n`);
  writeFileSync(join(repo, "sub", "inner", "x.md"), `x ${IP}\n`);
  writeFileSync(join(repo, "tracked.md"), "fine\n");
  writeFileSync(join(repo, "gone.md"), "deleted after it was added\n");
  git(repo, "add", ".gitignore", "tracked.md", "gone.md");
  rmSync(join(repo, "gone.md"));

  let r = cli(join(repo, "sub"), []);
  assert.equal(r.status, 0, r.stderr);
  writeFileSync(join(repo, "sub", "new.md"), `x ${IP}\n`);
  r = cli(join(repo, "sub"), []);
  assert.equal(r.status, 1, r.stderr);
  assert.equal(r.stdout, `sub/new.md:1:3: private-ip: ${IP}\n`);
  assert.equal(cli(repo, ["tracked.md"]).status, 0, "a pathspec limits the scan");
  assert.equal(cli(dir, []).status, 2, "outside a repository, git mode has nothing to read");
  writeFileSync(join(repo, "names.txt"), "kestrel\n");
  assert.equal(cli(repo, [], { SPIFFA_LEAK_NAMES: join(repo, "names.txt") }).status, 2, "a list inside the repository");
});
