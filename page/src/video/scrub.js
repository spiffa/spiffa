// Scrubbing (ui-spec.md section 33, Timeline): a drag asks for a frame on every pointer move, far faster than frames
// decode, so the requests are coalesced rather than queued.

// latestOnly(run) → want(n): run(n), which answers a promise, for the newest n wanted, one at a time: while a run is
// under way, only the last n wanted meanwhile waits for it, and those wanted before it are dropped, so wanting faster
// than run answers never builds a backlog. A run that fails is no failure of the next. want.idle() resolves once
// nothing runs or waits.
export function latestOnly(run) {
  let running = null;
  let waiting = false;
  let next;
  const want = (n) => {
    next = n;
    waiting = true;
    running ??= (async () => {
      while (waiting) {
        waiting = false;
        try {
          await run(next);
        } catch {
          // the next run, or the exact frame drawn on release, says what is wrong
        }
      }
      running = null;
    })();
  };
  want.idle = () => running ?? Promise.resolve();
  return want;
}
