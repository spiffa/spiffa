import { useEffect, useState } from "react";
import { Card, Disclosure, Skeleton, Spinner } from "@heroui/react";
import { bytes, fmt, PENDING_POLL, sentence, versionStats } from "../api.js";

// Stats (ui-spec.md section 18): the shown file's totals, each with its change since the version before, the meshes
// changed, added and removed there by node, and "Stats are being made" while the server makes them (derive's
// model-stats). The version holds no stats, so it does not change when they are made, and Asset.jsx keeps an unchanged
// version's object: they are read again when `derived` grows (Asset.jsx counts its live refreshes after a
// derivative.done or .failed event of the asset, or a resync), when `version` is a new object, and every PENDING_POLL
// while they, or the change since, are being made. The model file's stats are measured against the version's budget
// (source.budget: {triangles?, size?: {axis, metres}}) where it has one, and so is its first level's. With an LOD level (ui-spec.md section 18,
// Stats), they are that level's, "Stats · Far", with its materials, and the change since the newest earlier version
// with that level ("since v1 Far"), or "No Far in v1" when the version before has none.

// the totals shown, from stats.mjs's totals, with how each is written
const ROWS = [
  ["triangles", "Triangles", fmt],
  ["vertices", "Vertices", fmt],
  ["primitives", "Primitives", fmt],
  ["meshes", "Meshes", fmt],
  ["textures", "Textures", fmt],
  ["gpuBytes", "GPU size", bytes],
];
// a level's rows: the same, with its materials before its textures
const LEVEL_ROWS = [...ROWS.slice(0, 4), ["materials", "Materials", fmt], ...ROWS.slice(4)];
// the meshes' lines, from the change's lists of node paths
const MESH_LINES = [
  ["changed", "Changed meshes"],
  ["added", "Added meshes"],
  ["removed", "Removed meshes"],
];

// whether the stats, or the change since the version before, are still being made: the change waits for that
// version's stats, unless those failed or that version has no level of theirs (`read(n)` reads version n's)
async function making(answer, read) {
  if (answer.state === "pending") return true;
  if (answer.state !== "done" || !answer.previous || answer.delta || answer.previousMissing) return false;
  const before = await read(answer.previous).catch(() => ({ state: "pending" }));
  return before.state !== "failed";
}

// a total, with its change since `since` (the version before, "v12", or its level, "v12 Far") when there is one:
// "5,719 (−312 since v12)", and an unchanged one muted, "1,024 (no change since v12)"; no colour judges a change
function Total({ value, change, since, format }) {
  if (!since || change === undefined) return <dd className="tabular-nums">{format(value)}</dd>;
  if (!change) return <dd className="text-muted tabular-nums">{`${format(value)} (no change since ${since})`}</dd>;
  const sign = change > 0 ? "+" : "−";
  return <dd className="tabular-nums">{`${format(value)} (${sign}${format(Math.abs(change))} since ${since})`}</dd>;
}

// the budget's lines for stats: "Triangles 5,719 of 6,000" and "Size 182 cm along Y, target 180 cm" (the model's
// bounds along the axis, glTF's), each where the budget has it
const AXES = ["x", "y", "z"];
const cm = (metres) => fmt(Math.round(metres * 100));
function budgetLines(budget, stats) {
  const lines = [];
  if (Number.isFinite(budget?.triangles)) lines.push(`Triangles ${fmt(stats.totals.triangles ?? 0)} of ${fmt(budget.triangles)}`);
  const { axis, metres } = budget?.size ?? {};
  const a = typeof axis === "string" ? AXES.indexOf(axis.toLowerCase()) : -1;
  if (a >= 0 && Number.isFinite(metres) && stats.bounds) {
    lines.push(`Size ${cm(stats.bounds.max[a] - stats.bounds.min[a])} cm along ${AXES[a].toUpperCase()}, target ${cm(metres)} cm`);
  }
  return lines;
}

