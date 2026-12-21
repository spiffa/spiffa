import { Button, Card, Chip, Spinner } from "@heroui/react";
import { pointWords, valueWords } from "./readout.js";

// the swatch's colour: the value as 8 bits a channel, grey as grey; alpha is in the words
function swatchOf({ channels, values, depth }) {
  const eight = values.map((v) => (depth === 16 ? Math.round(v / 257) : v));
  const [r, g, b] = channels <= 2 ? [eight[0], eight[0], eight[0]] : eight;
  return `rgb(${r} ${g} ${b})`;
}

// The readout card (ui-spec.md section 29, Readout) while Read colour is on: `reading` is the pixel last pointed at or
// tapped, {point: [px, py]} while its exact value is read, with `value` (readout.js readPixel) once it is, or `error`
// when it could not be read yet, with Retry (onRetry); null before any.
export default function Readout({ reading, onRetry }) {
  const [px, py] = reading?.point ?? [];
  const { value, error } = reading ?? {};
  return (
    <Card role="region" aria-label="Colour readout" className="gap-3">
      <div aria-live="polite" className="flex flex-col gap-3">
        {!reading && <p className="text-sm text-muted">Point at the picture or tap it to read a pixel's exact value.</p>}
        {reading && <p className="font-mono text-code tabular-nums">{pointWords({ px, py })}</p>}
        {reading && !value && !error && (
          <p className="flex items-center gap-2 text-sm text-muted">
            <Spinner size="sm" color="current" />
            Reading the exact value
          </p>
        )}
        {error && (
          <div className="flex flex-wrap items-center gap-3">
            <p className="text-sm text-muted">Couldn't read the value yet</p>
            <Button size="sm" variant="secondary" onPress={onRetry}>
              Retry
            </Button>
          </div>
        )}
        {value && (
          <div className="flex items-start gap-3">
            <span className="size-6 shrink-0 rounded-md border border-separator" style={{ background: swatchOf(value) }} aria-hidden />
            <div className="flex min-w-0 flex-col gap-1">
              <p className="font-mono text-code tabular-nums">{valueWords(value)}</p>
              {value.hex && <p className="font-mono text-code text-muted">{value.hex}</p>}
              {(value.depth === 16 || value.channels <= 2) && (
                <div className="flex flex-wrap gap-2">
                  {value.channels <= 2 && <Chip size="sm">Grey</Chip>}
                  {value.depth === 16 && <Chip size="sm">16-bit</Chip>}
                </div>
              )}
            </div>
          </div>
        )}
      </div>
    </Card>
  );
}
