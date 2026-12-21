import { otherProject } from "./links.js";
import { draftKeyAt, movedDraftKey, nameIn, noteDraftOf, storedDraftKey } from "./notes/keys.js";
import { addressHandle, NO_PROJECT, projectUrl } from "./project.js";
import { newId } from "./ids.js";

export const NAME = "Spiffa";

const HEADERS = { "Content-Type": "application/json", "X-Spiffa": "1" };

// a message as the end of a sentence: with its full stop
export const sentence = (message) => (/[.!?]$/.test(message) ? message : `${message}.`);

// A failed request as the page shows it: the server's message as a sentence, and the HTTP status (0: no answer).
function failure(message, status) {
  const text = message.trim();
  const error = new Error(sentence(`${text[0].toUpperCase()}${text.slice(1)}`));
  error.status = status;
  return error;
}

// The message of an error answer: the server's JSON `error`; else, from a proxy on the way, its text when
// that is one short plain line, or its status, so no HTML page lands in a toast or a card (ui-spec.md section 8).
function messageOf(res, text) {
  try {
    const { error } = JSON.parse(text);
    if (typeof error === "string" && error.trim()) return error;
  } catch {
    // not JSON
  }
  const plain = res.headers.get("content-type")?.startsWith("text/plain") && text.trim();
  return plain && plain.length <= 200 && !plain.includes("\n") ? plain : `HTTP ${res.status}`;
}

// What an answer `res` ({ok, status, headers}) with the body `text` holds: its JSON, else its text. An error answer
// throws the failure the page shows; a 401 or 403 means this device was revoked or is unknown, so the page goes to
// the pairing screen, as the socket's close 1008 does; the pairing screen's own requests show their refusal there
// (ui-spec.md section 8).
function answerOf(res, text) {
  if (!res.ok) {
    if ((res.status === 401 || res.status === 403) && location.pathname !== "/pair") location.assign("/pair");
    throw failure(messageOf(res, text), res.status);
  }
  return res.headers.get("content-type")?.startsWith("application/json") ? JSON.parse(text) : text;
}

const unreachable = () => failure(`The ${NAME} server isn't reachable`, 0);

// An API address in the current project (ui-spec.md section 39): one that names no project gets project=<handle>, the
// address's handle, so at /p/-/… project=- (no project alone); one of another asset than the one on screen gets that
// asset's own project (otherProject). Blobs are the same whatever the project, and events are followed on every project
// (live.js keeps the current one's).
export function inProject(url) {
  const other = url.match(/^\/api\/assets\/(.+?)(?:\/-\/.*)?(?:\?.*)?$/);
  const of = other && !/[?&]project=/.test(url) ? otherProject(other[1]) : null;
  // the /assets list is of the assets in no project: each of them is asked in none
  const h = of ?? addressHandle() ?? (other && globalThis.location?.pathname === "/assets" ? NO_PROJECT : null);
  if (!h || !url.startsWith("/api/") || /^\/api\/(blobs|events)\b/.test(url) || /[?&]project=/.test(url)) return url;
  return `${url}${url.includes("?") ? "&" : "?"}project=${h}`;
}

// `init` adds to the fetch's options, such as `keepalive`. An address with no project is in the current one (inProject).
export async function api(method, url, body, init = {}) {
  let res;
  try {
    res = await fetch(inProject(url), { method, headers: HEADERS, body: body ? JSON.stringify(body) : undefined, ...init });
  } catch {
    throw unreachable();
  }
  return answerOf(res, await res.text());
}

// Stores `file`, a picture the page made, on the server as the owner (POST /api/blobs, at most the server's
// service.MaxUpload; named by the file's name, which gives its type) and answers its blob, {hash, size, mime}; it fails
// as api() does. `onProgress(fraction)` hears how much has gone, which fetch cannot tell; aborting `signal` stops it
// with an AbortError. Both are optional. The owner's own files go through uploads.js instead.
export function upload(file, { onProgress, signal } = {}) {
  return new Promise((resolve, reject) => {
    const xhr = new XMLHttpRequest();
    xhr.open("POST", `/api/blobs?name=${encodeURIComponent(file.name)}`);
    xhr.setRequestHeader("X-Spiffa", "1");
    xhr.upload.onprogress = (e) => e.lengthComputable && onProgress?.(e.loaded / e.total);
    xhr.onload = () => {
      const res = { ok: xhr.status >= 200 && xhr.status < 300, status: xhr.status, headers: { get: (name) => xhr.getResponseHeader(name) } };
      try {
        resolve(answerOf(res, xhr.responseText));
      } catch (e) {
        reject(e);
      }
    };
    xhr.onerror = () => reject(unreachable());
    xhr.onabort = () => reject(new DOMException("The upload was stopped.", "AbortError"));
    signal?.addEventListener("abort", () => xhr.abort());
    xhr.send(file);
  });
}

