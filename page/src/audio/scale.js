// The frequency scale of a sound's spectrogram (ui-spec.md section 34), the same as Go's internal/media
// scale.go: pure log, a scale h rows high from `low` Hz at its bottom edge to `high` Hz at its top edge puts hz at
// y = h·(1 − ln(hz/low)/ln(high/low)) from the top. tests/audio-scale.test.mjs pins both to Go's on
// internal/media/testdata/hzscale.json.

// the scale's bottom edge, and its top edge unless the sound's Nyquist frequency is lower
export const LOW_HZ = 20;
const HIGH_HZ = 20000;

// the frequencies the Hz axis names (section 34, Place)
export const AXIS_HZ = [50, 100, 200, 500, 1000, 2000, 5000, 10000];

// where hz lies on a scale h rows high from low to high Hz, in rows from the top edge
export const hzToY = (hz, h, { low, high }) => h * (1 - Math.log(hz / low) / Math.log(high / low));

// the frequency y rows from the top edge of a scale h rows high from low to high Hz (hzToY's inverse)
export const yToHz = (y, h, { low, high }) => low * Math.exp((1 - y / h) * Math.log(high / low));

// the scale of a sound of `sampleRate` Hz, as the server draws its tiles: {low, high}, high its Nyquist frequency when
// that is under 20 kHz
export const scaleOf = (sampleRate) => ({ low: LOW_HZ, high: Math.min(HIGH_HZ, sampleRate / 2) });

// an axis label: "50", "500", "1k", "10k"
export const hzLabel = (hz) => (hz >= 1000 ? `${hz / 1000}k` : String(hz));
