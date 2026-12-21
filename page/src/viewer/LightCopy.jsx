import { useEffect, useState } from "react";
import { Button, Chip, Spinner } from "@heroui/react";
import { TriangleExclamation } from "@gravity-ui/icons";
import { api, PENDING_POLL, sentence } from "../api.js";
import { StateCard } from "../ui.jsx";
import { sizeWords } from "./sizes.js";
import { COPY_WORDS, fileToLoad, isPicture } from "./light-copy.js";

// A model panel's light copy (ui-spec.md section 18, "Light copy"; light-copy.js): which of its file's bytes it loads,
// the version read again while the copy is made, and the cards and the chip that offer Load original.

// useLightCopy({source, base, local, copy, fileOf}) → the file a panel of `source` shows of its version `base` (as the
// slot read it; null while it reads it) and what it loads: {current (the version, as polled while its copy is made),
// file (fileOf(current), null for none), picture (the file is a picture Spiffa has: light-copy.js isPicture), load
// (light-copy.js fileToLoad's, null for a picture or none: a missing file's says so), loadOf(file) (the same for
// another file of the version), loadOriginal() (Load original)}. `local` is useLocal's, `copy` the address's copy=1.
// While the copy is made the version is read again every PENDING_POLL besides the live updates, so the copy loads once
// it is done.
export function useLightCopy({ source, base, local, copy, fileOf }) {
  const [polled, setPolled] = useState(null);
  const [originalOf, setOriginalOf] = useState(null);
  const current = base && polled?.of === base ? polled.version : base;
  const file = current && fileOf(current);
  const picture = isPicture(file);
  const loadOf = (f) => fileToLoad(f, local, { copy, original: originalOf === f.hash });
  const load = file && !picture ? loadOf(file) : null;

  const pending = load?.state === "copy-pending";
  useEffect(() => {
    if (!pending || !base) return undefined;
    let live = true;
    const timer = setInterval(() => {
      api("GET", `/api/assets/${source.asset}/-/versions/${source.version}`).then(
        (v) => live && setPolled({ of: base, version: v }),
        () => {},
      );
    }, PENDING_POLL);
    return () => {
      live = false;
      clearInterval(timer);
    };
  }, [pending, base, source.asset, source.version]);

  return { current, file, picture, load, loadOf, loadOriginal: () => setOriginalOf(file.hash) };
}

// the StateCard's spinner while the light copy is made
const Making = ({ className }) => <Spinner size="sm" color="current" className={className} />;

// the light copy in the canvas's place while it is made (`load.state` copy-pending) or after it failed (copy-failed),
// with Load original, the only way the original loads remotely
// the copy card's titles, which a panel's state gives too (docs/automation.md)
export const COPY_MAKING = "The light copy is being made";
export const COPY_FAILED = "Couldn't make a light copy";

export function CopyCard({ load, onOriginal }) {
  const failed = load.state === "copy-failed";
  return (
    <StateCard
      icon={failed ? TriangleExclamation : Making}
      tone={failed ? "danger" : "default"}
      title={failed ? COPY_FAILED : COPY_MAKING}
      description={failed ? sentence(load.error || "The copy failed") : "The model loads here by itself once it is made."}
    >
      <Button size="sm" variant="secondary" onPress={onOriginal}>
        {`Load original (${sizeWords(load.originalSize)})`}
      </Button>
    </StateCard>
  );
}

// the chip of a panel that shows its light copy, at its foot, with Load original
export function CopyChip({ load, onOriginal }) {
  return (
    <div className="absolute bottom-2 left-2 z-10 flex flex-wrap items-center gap-2">
      <Chip size="sm">{COPY_WORDS}</Chip>
      <Button size="sm" variant="tertiary" onPress={onOriginal}>
        {`Load original (${sizeWords(load.originalSize)})`}
      </Button>
    </div>
  );
}