// A comment's or a draft's files as the server takes them: each by its hash, with its role and meta (a list memory
// holds also has each file's address, type and size); undefined stays undefined.
export const attachmentInputs = (files) => files?.map(({ hash, role, meta }) => ({ hash, role, meta }));

// Each verdict's or pick's last send that got no answer, by its address: the clientId and what it carried.
const unanswered = new Map();

// POSTs a verdict or a pick with a clientId, as a comment goes: a send whose answer never came may have landed, so the
// same body to the same address goes again with its clientId and the server answers with the one it recorded, not a
// second. A changed body, or one sent after an answer, is a verdict or a pick of its own, with a new clientId.
export async function postOnce(url, body) {
  const what = JSON.stringify(body);
  let send = unanswered.get(url);
  if (send?.what !== what) {
    send = { clientId: newId(), what };
    unanswered.set(url, send);
  }
  const answer = await api("POST", url, { ...body, clientId: send.clientId });
  if (unanswered.get(url) === send) unanswered.delete(url);
  return answer;
}

// The page's address of an asset, or of version n of it, in the address's project, as the server's api.AssetURL:
// outside a project, and at the addresses of no project, /p/-/a/<slug> (NO_PROJECT), the one address of an asset in
// none. A slug's letters, digits and `._-/` need no escaping.
export function assetUrl(slug, n) {
  return projectUrl(addressHandle() ?? NO_PROJECT, n ? `a/${slug}/v/${n}` : `a/${slug}`);
}

// Goes to another address of the page without a reload, as a link would, so open composers and drafts stay:
// App and the screen hear it as Back and Forward.
export function navigate(url) {
  history.pushState(null, "", url);
  dispatchEvent(new PopStateEvent("popstate"));
}

const relative = new Intl.RelativeTimeFormat("en", { numeric: "auto" });
const STEPS = [
  [60, "second"],
  [60, "minute"],
  [24, "hour"],
  [7, "day"],
  [4.35, "week"],
  [12, "month"],
  [Infinity, "year"],
];

export function relativeTime(iso) {
  let value = (new Date(iso).getTime() - Date.now()) / 1000;
  for (const [size, unit] of STEPS) {
    if (Math.abs(value) < size) return unit === "second" ? "just now" : relative.format(Math.round(value), unit);
    value /= size;
  }
  return "";
}

export const fmt = (n) => n.toLocaleString("en-US");
export const short = (sha) => (sha || "").slice(0, 7);

// A file's size as "820 B", "12 KB" or "1.2 MB"
export function bytes(n) {
  if (n < 1000) return `${n} B`;
  const [value, unit] = n < 1e6 ? [n / 1e3, "KB"] : n < 1e9 ? [n / 1e6, "MB"] : [n / 1e9, "GB"];
  return `${value < 10 ? value.toFixed(1) : Math.round(value)} ${unit}`;
}

// A version's file as the Files panel's row says it: "plan.md · 12 KB", by the bytes Spiffa stores, or stored before a
// purge; a text in git's file, whose bytes live in git, and a missing file, by its name alone
export const fileLine = (f) => (f.missing || !(f.hash || f.purged) ? f.name : `${f.name} · ${bytes(f.size)}`);

// A missing file's reason (ui-spec.md section 21), a phrase that reads after "This file was", as words of their own:
// "Not found when it was imported"
export const missingReason = (reason) => `${reason[0].toUpperCase()}${reason.slice(1)}`;

// A stored file's address; a name gives its type and its download name
export const blobUrl = (hash, name) => `/api/blobs/${hash}${name ? `?name=${encodeURIComponent(name)}` : ""}`;

// How often the page reads again what the server is still making for it (a model's stats, a light copy, a profile's
// build), besides the asset's live updates
export const PENDING_POLL = 5000;

