// A video's exact frames (ui-spec.md section 33): frame n of the review timeline, read from the
// playable copy, the server's H.264 proxy (constant rate, no B-frames, its index first). mp4box reads the proxy's
// sample table from Range fetches; frame n is the sample whose presentation time × rate rounds to n. Where the browser
// decodes H.264 itself (WebCodecs' VideoDecoder), frame n is decoded from its GOP's keyframe on; elsewhere the page's
// <video> seeks to the middle of frame n and requestVideoFrameCallback's mediaTime confirms it. Decoded frames are kept
// as ImageBitmaps, the newest within CACHE_BYTES.
import { createFile, DataStream, Endianness, MP4BoxBuffer } from "mp4box";

// the decoded frames kept, at 4 bytes a pixel
export const CACHE_BYTES = 64 << 20;
// the Range requests in flight at once
const FETCHES = 4;
// the bytes of each read while the index is looked for: a proxy of several minutes has its index in the first
const HEAD = 1 << 20;
// samples this close in the file are fetched in one request, with the bytes between them (the sound's)
const GAP = 64 << 10;

// openFrames(url, {rate, signal, video}) → {count, mode, rate, frame(n), cacheBytes(), close()} for the proxy at url,
// whose review rate is `rate` ([num, den]); without one (the file's stats not read), the proxy's own, as it is made
// constant at the review rate, and `rate` answers the one used. mode is 'decode' (VideoDecoder decodes every frame) or
// 'seek' (no VideoDecoder, or one that cannot decode this proxy: `video`, the <video> playing url, is sought instead).
// frame(n) answers frame n (0 ≤ n < count) as an ImageBitmap the frames keep: draw it at once and never close it.
// Requests are answered one after another. close(), or `signal` aborting, ends the decoder and frees every bitmap.
export async function openFrames(url, { rate, signal, video }) {
  const read = rangeReader(url, signal);
  const movie = await readMovie(read);
  const { samples } = movie;
  rate ??= proxyRate(samples);
  const { sampleAt, frameOf } = frameTable(samples, rate);
  const config = {
    codec: movie.codec,
    description: movie.description,
    codedWidth: movie.width,
    codedHeight: movie.height,
    optimizeForLatency: true,
  };
  const decodes = await canDecode(config);
  if (!decodes && !video) throw new Error("This browser can't decode frames itself, and no video was given to seek");
  const kept = bitmaps(CACHE_BYTES);
  const take = decodes ? decoding(movie, frameOf, config, read, kept) : seeking(video, rate, kept, signal);
  let queue = Promise.resolve();
  const close = () => {
    take.close?.();
    kept.clear();
  };
  signal?.addEventListener("abort", close, { once: true });

  return {
    count: sampleAt.length,
    mode: decodes ? "decode" : "seek",
    rate,
    frame(n) {
      if (!(n >= 0 && n < sampleAt.length && sampleAt[n] !== undefined)) return Promise.reject(new RangeError(`The video has no frame ${n}.`));
      const hit = kept.get(n);
      if (hit) return Promise.resolve(hit);
      const answer = queue.then(() => kept.get(n) ?? take.frame(n, sampleAt[n]));
      queue = answer.catch(() => {});
      return answer;
    },
    cacheBytes: () => kept.bytes(),
    close,
  };
}

// Whether VideoDecoder decodes `config` here: it may be missing, or refuse the codec.
async function canDecode(config) {
  if (typeof globalThis.VideoDecoder !== "function") return false;
  try {
    return (await globalThis.VideoDecoder.isConfigSupported(config)).supported === true;
  } catch {
    return false;
  }
}

// read(start, end) → the bytes [start, end) of url, by a Range request; at most FETCHES are in flight, the rest wait.
// size() is the file's size once a request has told it.
function rangeReader(url, signal) {
  let active = 0;
  let size = Infinity;
  const waiting = [];
  async function read(start, end) {
    if (active >= FETCHES) await new Promise((resolve) => waiting.push(resolve));
    active++;
    try {
      const res = await fetch(url, { headers: { Range: `bytes=${start}-${end - 1}` }, signal });
      if (res.status !== 206) throw new Error(`The playable copy answered ${res.status} to a range request.`);
      size = Number(res.headers.get("Content-Range")?.split("/")[1] ?? size);
      return await res.arrayBuffer();
    } finally {
      active--;
      waiting.shift()?.();
    }
  }
  read.size = () => size;
  return read;
}