function Body({ answer, error, budget, level }) {
  if (error) return <p className="text-sm text-muted">{`Couldn't read the stats: ${sentence(error)}`}</p>;
  if (!answer) {
    return (
      <div className="flex flex-col gap-2" aria-hidden>
        {["w-2/3", "w-1/2", "w-3/5"].map((w) => (
          <Skeleton key={w} className={`h-3 ${w} rounded-lg`} />
        ))}
      </div>
    );
  }
  if (answer.state === "pending") {
    return (
      <p className="flex items-center gap-2 text-sm text-muted">
        <Spinner size="sm" color="current" />
        Stats are being made
      </p>
    );
  }
  if (answer.state === "failed") return <p className="text-sm text-muted">{`Couldn't make the stats: ${sentence(answer.error)}`}</p>;
  const { totals } = answer.stats;
  const { previous, delta, previousMissing } = answer;
  const budgeted = budgetLines(budget, answer.stats);
  const since = previous ? `v${previous}${level ? ` ${level.name}` : ""}` : null;
  return (
    <div className="flex flex-col gap-3">
      <dl className="grid grid-cols-[auto_minmax(0,1fr)] gap-x-4 gap-y-1 text-sm">
        {(level ? LEVEL_ROWS : ROWS).map(([key, label, format]) => (
          <div key={key} className="contents">
            <dt className="text-muted">{label}</dt>
            <Total value={totals[key] ?? 0} change={delta?.totals[key]} since={since} format={format} />
          </div>
        ))}
      </dl>
      {level && previousMissing && <p className="text-sm text-muted">{`No ${level.name} in v${previous}`}</p>}
      {budgeted.length > 0 && (
        <div className="flex flex-col gap-1 text-sm tabular-nums">
          {budgeted.map((line) => (
            <p key={line}>{line}</p>
          ))}
        </div>
      )}
      {delta &&
        MESH_LINES.filter(([key]) => delta[key].length > 0).map(([key, label]) => (
          <p key={key} className="text-sm wrap-anywhere">
            {`${label}: ${delta[key].map((path) => path.split("/").at(-1)).join(", ")}`}
          </p>
        ))}
    </div>
  );
}

// `level`, when given, is the LOD level shown ({key, name}), whose stats are shown; `reason`, when given, says why
// there are no stats to show (a lineup's "One model at a time"), and none are read
export default function StatsPanel({ slug, version, role, level = null, derived = 0, reason = null }) {
  // the last answer, for the file or level it is of: {of, answer} or {of, error}
  const [read, setRead] = useState(null);
  const key = level?.key ?? null;
  const of = `${slug}/${version.number}/${role}/${key}`;

  useEffect(() => {
    if (reason) return undefined;
    let live = true;
    let timer;
    const readStats = (n) => versionStats(slug, n, role, key);
    async function load() {
      try {
        const answer = await readStats(version.number);
        if (!live) return;
        setRead({ of, answer });
        if ((await making(answer, readStats)) && live) timer = setTimeout(load, PENDING_POLL);
      } catch (e) {
        if (!live) return;
        // a refusal stays; a server out of reach is asked again, and what is shown meanwhile stays
        if (e.status >= 400 && e.status < 500) setRead({ of, error: e.message });
        else timer = setTimeout(load, PENDING_POLL);
      }
    }
    load();
    return () => {
      live = false;
      clearTimeout(timer);
    };
  }, [slug, version, role, key, of, derived, reason]);

  const shown = read?.of === of ? read : {};
  return (
    <Card className="p-4">
      <Disclosure defaultExpanded>
        <Disclosure.Heading>
          <Disclosure.Trigger className="flex w-full items-center justify-between gap-2 text-start text-sm font-medium">
            {level ? `Stats · ${level.name}` : "Stats"}
            <Disclosure.Indicator />
          </Disclosure.Trigger>
        </Disclosure.Heading>
        <Disclosure.Content>
          <Disclosure.Body className="pt-3">
            {reason ? <p className="text-sm text-muted">{reason}</p> : <Body answer={shown.answer} error={shown.error} budget={role === "model" && (level?.key ?? "model") === "model" ? version.source?.budget : null} level={level} />}
          </Disclosure.Body>
        </Disclosure.Content>
      </Disclosure>
    </Card>
  );
}