// Render profiles and their builds, for the 3D viewer's looks (viewer/look.js, a panel's Dropdown): the profiles that
// draw an asset kind, in the order they were registered (api.Profile); a profile's builds, newest first (the newest
// `limit` of them; all when left out), and one by its id or output hash
// (api.ProfileBuild); a build with the default arguments asked for (the answer is the build queued); an asset's own
// look set ("three", a profile's id, or null for none); and a build's meta.source reported for its note.
const part = (text) => encodeURIComponent(text);
export const profilesFor = (kind) => api("GET", `/api/profiles?kind=${part(kind)}`);
export const profileBuilds = (id, limit) => api("GET", `/api/profiles/${part(id)}/builds${limit ? `?limit=${limit}` : ""}`);
export const profileBuild = (id, build) => api("GET", `/api/profiles/${part(id)}/builds/${part(build)}`);
export const requestBuild = (id) => api("POST", `/api/profiles/${part(id)}/builds`, {});
export const setAssetProfile = (slug, profile) => api("PUT", `/api/assets/${slug}/-/profile`, { profile });
// the owner's saved view `key` (1–9) of an asset, {camera, view} (viewer/bookmarks.js); anyone else is refused
export const saveView = (slug, key, saved) => api("PUT", `/api/assets/${slug}/-/views/${key}`, saved);
export const reportBuildSource = (id, build, metaSource) => api("POST", `/api/profiles/${part(id)}/builds/${part(build)}/source`, { metaSource });

// The project's assets.json (ui-spec.md section 24): an entry's use set by the owner (api.AssetsWrite); the owner's
// Make a decision on a thread, with an optional line for the agent (api.Comment); a decision deleted (api.AssetsWrite);
// a thread's picture marked as a reference asset (api.ReferenceMark), and unmarked (api.AssetsWrite)
export const setEntryUse = (slug, use) => api("PUT", `/api/assets/${slug}/-/entry`, { use });
export const askDecision = (threadId, body, clientId, draft) => api("POST", `/api/threads/${threadId}/decide`, { body, clientId, draft });
export const deleteDecision = (slug, id) => api("DELETE", `/api/assets/${slug}/-/decisions/${part(id)}`);
export const markReference = (threadId, hash) => api("POST", `/api/threads/${threadId}/references`, { hash });
export const unmarkReference = (threadId, hash) => api("DELETE", `/api/threads/${threadId}/references/${hash}`);

// The stats of version n's model in `role` (GET …/stats, api.VersionStats): {state: pending | done | failed, stats,
// previous (the version they are compared with, 0 for none), delta (the change since it, once both are made), error};
// with a level (an LOD level's key), the stats of the meshes that level shows and the change at that level, with level
// and previousMissing (version previous has no level of that key, so no delta)
export const versionStats = (slug, n, role, level) =>
  api("GET", `/api/assets/${slug}/-/versions/${n}/stats?role=${encodeURIComponent(role)}${level ? `&level=${encodeURIComponent(level)}` : ""}`);

// Changes version n's LOD levels (PUT …/lod, the owner's or the version's author's), `change` exactly one of {levels},
// {keep: "detected"}, {clear: true} and {from: {<key>: metres}}; the page reads the version again on its version.lod
export const setLevels = (slug, n, change) => api("PUT", `/api/assets/${slug}/-/versions/${n}/lod`, change);

// What a file is by its MIME type, as Review shows it, the side panel picks its icon and a comment shows an attachment:
// "image", "video", "audio", "text" (text/* and JSON), "model", or null for anything else
export function mediaOf(mime) {
  if (mime.startsWith("text/") || mime.startsWith("application/json")) return "text";
  const type = mime.split("/")[0];
  return ["image", "video", "audio", "model"].includes(type) ? type : null;
}
export const isMac = /Mac|iPhone|iPad/.test(navigator.platform);

