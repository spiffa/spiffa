import { Button, ScrollShadow, Spinner, Tooltip } from "@heroui/react";
import { gridOf } from "./room.js";

// The listening room (ui-spec.md section 34, Listening room): a table of the mixes across and the situations down (a
// room of candidates: their names, "A"–"D" and "Reference" across one row "Candidates"; a comparison: "A · v3" and
// "B · v4"). Each cell is a button showing the gain level match applies to its file, muted; the playing cell is the
// accent; a cell still decoding shows a Spinner while the current one plays on; an empty cell is a muted "—". On the
// phone the table scrolls sideways.
//
// Room({room, current, gains, loading, onPick, byPeak}): `room` audio/room.js roomOf's, `current` the id of the file
// playing, `gains` a Map of file id → dB, `loading` the id of the file being decoded (null for none), `byPeak` the ids
// matched by their true peak, onPick(file) on a press.

const MINUS = "−";
// "−3.2 dB", "0.0 dB"
const gainWords = (db) => `${db < 0 ? MINUS : ""}${Math.abs(db).toFixed(1)} dB`;

function Cell({ file, label, playing, loading, db, byPeak, onPick }) {
  if (!file) return <span className="block px-3 py-2 text-center text-sm text-muted">—</span>;
  const button = (
    <Button
      size="sm"
      variant={playing ? "primary" : "tertiary"}
      aria-label={`${label}: ${gainWords(db)}`}
      aria-pressed={playing}
      data-room-cell={file.id}
      data-playing={playing || undefined}
      onPress={() => onPick(file)}
      className={`w-full min-w-24 justify-center font-mono tabular-nums max-md:h-11 ${playing ? "bg-accent text-accent-foreground" : "text-muted"}`}
    >
      {loading && <Spinner size="sm" color="current" />}
      {gainWords(db)}
    </Button>
  );
  if (!byPeak) return button;
  return (
    <Tooltip delay={300}>
      {button}
      <Tooltip.Content>Matched by peak: too short for LUFS</Tooltip.Content>
    </Tooltip>
  );
}

export default function Room({ room, current, gains, loading, onPick, byPeak = new Set() }) {
  const { rows, cols, cells } = gridOf(room);
  return (
    <ScrollShadow orientation="horizontal" size={24} className="overflow-x-auto" data-room="">
      <table aria-label="Listening room" className="w-max min-w-full border-separate border-spacing-1 text-sm">
        <thead>
          <tr>
            <td />
            {cols.map((col) => (
              <th key={col} scope="col" className="px-3 pb-1 text-start font-medium whitespace-nowrap">
                {col}
              </th>
            ))}
          </tr>
        </thead>
        <tbody>
          {rows.map((row, r) => (
            <tr key={row}>
              <th scope="row" className="pe-3 text-start font-medium whitespace-nowrap">
                {row}
              </th>
              {cells[r].map((file, c) => (
                <td key={cols[c]}>
                  <Cell
                    file={file}
                    label={`${row}, ${cols[c]}`}
                    playing={file?.id === current}
                    loading={file !== null && file.id === loading}
                    db={file ? (gains.get(file.id) ?? 0) : 0}
                    byPeak={file !== null && byPeak.has(file.id)}
                    onPick={onPick}
                  />
                </td>
              ))}
            </tr>
          ))}
        </tbody>
      </table>
    </ScrollShadow>
  );
}
