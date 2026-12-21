// Level match (ui-spec.md section 34, Listening room): every sound in the room is turned down to the quietest one's
// integrated loudness from media-stats, so none is louder than it was and none clips. A sound ffmpeg measured no
// integrated loudness of, but a true peak, is too short for LUFS: it is matched by its true peak − 10 dB
// (docs/notes/measurements.md, *Sound: loudness and comparisons*). A silent or unmeasured sound gets 0 dB. Raw levels
// plays every sound at 0 dB.

// how far under its true peak a sound too short for LUFS is taken to be
const PEAK_TO_LOUDNESS = 10;

// a gain in dB to a tenth, never −0
const tenth = (db) => Math.round(db * 10) / 10 + 0;

// the loudness a source is matched by, null when it has none
const loudnessOf = ({ integrated, truePeak, short }) => integrated ?? (short && truePeak !== null && truePeak !== undefined ? truePeak - PEAK_TO_LOUDNESS : null);

// matchGains(sources [{id, integrated, truePeak, short}]) → Map<id, dB>: the gain that brings each down to the
// quietest source's loudness, 0 for one with none; `short` marks a source matched by its true peak.
export function matchGains(sources) {
  const levels = sources.map((s) => [s.id, loudnessOf(s)]);
  const measured = levels.filter(([, l]) => l !== null).map(([, l]) => l);
  const quietest = Math.min(...measured);
  return new Map(levels.map(([id, l]) => [id, l === null ? 0 : tenth(quietest - l)]));
}

// a source of matchGains from a media-stats answer (media/fetch.js mediaStats) of the file `id`; its loudness null
// until the stats are made
export function levelSource(id, answer) {
  const audio = answer?.state === "done" ? (answer.stats?.audio ?? {}) : {};
  const integrated = audio.integrated ?? null;
  const truePeak = audio.truePeak ?? null;
  return { id, integrated, truePeak, short: integrated === null && truePeak !== null };
}

// a gain in dB as a factor of the signal
export const dbToGain = (db) => 10 ** (db / 20);
