import { useEffect, useRef, useState } from "react";
import { api } from "./api.js";
import { currentHandle } from "./project.js";

// Live updates (ui-spec.md section 11): the server's events on a WebSocket, else polled every 4 seconds.
// Waits before connecting again after a close, by the attempt since the last socket that opened.
const BACKOFF = [1000, 2000, 4000, 8000];
// failed connects in a row before polling takes over
const FAILS_BEFORE_POLLING = 2;
const POLL_EVERY = 4000;
// the most events /api/events answers at once: a full answer may have more after it
const PAGE = 500;
// a gateway's answers that the server is out of its reach: bad gateway, unavailable, timeout, Cloudflare's tunnel down
const UNREACHABLE = [502, 503, 504, 530];

// "?name=value&…" of the params that are set, "" when none is
function query(params) {
  const q = String(new URLSearchParams(Object.entries(params).filter(([, v]) => v !== null && v !== "")));
  return q && `?${q}`;
}

// the events of a project's assets.json: a checkout's file changed (assets.changed, on no asset), or written on the
// owner's act (assets.written, on no asset for a first fill)
const FILE_EVENTS = ["assets.changed", "assets.written"];

// Whether an asset's page reads again on the event e: its asset's (a version.lod, a version's changed levels, included),
// a resync, one of assets.json's, which may name no asset or another (a reference's entry is written on its own asset),
// or a rename (asset.slug), which names the asset by its new slug, so the page of its old one reads it and moves there
export const forAsset = (slug, e) => e.type === "resync" || e.asset === slug || FILE_EVENTS.includes(e.type) || e.type === "asset.slug";

// Whether the page in the project `handle` (null outside one) hears the event e: any but one on an asset of another
// project (e.handle, "" for none) (ui-spec.md section 39)
export const ofThisProject = (e, handle) => !handle || !e.handle || e.handle === handle;

// Follows the project of the page's address, at the handle `handle`, to the handle it has now: settings the owner
// allowed (a request.decided) may have given it another, whose name its assets' events carry from then on, so the
// page at the old one would drop them all (ofThisProject). Then the page goes to the same address under the new handle,
// in place of the old one, which still leads to the project (a reload would land there too).
export async function followHandle(handle) {
  let now;
  try {
    ({ handle: now } = await api("GET", `/api/projects/view?project=${encodeURIComponent(handle)}`));
  } catch {
    return;
  }
  if (!now || now === handle || currentHandle() !== handle) return;
  history.replaceState(null, "", `${location.pathname.replace(/^\/p\/[^/]+/, () => `/p/${now}`)}${location.search ?? ""}${location.hash ?? ""}`);
  dispatchEvent(new PopStateEvent("popstate"));
}

// Calls onEvent with each event in scope ({asset} or every asset; null for none, as for an asset that is not
// there) once, in order, and with {type: "resync"} when events may have been missed, as when a stream starts with no
// event to resume from: the screen loads again. An asset's scope follows every event and keeps those forAsset takes,
// so the page hears of assets.json too. Events on another project's assets are dropped (ofThisProject); a page in a
// project follows it to a new handle on a decided request (followHandle). `state` is
// live (a socket is open, or reconnecting before 2 failures), polling, down (polls get no answer, or a gateway's that
// the server is out of reach) or failing (the server answers polls with another error). A 401 or 403 goes to the
// pairing screen (api.js).
export function useLive(scope, onEvent) {
  const [state, setState] = useState("live");
  const handler = useRef(onEvent);
  handler.current = onEvent;
  const asset = scope && (scope.asset ?? "");
  useEffect(() => {
    if (asset === null) return undefined;
    const handle = currentHandle();
    return startLive(
      {},
      (e) => {
        if (handle && e.type === "request.decided") followHandle(handle);
        if (ofThisProject(e, handle) && (!asset || forAsset(asset, e))) handler.current(e);
      },
      setState,
    );
  }, [asset]);
  return { state };
}

// useLive without React: follows the events until the function it answers is called; setState hears each state.
export function startLive({ asset = "" }, onEvent, setState) {
  let stopped = false;
  let last = null; // the id of the last event seen
  let failures = 0; // failed connects in a row
  let attempt = 0; // reconnects since the last socket that opened
  let socket = null;
  let reconnect = null;
  let poller = null;
  // the poll loop that may run, 0 for none: a loop whose number is no longer it stops at its next step,
  // so a loop stopped while its request was on its way never runs on beside a newer one
  let loop = 0;
  let loops = 0;

  const deliver = (e) => {
    if (last !== null && e.id <= last) return;
    last = e.id;
    onEvent(e);
  };
  const resync = () => onEvent({ type: "resync" });

  function connect() {
    reconnect = null;
    const fresh = last === null;
    const ws = new WebSocket(`${location.protocol === "https:" ? "wss" : "ws"}://${location.host}/api/ws${query({ after: last, asset })}`);
    socket = ws;
    let opened = false;
    ws.onopen = () => {
      opened = true;
      failures = 0;
      attempt = 0;
      stopPolling();
      setState("live");
      if (fresh) resync();
    };
    ws.onmessage = (m) => deliver(JSON.parse(m.data));
    ws.onclose = ({ code }) => {
      if (stopped || socket !== ws) return;
      socket = null;
      if (code === 1008) {
        // this device was revoked
        location.assign("/pair");
        return;
      }
      if (code === 1013) {
        // fell behind: catch up at once
        connect();
        return;
      }
      if (!opened) failures += 1;
      if (failures >= FAILS_BEFORE_POLLING && !loop) {
        loop = ++loops;
        poll(loop);
      }
      reconnect = setTimeout(connect, BACKOFF[Math.min(attempt, BACKOFF.length - 1)]);
      attempt += 1;
    };
  }

  async function poll(n) {
    poller = null;
    const gone = () => stopped || n !== loop;
    try {
      if (last === null) {
        const newest = await api("GET", `/api/events${query({ newest: 1, asset })}`);
        if (gone()) return;
        last = newest.at(-1)?.id ?? 0;
        resync();
      }
      let events;
      do {
        events = await api("GET", `/api/events${query({ after: last, asset })}`);
        if (gone()) return;
        events.forEach(deliver);
      } while (events.length >= PAGE);
      setState("polling");
    } catch (e) {
      if (gone()) return;
      setState(e.status === 0 || UNREACHABLE.includes(e.status) ? "down" : "failing");
    }
    poller = setTimeout(() => poll(n), POLL_EVERY);
  }

  function stopPolling() {
    loop = 0;
    clearTimeout(poller);
    poller = null;
  }

  connect();
  return () => {
    stopped = true;
    clearTimeout(reconnect);
    stopPolling();
    socket?.close();
  };
}