// What the owner types, kept on the server (/api/drafts) and in memory first, outside React, so live updates and
// re-renders never lose it and a failed save never loses text: memory holds it until a save gets through. Memory and
// the server keep each draft under its stored key (notes/keys.js storedDraftKey), which names the asset by its project,
// so two projects' assets of the same slug never share one; the page names a key as its address's project does
// (draftKeyAt): by the slug alone on that project's pages (ui-spec.md section 12).
const SAVE_AFTER = 500;
const RETRY_AFTER = 4000;
// the longest a comment waits for a save of its draft that is on its way (onServer)
const SAVE_WAIT = 3000;
// stored key → {body, asset, version, anchor, data, attachments}, or null while its removal is on its way. attachments are
// the draft's files as the server answers them ({hash, role, meta, mime, size, url}); left out, a save keeps the
// server's.
const drafts = new Map();
// key → the project its draft was put or removed in (the address's handle then; none outside one), whose asset its
// saves name whatever project the address is in by the time they go (a save waits 500 ms, a retry 4 s)
const homes = new Map();
// stored key → the name of the draft's asset by its project, <handle>:<slug>, as it was put or the server answered it,
// by which a read and the version picker find an asset's drafts
const names = new Map();
const timers = new Map();
// key → its requests on their way; the keys asked to save meanwhile, saved once those are all back
const sending = new Map();
const changed = new Set();
// key → what is called once no request for it is on its way
const quiet = new Map();
// keys whose newest text is on its way in a request that outlives the page (keepalive)
const outliving = new Set();
// keys whose last save failed, retried until one gets through
const unsaved = new Set();
// key → the server's message for a text it refused for good, which is not sent again until it changes
const refused = new Map();
// key → when the server last saved the draft as this page knows it (its `updated`), which names that text of it: a
// removal names it, and takes away no draft saved since on another device. None while a save may or may not have landed.
const savedAt = new Map();
const listeners = new Set();
// the reads of drafts on their way, each the keys changed since it was sent, whose answer is older than memory
const reads = new Set();
// the keys memory holds a draft under, as the address's project names them, the same list until memory or that project
// changes (api.drafts.keys)
let keys = null;
let keysAt;

// the address's project, as a key names it: NO_PROJECT outside one
const here = () => addressHandle() ?? NO_PROJECT;
// a key the page names, as memory and the server keep it
const stored = (key) => storedDraftKey(key, here());

// a draft's address, in the project it was changed in; `updated` names the one the server saved then
function draftPath(key, updated) {
  const query = new URLSearchParams();
  if (homes.get(key)) query.set("project", homes.get(key));
  if (updated) query.set("updated", updated);
  return `/api/drafts/${key.split("/").map(encodeURIComponent).join("/")}${query.size ? `?${query}` : ""}`;
}

// a 4xx other than a timeout (408) or too many requests (429) says the same text would fail again: the server
// refused it and made nothing of it
export const forGood = (e) => e.status >= 400 && e.status < 500 && e.status !== 408 && e.status !== 429;

function notify() {
  for (const listener of listeners) listener();
}

// A key's state after a save: saved, failed (retried), or refused for good with the server's message.
function setState(key, failed, message = null) {
  if (unsaved.has(key) === failed && (refused.get(key) ?? null) === message) return;
  if (failed) unsaved.add(key);
  else unsaved.delete(key);
  if (message) refused.set(key, message);
  else refused.delete(key);
  notify();
}

// What a send carries, to tell a send of the same comment from one of another: its text and its files
export const sendable = (text, files) => JSON.stringify([text, (files ?? []).map((f) => f.hash)]);

// The drafts of `want` (an asset's name by its project) that memory holds just as the server last saved them, key →
// draft: nothing typed since, and no save of them waiting or on its way. A note's is left out: its key names its
// clientId, so it makes one thread wherever it is sent from, and it stays as it was sent until its answer comes.
const unchanged = (want) =>
  new Map(
    [...drafts].filter(([key, draft]) => draft && names.get(key) === want && savedAt.has(key) && !timers.has(key) && !sending.has(key) && !noteDraftOf(key)),
  );

// Takes from memory those of `held` (unchanged) the server's `answer` to a read sent after no longer has, and answers
// their keys: sent or cancelled in another tab or on another device, which takes away only a draft as it knew it, so
// nothing newer is lost. One changed here while the read was on its way stays (U11).
function dropGone(held, answer) {
  const kept = new Set(answer.map((d) => d.key));
  const gone = [...held].filter(([key, draft]) => !kept.has(key) && drafts.get(key) === draft).map(([key]) => key);
  if (!gone.length) return gone;
  for (const key of gone) {
    drafts.delete(key);
    savedAt.delete(key);
  }
  keys = null;
  notify();
  return gone;
}

function schedule(key, delay) {
  clearTimeout(timers.get(key));
  timers.set(key, setTimeout(() => save(key), delay));
}