// The proxy's video track as mp4box reads it from the file's start: {codec, description (its avcC, without the box's
// header, as VideoDecoder takes it), width, height, samples (in decode order: offset, size, cts, timescale,
// is_sync)}.
async function readMovie(read) {
  const file = createFile();
  let info = null;
  file.onReady = (movie) => {
    info = movie;
  };
  for (let at = 0; !info; ) {
    if (at === undefined || at >= read.size()) throw new Error("The playable copy has no index.");
    const bytes = await read(at, at + HEAD);
    at = file.appendBuffer(MP4BoxBuffer.fromArrayBuffer(bytes, at), at + bytes.byteLength >= read.size());
  }
  const track = info.videoTracks[0];
  if (!track) throw new Error("The playable copy has no video track.");
  const entry = file.getTrackById(track.id).mdia.minf.stbl.stsd.entries[0];
  if (!entry.avcC) throw new Error(`The playable copy is ${track.codec}, not H.264.`);
  const stream = new DataStream(undefined, 0, Endianness.BIG_ENDIAN);
  entry.avcC.write(stream);
  return {
    codec: track.codec,
    description: new Uint8Array(stream.buffer, 8),
    width: track.video.width,
    height: track.video.height,
    samples: file.getTrackSamplesInfo(track.id),
  };
}

// the constant-rate proxy's rate, [num, den] in lowest terms: its timescale over its samples' duration (the most common
// one, as the last sample may be cut short)
function proxyRate(samples) {
  const counts = new Map();
  for (const s of samples) if (s.duration > 0) counts.set(s.duration, (counts.get(s.duration) ?? 0) + 1);
  if (counts.size === 0) throw new Error("The playable copy's frames have no duration.");
  const duration = [...counts].reduce((a, b) => (b[1] > a[1] ? b : a))[0];
  const gcd = (a, b) => (b ? gcd(b, a % b) : a);
  const timescale = samples[0].timescale;
  const d = gcd(timescale, duration);
  return [timescale / d, duration / d];
}

// {sampleAt, frameOf}: frame n → the index of its sample in decode order, the sample whose presentation time from the
// first, × rate, rounds to n; and a sample's index → its frame
function frameTable(samples, [num, den]) {
  const first = samples.reduce((min, s) => Math.min(min, s.cts), Infinity);
  const frameOf = samples.map((s) => Math.round(((s.cts - first) / s.timescale) * (num / den)));
  const sampleAt = [];
  frameOf.forEach((n, i) => {
    sampleAt[n] = i;
  });
  return { sampleAt, frameOf };
}

// Frames decoded by VideoDecoder: frame n's sample i is decoded after every sample from its GOP's keyframe on (the
// proxy has no B-frames, so decode order is display order), their bytes fetched once for the GOP, and the decoder
// flushed. Of the frames decoded on the way, the newest that fit in the bitmaps' budget are kept with n, so stepping
// back within a GOP decodes nothing. Every VideoFrame is closed once its bitmap is made, or at once.
function decoding(movie, frameOf, config, read, kept) {
  const { samples } = movie;
  const frameBytes = movie.width * movie.height * 4;
  const fit = Math.max(1, Math.floor(CACHE_BYTES / frameBytes));
  let decoder = null;
  let run = null;
  // the encoded samples of the last GOP read, by sample index
  let gop = { key: -1, bytes: new Map() };

  const output = (frame) => {
    const n = run?.numbers.get(frame.timestamp);
    if (n === undefined || !run.keep.has(n) || kept.get(n)) {
      frame.close();
      return;
    }
    const made = createImageBitmap(frame)
      .then((bitmap) => kept.put(n, bitmap, frameBytes))
      .finally(() => frame.close());
    run.made.push(made);
  };
  const decoderOf = () => {
    if (decoder?.state !== "configured") {
      // a decode error closes the decoder and rejects its flush(), which reports it
      decoder = new VideoDecoder({ output, error: () => {} });
      decoder.configure(config);
    }
    return decoder;
  };
  const keyOf = (i) => {
    let k = i;
    while (k > 0 && !samples[k].is_sync) k--;
    return k;
  };
  // the samples [k, i]'s bytes, into gop: those it lacks, in spans of samples GAP apart at most, FETCHES at a time
  async function fetchGop(k, i) {
    if (gop.key !== k) gop = { key: k, bytes: new Map() };
    const missing = [];
    for (let j = k; j <= i; j++) if (!gop.bytes.has(j)) missing.push(j);
    missing.sort((a, b) => samples[a].offset - samples[b].offset);
    const spans = [];
    for (const j of missing) {
      const last = spans.at(-1);
      const { offset, size } = samples[j];
      if (last && offset >= last.end && offset - last.end <= GAP) {
        last.end = offset + size;
        last.of.push(j);
      } else spans.push({ start: offset, end: offset + size, of: [j] });
    }
    const into = gop;
    await Promise.all(
      spans.map(async ({ start, end, of }) => {
        const bytes = await read(start, end);
        for (const j of of) into.bytes.set(j, new Uint8Array(bytes, samples[j].offset - start, samples[j].size));
      }),
    );
  }
  const micros = (s) => Math.round((s.cts * 1e6) / s.timescale);

  return {
    async frame(n, i) {
      const k = keyOf(i);
      await fetchGop(k, i);
      const d = decoderOf();
      const numbers = new Map();
      const keep = new Set();
      for (let j = k; j <= i; j++) {
        numbers.set(micros(samples[j]), frameOf[j]);
        if (i - j < fit) keep.add(frameOf[j]);
      }
      run = { numbers, keep, made: [] };
      for (let j = k; j <= i; j++) {
        const s = samples[j];
        d.decode(new EncodedVideoChunk({ type: j === k ? "key" : "delta", timestamp: micros(s), duration: Math.round((s.duration * 1e6) / s.timescale), data: gop.bytes.get(j) }));
      }
      await d.flush();
      await Promise.all(run.made);
      const bitmap = kept.get(n);
      if (!bitmap) throw new Error(`Frame ${n} did not decode.`);
      return bitmap;
    },
    close() {
      if (decoder && decoder.state !== "closed") decoder.close();
    },
  };
}

