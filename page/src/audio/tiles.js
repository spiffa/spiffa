// Which spectrogram tiles the audio viewer draws (ui-spec.md section 34): the server's tiles are 512 px wide
// and 2^k seconds long, from 0.5 to 64 s, aligned to multiples of their length.

export const TILE_WIDTH = 512;
export const TILE_HEIGHT = 256;

// the audio-spectrogram recipe's rev (internal/derive/recipes.go; tests/audio-scale.test.mjs keeps the two the same),
// which a tile's address carries (media/fetch.js spectrogramUrl)
export const spectrogramRev = 2;
const SHORTEST = 0.5;
const LONGEST = 64;

// the tile length for a view of `pxPerSecond` screen pixels a second: the longest that still gives at least one tile
// pixel per screen pixel (512 / s ≥ pxPerSecond), or the shortest when even that is too coarse
export function tileSeconds(pxPerSecond) {
  let s = LONGEST;
  while (s > SHORTEST && TILE_WIDTH / s < pxPerSecond) s /= 2;
  return s;
}

// the tile holding `seconds` at `pxPerSecond`: {s, index}, its length and its number from 0
export function tileFor(seconds, pxPerSecond) {
  const s = tileSeconds(pxPerSecond);
  return { s, index: Math.floor(seconds / s) };
}

// the tiles of length s that a view from `start` to `end` seconds shows of a sound `duration` long, in the order they
// are seen (from the left), each a number from 0
export function visibleTiles(start, end, s, duration) {
  const first = Math.max(0, Math.floor(start / s));
  const last = Math.min(Math.ceil(duration / s) - 1, Math.floor(end / s));
  const out = [];
  for (let i = first; i <= last; i++) out.push(i);
  return out;
}

// decoded tiles kept at most, each TILE_WIDTH × TILE_HEIGHT RGBA (0.5 MiB): 24 MiB, a phone's share; the tiles in view
// stay even past it
export const TILE_BUDGET = 48;
// tiles fetched at once
const AT_ONCE = 4;
// how long a tile the server is still making waits before it is asked for again (the server itself waits up to 15 s)
const AGAIN = 1000;

// a tile's key: its length and its number
export const tileKey = (s, index) => `${s}/${index}`;

// The decoded tiles by key ({bitmap}, or {failed} for one that cannot be made), at most `budget` of them: past it the
// least recently drawn tile not in view goes, its bitmap closed.
export class TileCache {
  constructor(budget = TILE_BUDGET) {
    this.budget = budget;
    this.tiles = new Map();
    this.inView = new Set();
  }

  get size() {
    return this.tiles.size;
  }

  has(key) {
    return this.tiles.has(key);
  }

  // the tile, now the most recently drawn
  get(key) {
    const tile = this.tiles.get(key);
    if (tile) {
      this.tiles.delete(key);
      this.tiles.set(key, tile);
    }
    return tile;
  }

  set(key, tile) {
    this.tiles.delete(key);
    this.tiles.set(key, tile);
    this.trim();
  }

  // the keys in view, which stay
  keep(keys) {
    this.inView = new Set(keys);
    this.trim();
  }

  trim() {
    for (const [key, tile] of this.tiles) {
      if (this.tiles.size <= this.budget) return;
      if (this.inView.has(key)) continue;
      tile.bitmap?.close();
      this.tiles.delete(key);
    }
  }

  clear() {
    for (const tile of this.tiles.values()) tile.bitmap?.close();
    this.tiles.clear();
  }
}

// One sound's tile fetches: the tiles in view not in its cache yet, `atOnce` at a time from the left. A request that
// finishes asks for the tiles in view then, whichever view asked for it; a tile still being made (`fetchTile` answers
// null) holds its place for `again` ms, then is asked for again while in view. `fetchTile(s, index)` answers {bitmap}
// or {failed}, or null; `onTile()` follows each tile kept. close() drops every tile and closes any that come after.
export class TileQueue {
  constructor({ fetchTile, onTile, atOnce = AT_ONCE, again = AGAIN, cache = new TileCache() }) {
    Object.assign(this, { fetchTile, onTile, atOnce, again, cache });
    this.wanted = [];
    this.asking = new Set();
    this.waiting = new Map();
    this.closed = false;
  }

  // the view now shows tiles `indexes` of length s, from the left
  want(s, indexes) {
    this.wanted = indexes.map((index) => ({ s, index, key: tileKey(s, index) }));
    const keys = new Set(this.wanted.map((t) => t.key));
    // a tile left the view no longer holds a place while it waits
    for (const [key, timer] of this.waiting) {
      if (keys.has(key)) continue;
      clearTimeout(timer);
      this.waiting.delete(key);
      this.asking.delete(key);
    }
    this.cache.keep(keys);
    this.pump();
  }

  pump() {
    if (this.closed) return;
    for (const { s, index, key } of this.wanted) {
      if (this.asking.size >= this.atOnce) return;
      if (!this.cache.has(key) && !this.asking.has(key)) this.ask(s, index, key);
    }
  }

  ask(s, index, key) {
    this.asking.add(key);
    let fetching;
    try {
      fetching = Promise.resolve(this.fetchTile(s, index));
    } catch {
      fetching = Promise.resolve(null);
    }
    fetching
      .catch(() => null)
      .then((tile) => {
        if (this.closed) {
          tile?.bitmap?.close();
          return;
        }
        if (!tile) {
          this.waiting.set(key, setTimeout(() => {
            this.waiting.delete(key);
            this.asking.delete(key);
            this.pump();
          }, this.again));
          return;
        }
        this.asking.delete(key);
        this.cache.set(key, tile);
        this.onTile();
        this.pump();
      });
  }

  close() {
    this.closed = true;
    for (const timer of this.waiting.values()) clearTimeout(timer);
    this.waiting.clear();
    this.asking.clear();
    this.cache.clear();
  }
}