async function save(key, init = {}) {
  clearTimeout(timers.get(key));
  timers.delete(key);
  if (sending.has(key)) {
    // sent again once the requests on their way are back, so the newest text lands last
    changed.add(key);
    // but leaving the page cannot wait: the browser drops a request on its way that is not keepalive
    if (!init.keepalive) return;
  }
  const draft = drafts.get(key);
  // beside a save still on its way, as the page goes, a removal takes whatever that one leaves
  const known = sending.has(key) ? undefined : savedAt.get(key);
  sending.set(key, (sending.get(key) ?? 0) + 1);
  if (init.keepalive) outliving.add(key);
  try {
    if (draft) {
      const { body, asset = "", version = 0, anchor = null, data, attachments } = draft;
      const { updated } = await api("PUT", draftPath(key), { body, asset, version, anchor, data, attachments: attachmentInputs(attachments) }, init);
      // of two saves on their way, as when the page was hidden, the server holds the later one
      if (!updated) savedAt.delete(key);
      else if (!(savedAt.get(key) > updated)) savedAt.set(key, updated);
    } else {
      await api("DELETE", draftPath(key, known), undefined, init);
      if (drafts.get(key) === null) {
        drafts.delete(key);
        savedAt.delete(key);
      }
    }
    setState(key, false);
  } catch (e) {
    outliving.delete(key);
    if (draft) savedAt.delete(key);
    if (forGood(e)) setState(key, true, e.message);
    else {
      setState(key, true);
      schedule(key, RETRY_AFTER);
    }
  } finally {
    const left = sending.get(key) - 1;
    if (left) sending.set(key, left);
    else {
      sending.delete(key);
      outliving.delete(key);
      if (changed.delete(key)) save(key);
      else {
        for (const done of quiet.get(key) ?? []) done();
        quiet.delete(key);
      }
    }
  }
}

// `key` is a stored key; `home` is the project the change is made in: the address's handle now, unless the caller read
// it earlier
function change(key, draft, home = addressHandle()) {
  drafts.set(key, draft);
  homes.set(key, home);
  if (draft?.asset) names.set(key, nameIn(draft.asset, home));
  keys = null;
  for (const read of reads) read.add(key);
  outliving.delete(key);
  schedule(key, SAVE_AFTER);
  notify();
}