// a seek that presents no new frame (the frame on screen is already the one sought) is done this long after `seeked`
const SAME_FRAME_MS = 100;
// a seek not done this long after it was asked for fails, so the frames after it are not held up for good
export const SEEK_MS = 15_000;

// Frames by seeking `video` (no VideoDecoder): to the middle of frame n, (n + 0.5) / rate, until a frame presented at
// mediaTime n / rate is confirmed by requestVideoFrameCallback, or SAME_FRAME_MS after `seeked` when the seek
// presented none; the frame is then the <video>'s picture. A seek fails on the <video>'s error (at once if it has one)
// or SEEK_MS after it was asked for.
function seeking(video, [num, den], kept, signal) {
  const frameOf = (seconds) => Math.round((seconds * num) / den);
  // the <video> may wait for play to load; frames need it now
  if (video.preload === "none") video.preload = "auto";
  const broken = () => new Error(`The playable copy did not play here${video.error?.message ? `: ${video.error.message}` : ""}.`);
  const seek = (n) =>
    new Promise((resolve, reject) => {
      if (video.error) {
        reject(broken());
        return;
      }
      let call = null;
      let timer = null;
      const end = () => {
        video.cancelVideoFrameCallback(call);
        clearTimeout(timer);
        clearTimeout(limit);
        video.removeEventListener("seeked", seeked);
        video.removeEventListener("error", errored);
        signal?.removeEventListener("abort", stop);
      };
      const done = () => {
        end();
        resolve();
      };
      const fail = (e) => {
        end();
        reject(e);
      };
      const stop = () => fail(signal.reason);
      const errored = () => fail(broken());
      const limit = setTimeout(() => fail(new Error(`Frame ${n} did not come in ${SEEK_MS / 1000} s.`)), SEEK_MS);
      const watch = (_, { mediaTime }) => {
        if (frameOf(mediaTime) === n && !video.seeking) done();
        else call = video.requestVideoFrameCallback(watch);
      };
      const seeked = () => {
        timer = setTimeout(done, SAME_FRAME_MS);
      };
      signal?.addEventListener("abort", stop, { once: true });
      video.addEventListener("seeked", seeked, { once: true });
      video.addEventListener("error", errored, { once: true });
      call = video.requestVideoFrameCallback(watch);
      video.currentTime = ((n + 0.5) * den) / num;
    });
  return {
    async frame(n) {
      await seek(n);
      const bitmap = await createImageBitmap(video);
      kept.put(n, bitmap, video.videoWidth * video.videoHeight * 4);
      return bitmap;
    },
  };
}

// The decoded frames kept, newest last, within `budget` bytes: put(n, bitmap, bytes) adds one (closing the oldest
// beyond the budget), get(n) answers one and makes it the newest, bytes() what they hold, clear() closes them all.
function bitmaps(budget) {
  const map = new Map();
  let total = 0;
  const drop = (n) => {
    const { bitmap, bytes } = map.get(n);
    map.delete(n);
    total -= bytes;
    bitmap.close();
  };
  return {
    get(n) {
      const hit = map.get(n);
      if (!hit) return null;
      map.delete(n);
      map.set(n, hit);
      return hit.bitmap;
    },
    put(n, bitmap, bytes) {
      if (map.has(n)) drop(n);
      map.set(n, { bitmap, bytes });
      total += bytes;
      for (const old of map.keys()) {
        if (total <= budget || old === n) break;
        drop(old);
      }
    },
    bytes: () => total,
    clear() {
      for (const n of [...map.keys()]) drop(n);
    },
  };
}
