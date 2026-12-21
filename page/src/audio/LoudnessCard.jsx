import { useEffect, useRef, useState } from "react";
import { Card, Skeleton, Spinner } from "@heroui/react";
import { PENDING_POLL, sentence } from "../api.js";
import { mediaStats } from "../media/fetch.js";
import { formatTime } from "../media/time.js";

// The Loudness card (ui-spec.md section 34, Loudness card): a sound file's EBU R128 numbers from the server's
// media-stats, each with its change since the version before ("−14.2 LUFS (−1.2 since v3)"), an unchanged one muted,
// and "—" for a value ffmpeg could not measure (a silent file). The stats are read again every PENDING_POLL while they
// are made, and when `derived` grows (Asset.jsx's count of live refreshes after news of derived files).

const MINUS = "−";
// a number to one decimal with a true minus: "−41.1"
const signed = (n) => `${n < 0 ? MINUS : ""}${Math.abs(n).toFixed(1)}`;
// a change to `digits` decimals with its sign, "+3.0", "−1.2", and whether it rounds to none
const change = (n, digits) => `${n < 0 ? MINUS : "+"}${Math.abs(n).toFixed(digits)}`;
const unchanged = (n, digits) => Math.abs(n) < 0.5 * 10 ** -digits;

const CODECS = { flac: "FLAC", mp3: "MP3", aac: "AAC", opus: "Opus", vorbis: "Vorbis", alac: "ALAC" };
// "48 kHz · stereo · FLAC"
function formatWords(audio) {
  const channels = audio.channels === 1 ? "mono" : audio.channels === 2 ? "stereo" : `${audio.channels} channels`;
  const codec = audio.codec.startsWith("pcm_") ? "PCM" : (CODECS[audio.codec] ?? audio.codec.toUpperCase());
  return `${audio.rate / 1000} kHz · ${channels} · ${codec}`;
}

// the rows: [key in stats.audio, or the stats' duration; label; how the value is written; its change's decimals and
// unit]
const ROWS = [
  ["integrated", "Integrated", (v) => `${signed(v)} LUFS`, 1, ""],
  ["lra", "Loudness range", (v) => `${v.toFixed(1)} LU`, 1, ""],
  ["truePeak", "True peak", (v) => `${signed(v)} dBTP`, 1, ""],
  ["duration", "Duration", formatTime, 3, " s"],
];

// a value with its change since `since` ("v3"), muted when it did not change; "—" for one never measured
function Value({ value, delta, since, format, digits, unit }) {
  if (value === null || value === undefined) return <dd className="text-muted">—</dd>;
  if (!since || delta === undefined) return <dd className="tabular-nums">{format(value)}</dd>;
  return <dd className={`tabular-nums ${unchanged(delta, digits) ? "text-muted" : ""}`}>{`${format(value)} (${change(delta, digits)}${unit} since ${since})`}</dd>;
}

function Body({ answer }) {
  if (!answer) {
    return (
      <div className="flex flex-col gap-2" aria-hidden>
        {["w-2/3", "w-1/2", "w-3/5"].map((w) => (
          <Skeleton key={w} className={`h-3 ${w} rounded-lg`} />
        ))}
      </div>
    );
  }
  if (answer.error && !answer.state) return <p className="text-sm text-muted">{`Couldn't read the loudness: ${sentence(answer.error)}`}</p>;
  if (answer.state === "pending") {
    return (
      <p className="flex items-center gap-2 text-sm text-muted">
        <Spinner size="sm" color="current" />
        The loudness is being measured
      </p>
    );
  }
  if (answer.state === "failed") return <p className="text-sm text-muted">{`Couldn't measure the sound: ${sentence(answer.error)}`}</p>;
  const { stats, previous, changes } = answer;
  const audio = stats.audio ?? {};
  const since = previous ? `v${previous}` : null;
  return (
    <div className="flex flex-col gap-3">
      <dl className="grid grid-cols-[auto_minmax(0,1fr)] gap-x-4 gap-y-1 text-sm">
        {ROWS.map(([key, label, format, digits, unit]) => (
          <div key={key} className="contents" data-loudness={key}>
            <dt className="text-muted">{label}</dt>
            <Value value={key === "duration" ? stats.duration : audio[key]} delta={changes?.[key]} since={since} format={format} digits={digits} unit={unit} />
          </div>
        ))}
      </dl>
      {stats.audio && <p className="text-sm">{formatWords(stats.audio)}</p>}
      <p className="text-sm text-muted">Measured by ffmpeg (EBU R128)</p>
    </div>
  );
}

// LoudnessCard({slug, n, role, name, derived, onStats}): the card of version n's sound file of `role` named `name`;
// onStats(stats) hears the stats once they are made
export default function LoudnessCard({ slug, n, role, name, derived = 0, onStats }) {
  const of = `${slug}/${n}/${role}/${name}`;
  // the last answer, for the file it is of: {of, answer}
  const [read, setRead] = useState(null);
  const hear = useRef(onStats);
  hear.current = onStats;

  useEffect(() => {
    let live = true;
    let timer;
    async function load() {
      try {
        const answer = await mediaStats(slug, n, role, name);
        if (!live) return;
        setRead({ of, answer });
        if (answer.state === "done") hear.current?.(answer.stats);
        if (answer.state === "pending") timer = setTimeout(load, PENDING_POLL);
      } catch (e) {
        if (!live) return;
        // a refusal stays; a server out of reach is asked again, and what is shown meanwhile stays
        if (e.status >= 400 && e.status < 500) setRead({ of, answer: { error: e.message } });
        else timer = setTimeout(load, PENDING_POLL);
      }
    }
    load();
    return () => {
      live = false;
      clearTimeout(timer);
    };
  }, [of, derived]);

  return (
    <Card className="p-4" aria-label="Loudness">
      <Card.Header>
        <Card.Title className="text-sm font-medium">Loudness</Card.Title>
      </Card.Header>
      <Card.Content className="pt-3">
        <Body answer={read?.of === of ? read.answer : null} />
      </Card.Content>
    </Card>
  );
}