api.drafts = {
  // The asset's drafts from the server, kept in memory, where one changed or removed on this page wins; the
  // listeners hear the ones it brought, so a composer that opened before them takes its draft.
  async get(asset) {
    // the project the read is sent in, where the drafts it moves stay whatever project the address is in by the answer
    const home = addressHandle();
    const want = nameIn(asset, home);
    const held = unchanged(want);
    const since = new Set();
    reads.add(since);
    const answer = await api("GET", `/api/drafts?asset=${encodeURIComponent(asset)}`).finally(() => reads.delete(since));
    dropGone(held, answer);
    const storedKeys = new Set(answer.map((d) => d.key));
    let brought = false;
    for (const { key, asset: now, handle, body, version, anchor, data, attachments, updated } of answer) {
      // sent or cancelled since the read went out, and its removal already done: the answer is the older word
      if (since.has(key) && !drafts.has(key)) continue;
      // A name with its project (<handle>:<slug>, a compare panel's) stays the name memory holds; a slug alone may be
      // an old one the server still answers: the drafts are the asset's under its slug now.
      const name = asset.includes(":") || !now ? asset : now;
      // the asset's name by its project now, which its keys name: a key that names it otherwise (an old slug, or a slug
      // alone, saved by a page before keys named the project) moves to the key of that name
      const current = now ? `${handle || NO_PROJECT}:${now}` : want;
      const moved = now ? movedDraftKey(key, current, version) : null;
      if (moved) {
        // memory's text, when the page changed it, else the server's; a draft already under the new key, in memory
        // or on the server, is newer than the old key's and is never written over: both stay
        const text = drafts.has(key) ? drafts.get(key) : { body, version, anchor, data, attachments };
        if (text && !drafts.has(moved) && !storedKeys.has(moved)) {
          change(moved, { ...text, asset: name }, home);
          names.set(moved, current);
          change(key, null, home);
        }
        continue;
      }
      names.set(key, current);
      if (drafts.has(key)) continue;
      drafts.set(key, { body, asset: name, version, anchor, data, attachments });
      if (updated) savedAt.set(key, updated);
      brought = true;
    }
    if (brought) {
      keys = null;
      notify();
    }
    const at = home ?? NO_PROJECT;
    return [...drafts].filter(([key, d]) => d && names.get(key) === want).map(([key, d]) => ({ key: draftKeyAt(key, at), ...d }));
  },
  // Lets go of the asset's drafts that were sent or cancelled in another tab or on another device, and answers their
  // keys, so that one whose comment is made is not sent again from here. The live event of that comment is when to ask:
  // its draft went in the same write. It brings none in, and asks nothing while memory holds none it could let go of.
  async follow(asset) {
    const held = unchanged(nameIn(asset, addressHandle()));
    if (!held.size) return [];
    const at = here();
    return dropGone(held, await api("GET", `/api/drafts?asset=${encodeURIComponent(asset)}`)).map((key) => draftKeyAt(key, at));
  },
  // The draft as the server has it, {key, updated}, for the comment sent from it to take along; undefined when this page
  // knows of none there. A save of it on its way is waited for: the comment would take along the draft before it, and
  // another device that holds that one would not hear that the draft is gone.
  async onServer(key) {
    const name = stored(key);
    if (sending.has(name)) {
      let timer;
      await new Promise((done) => {
        quiet.set(name, [...(quiet.get(name) ?? []), done]);
        timer = setTimeout(done, SAVE_WAIT);
      });
      clearTimeout(timer);
    }
    return savedAt.has(name) ? { key: name, updated: savedAt.get(name) } : undefined;
  },
  // a key as the page names it (draftKeyAt): in the address's project
  put: (key, draft) => change(stored(key), draft),
  // Removes the draft, on the server at once: there is nothing more to type that a save would wait for, and a page left
  // a moment after Cancel would leave the draft there, to come back. One that is gone already, as a sent reply's when its
  // composer closes, is not removed twice.
  remove(key) {
    const name = stored(key);
    if (!drafts.get(name)) return;
    change(name, null);
    save(name);
  },
  // The comment under `key` was sent with this text and these files. Its draft goes while it is still that; text typed
  // or a file taken off while it was on its way stays, as the draft (U11). Answers whether nothing of the draft is left.
  sent(key, text, files) {
    const draft = drafts.get(stored(key));
    if (draft && sendable(draft.body, draft.attachments) !== sendable(text, files)) return false;
    api.drafts.remove(key);
    return true;
  },
  peek: (key) => drafts.get(stored(key)) ?? undefined,
  // every key memory holds a draft under, on any asset, as the address's project names it: the same array until memory
  // or that project changes
  keys() {
    if (keys && keysAt === here()) return keys;
    keysAt = here();
    return (keys = [...drafts].filter(([, d]) => d).map(([key]) => draftKeyAt(key, keysAt)));
  },
  // The versions of `asset` that hold a general or line comment's draft with text or files, as "1 3": a string, so it
  // is the same snapshot while they are the same versions
  versions(asset) {
    const want = nameIn(asset, addressHandle());
    const numbers = new Set();
    for (const [key, d] of drafts) {
      if (d && names.get(key) === want && /^(general|new):/.test(key) && (d.body.trim() || d.attachments?.length)) numbers.add(d.version);
    }
    return [...numbers].sort((a, b) => a - b).join(" ");
  },
  // false while the draft's last save failed: memory keeps it, and it is being tried again unless refused
  saved: (key) => !unsaved.has(stored(key)),
  // the server's message when it refused the draft's text for good, else null: a changed text is sent again
  problem: (key) => refused.get(stored(key)) ?? null,
  // calls listener whenever memory changes (a put, a removal, drafts a read brought) or a draft's saved state or
  // problem does; answers the unsubscribe
  subscribe(listener) {
    listeners.add(listener);
    return () => listeners.delete(listener);
  },
};

// Leaving the page, or hiding it (a phone's app switch, where Safari often skips pagehide), sends every save waiting
// or on its way in a request that outlives the page, unless its newest text is in one already.
function flush() {
  for (const key of new Set([...timers.keys(), ...sending.keys()])) {
    if (!outliving.has(key)) save(key, { keepalive: true });
  }
}
addEventListener("pagehide", flush);
document.addEventListener("visibilitychange", () => document.visibilityState === "hidden" && flush());
