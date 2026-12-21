import { useCallback, useSyncExternalStore } from "react";
import { Spinner } from "@heroui/react";
import { FileQuestion } from "@gravity-ui/icons";
import { fmt } from "./api.js";
import { StateBody, StateCard } from "./StateCard.jsx";

export { StateCard };

// Whether the media query matches now, drawn again when that changes
export function useMedia(query) {
  const subscribe = useCallback(
    (onChange) => {
      const m = matchMedia(query);
      m.addEventListener("change", onChange);
      return () => m.removeEventListener("change", onChange);
    },
    [query],
  );
  return useSyncExternalStore(subscribe, () => matchMedia(query).matches);
}

// "This model file was purged": a missing file's card's title, which a panel's state gives too (docs/automation.md)
export const missingWords = (what, reason) => `This ${what} was ${reason}`;

// A file Spiffa has no bytes of (ui-spec.md section 21): "This <what> was <reason>", where `what` is what the viewer
// calls the file ("model file", "scene file", "file"), and its notes kept; a StateCard, or `inCard` the body of the
// file's card.
export function MissingFile({ what, reason, inCard = false }) {
  const Shell = inCard ? StateBody : StateCard;
  return <Shell icon={FileQuestion} title={missingWords(what, reason)} titleAs={inCard ? "p" : "h2"} description="Its notes are kept: see Conversation." />;
}

// An Alert's buttons: at its right, or under its text on a narrow screen (past the indicator's 40 px).
// The Alert takes `flex-wrap` and its content `basis-0`, so the text never squeezes into a column beside them.
export function AlertActions({ children }) {
  return <div className="flex shrink-0 basis-full flex-wrap gap-2 ps-10 sm:basis-auto sm:ps-0">{children}</div>;
}

// A Button's children while it waits: HeroUI's spinner in place of its icon, as the Button docs' loading state
export const pending = (label, icon = null) =>
  function Pending({ isPending }) {
    return (
      <>
        {isPending ? <Spinner color="current" size="sm" /> : icon}
        {label}
      </>
    );
  };

// The control that had focus went away with a re-render: focus `find()` instead, once the page has settled.
// Only while focus is lost, so a click elsewhere in the meantime wins.
export function refocus(find) {
  const until = performance.now() + 600;
  const retry = () => {
    if (document.activeElement === document.body) find()?.focus();
    if (performance.now() < until) requestAnimationFrame(retry);
  };
  requestAnimationFrame(retry);
}

// Scrolls the element `find()` gives to the top of the screen once it is drawn, as after a tab switch, waiting for it
// for up to `wait` ms.
export function reveal(find, wait = 600) {
  const until = performance.now() + wait;
  const step = () => {
    const el = find();
    if (el) el.scrollIntoView({ block: "start" });
    else if (performance.now() < until) requestAnimationFrame(step);
  };
  requestAnimationFrame(step);
}

// A tab's plain muted count; one still loading (undefined) holds its place, so the tab keeps its width
export const Count = ({ n }) => (
  <span className={`text-xs text-muted tabular-nums${n === undefined ? " invisible" : ""}`} aria-hidden={n === undefined || undefined}>
    {n === undefined ? "—" : fmt(n)}
  </span>
);
