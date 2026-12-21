// The engine as the media wavesurfer follows (media/Waveform.jsx): an EventTarget with the members of an
// HTMLMediaElement that wavesurfer's player reads (as its own WebAudioPlayer has them). Its time is the engine's
// playhead; setting currentTime seeks the engine; play and pause play and pause it; it sends play, pause, ended,
// seeking, seeked, timeupdate and durationchange as a media element does. `duration` is the shown sound's, set by the
// viewer from its peaks (the engine knows a sound's length only once it is decoded).
export class EnginePlayer extends EventTarget {
  constructor(engine) {
    super();
    this.engine = engine;
    this.paused = true;
    this.ended = false;
    this.seeking = false;
    // what wavesurfer's player reads of a media element; there is no element and no address
    Object.assign(this, { readyState: 4, src: "", currentSrc: "", error: null, volume: 1, muted: false, playbackRate: 1, autoplay: false, controls: false });
    this.durationNow = 0;
    this.off = engine.onTime(() => this.heard());
  }

  send(type) {
    this.dispatchEvent(new Event(type));
  }

  // the engine's news: play or pause when it started or stopped, ended at the sound's end, and the time
  heard() {
    const paused = !this.engine.playing();
    if (paused !== this.paused) {
      this.paused = paused;
      this.ended = paused && this.engine.time() >= this.durationNow - 0.001;
      this.send(paused ? "pause" : "play");
      if (this.ended) this.send("ended");
    }
    this.send("timeupdate");
  }

  get duration() {
    return this.durationNow;
  }

  set duration(seconds) {
    if (seconds === this.durationNow) return;
    this.durationNow = seconds;
    this.send("durationchange");
  }

  get currentTime() {
    return this.engine.time();
  }

  set currentTime(seconds) {
    this.seeking = true;
    this.send("seeking");
    this.engine.seek(Math.min(Math.max(seconds, 0), this.durationNow || seconds));
    this.seeking = false;
    this.send("seeked");
  }

  play() {
    return this.engine.play();
  }

  pause() {
    this.engine.pause();
  }

  dispose() {
    this.off();
  }

  // the rest of a media element's members that wavesurfer calls
  load() {}
  remove() {}
  removeAttribute() {}
  canPlayType() {
    return "";
  }
}
