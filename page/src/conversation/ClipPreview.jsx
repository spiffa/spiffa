import { useEffect, useRef, useState } from "react";
import { Button, toast } from "@heroui/react";
import { Play, Stop } from "@gravity-ui/icons";
import { sentence } from "../api.js";

// A sound note's range played in Conversation (ui-spec.md section 34, Conversation for sound threads): ▶
// "Play 2.5 s" plays the file at `url` from `start` to `end` seconds with a plain <audio preload="none">, which fetches
// nothing before the press, and stops at `end`, checked each frame; pressed while it plays, it stops.

// a length in seconds as the button says it: "2.5", "1", "0.4"
const secondsWords = (s) => String(Math.round(s * 10) / 10 || Math.round(s * 1000) / 1000);

export default function ClipPreview({ url, start, end }) {
  const audio = useRef(null);
  const frame = useRef(0);
  const [playing, setPlaying] = useState(false);
  useEffect(() => () => cancelAnimationFrame(frame.current), []);

  const stop = () => {
    cancelAnimationFrame(frame.current);
    audio.current?.pause();
    setPlaying(false);
  };
  const play = async () => {
    const a = audio.current;
    if (playing) return stop();
    a.currentTime = start;
    setPlaying(true);
    try {
      await a.play();
    } catch (e) {
      setPlaying(false);
      if (e.name !== "AbortError")
        toast.danger("Couldn't play the range", {
          description: sentence(e.message),
          timeout: 10000,
        });
      return;
    }
    const watch = () => {
      if (a.paused || a.ended || a.currentTime >= end) stop();
      else frame.current = requestAnimationFrame(watch);
    };
    frame.current = requestAnimationFrame(watch);
  };

  return (
    <span data-clip-preview="" className="inline-flex">
      <Button size="sm" variant="secondary" onPress={play}>
        {playing ? <Stop aria-hidden /> : <Play aria-hidden />}
        {playing ? "Stop" : `Play ${secondsWords(end - start)} s`}
      </Button>
      <audio ref={audio} preload="none" src={url} onEnded={stop} hidden />
    </span>
  );
}
