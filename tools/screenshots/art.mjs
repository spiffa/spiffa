// The demo's pictures, video and sound, all drawn here: a dusk sea with the lighthouse (the key art, the title loop's
// frames), a palette card, an app icon, and a foghorn made with ffmpeg. SVG drawn into PNG by sharp (derive's pinned
// copy), video and sound by ffmpeg.
import { mkdirSync, rmSync, writeFileSync } from "node:fs";
import { join } from "node:path";
import { run, sharp } from "../../page/tests/harness.mjs";

const W = 1600;
const H = 900;
const HORIZON = 560;
// the moon's x at night, to the right of the lighthouse, clear of the title
const MOON = 1460;

// a little repeatable noise
function random(seed) {
  let s = seed >>> 0;
  return () => {
    s = (s * 1664525 + 1013904223) >>> 0;
    return s / 2 ** 32;
  };
}

const STARS = (() => {
  const rnd = random(42);
  return Array.from({ length: 90 }, () => ({ x: rnd() * W, y: rnd() * 330, r: 0.8 + rnd() * 1.6, a: 0.35 + rnd() * 0.6, phase: rnd() * Math.PI * 2 }));
})();

// The lighthouse on its rock, its foot at (x, y), `s` times its size in the key art. `lit` lights its windows.
function lighthouse(x, y, s, { lit = false, beam = null, t = 0 } = {}) {
  const bands = 6;
  const height = 340 * s;
  const bottom = 46 * s;
  const top = 31 * s;
  const at = (k) => y - (height * k) / bands;
  const half = (k) => bottom + ((top - bottom) * k) / bands;
  let tower = "";
  for (let k = 0; k < bands; k++) {
    const [y0, y1, h0, h1] = [at(k), at(k + 1), half(k), half(k + 1)];
    tower += `<path d="M${x - h0},${y0} L${x + h0},${y0} L${x + h1},${y1} L${x - h1},${y1} Z" fill="${k % 2 ? "#c4513d" : "#f1ece2"}"/>`;
  }
  // the shaded side, a strip down the right
  tower += `<path d="M${x + bottom * 0.35},${y} L${x + bottom},${y} L${x + top},${at(bands)} L${x + top * 0.35},${at(bands)} Z" fill="#1b1630" opacity="0.28"/>`;
  const deck = at(bands);
  const lampY = deck - 48 * s;
  const lamp = { x, y: lampY + 24 * s };
  const window = (wy) => `<rect x="${x - 6 * s}" y="${wy}" width="${12 * s}" height="${20 * s}" rx="${3 * s}" fill="${lit ? "#ffd98a" : "#2c3a56"}"/>`;
  const glow = lit ? `<circle cx="${x}" cy="${at(2.6)}" r="${40 * s}" fill="url(#lampglow)" opacity="0.35"/>` : "";
  let rail = "";
  for (let i = 0; i <= 8; i++) rail += `<rect x="${x - 50 * s + i * 12.5 * s - 1.2 * s}" y="${deck - 18 * s}" width="${2.4 * s}" height="${18 * s}" fill="#2a2e39"/>`;
  return {
    lamp,
    svg: `
    ${beam === null ? "" : beamSvg(lamp, beam, s, t)}
    <circle cx="${lamp.x}" cy="${lamp.y}" r="${150 * s}" fill="url(#lampglow)"/>
    ${tower}
    <rect x="${x - 9 * s}" y="${y - 30 * s}" width="${18 * s}" height="${30 * s}" rx="${8 * s}" fill="#2c3a56"/>
    ${glow}${window(at(1.6))}${window(at(3.1))}${window(at(4.5))}
    <path d="M${x - 56 * s},${deck} L${x + 56 * s},${deck} L${x + top},${deck + 14 * s} L${x - top},${deck + 14 * s} Z" fill="#2a2e39"/>
    ${rail}<rect x="${x - 52 * s}" y="${deck - 20 * s}" width="${104 * s}" height="${4 * s}" rx="${2 * s}" fill="#2a2e39"/>
    <rect x="${x - 25 * s}" y="${lampY}" width="${50 * s}" height="${48 * s}" fill="#ffe3a6"/>
    <rect x="${x - 25 * s}" y="${lampY}" width="${50 * s}" height="${48 * s}" fill="none" stroke="#2a2e39" stroke-width="${3 * s}"/>
    <path d="M${x - 8 * s},${lampY} L${x - 8 * s},${deck} M${x + 8 * s},${lampY} L${x + 8 * s},${deck}" stroke="#2a2e39" stroke-width="${2.5 * s}"/>
    <path d="M${x - 33 * s},${lampY} L${x + 33 * s},${lampY} L${x},${lampY - 40 * s} Z" fill="#c4513d"/>
    <circle cx="${x}" cy="${lampY - 46 * s}" r="${5 * s}" fill="#2a2e39"/>`,
  };
}

// the beam from the lamp, turned `angle` radians from pointing left, a wedge that fades with distance
function beamSvg(lamp, angle, s, t) {
  const length = 1500 * s;
  const spread = 0.075 + 0.02 * Math.sin(t * 3);
  const dir = Math.PI + angle;
  const p = (a) => [lamp.x + Math.cos(a) * length, lamp.y + Math.sin(a) * length];
  const [ax, ay] = p(dir - spread);
  const [bx, by] = p(dir + spread);
  const [gx, gy] = p(dir);
  return `<linearGradient id="beam${Math.round(angle * 1000)}" gradientUnits="userSpaceOnUse" x1="${lamp.x}" y1="${lamp.y}" x2="${gx}" y2="${gy}">
      <stop offset="0" stop-color="#fff0c4" stop-opacity="0.85"/><stop offset="0.45" stop-color="#ffd98a" stop-opacity="0.25"/><stop offset="1" stop-color="#ffd98a" stop-opacity="0"/>
    </linearGradient>
    <path d="M${lamp.x},${lamp.y} L${ax},${ay} L${bx},${by} Z" fill="url(#beam${Math.round(angle * 1000)})"/>`;
}

function defs() {
  return `<defs>
    <linearGradient id="sky" x1="0" y1="0" x2="0" y2="1">
      <stop offset="0" stop-color="#101a36"/><stop offset="0.45" stop-color="#3a2f5e"/><stop offset="0.75" stop-color="#9a4f6b"/><stop offset="0.93" stop-color="#ea8a5a"/><stop offset="1" stop-color="#f7bb73"/>
    </linearGradient>
    <linearGradient id="nightsky" x1="0" y1="0" x2="0" y2="1">
      <stop offset="0" stop-color="#070b1c"/><stop offset="0.6" stop-color="#121a3a"/><stop offset="0.9" stop-color="#26305c"/><stop offset="1" stop-color="#3a3f6e"/>
    </linearGradient>
    <radialGradient id="moonglow"><stop offset="0" stop-color="#dfe6ff" stop-opacity="0.35"/><stop offset="1" stop-color="#dfe6ff" stop-opacity="0"/></radialGradient>
    <linearGradient id="sea" x1="0" y1="0" x2="0" y2="1">
      <stop offset="0" stop-color="#3b3d6b"/><stop offset="0.35" stop-color="#243159"/><stop offset="1" stop-color="#0e1730"/>
    </linearGradient>
    <radialGradient id="sunglow"><stop offset="0" stop-color="#ffd59a" stop-opacity="0.7"/><stop offset="1" stop-color="#ffd59a" stop-opacity="0"/></radialGradient>
    <radialGradient id="lampglow"><stop offset="0" stop-color="#ffe7a8" stop-opacity="0.9"/><stop offset="0.25" stop-color="#ffd98a" stop-opacity="0.35"/><stop offset="1" stop-color="#ffd98a" stop-opacity="0"/></radialGradient>
  </defs>`;
}

// A boat with a sail at (x, y), `s` its size.
const boat = (x, y, s) => `<g transform="translate(${x} ${y}) scale(${s})">
    <path d="M-34,0 L34,0 L24,12 L-26,12 Z" fill="#1d1a2e"/>
    <path d="M0,-2 L0,-62" stroke="#1d1a2e" stroke-width="3"/>
    <path d="M3,-60 L3,-6 L36,-8 Z" fill="#e9dccb"/>
    <path d="M-3,-50 L-3,-8 L-26,-8 Z" fill="#cdbfb0"/>
  </g>`;

// The key art (version n) or a frame of the title loop at time t: the dusk sea, the sun going down behind the far
// cliffs, the lighthouse on its rock with its beam. v1's boat is near and large; from v2 it is small, far out; from v3
// the windows are lit. The title loop's frames are the same sea later, at night: a moon for the sun, the windows lit,
// and the game's name over the sky, so its thumbnail is not the key art's.
export function seaSvg({ n = 2, t = null, night = false } = {}) {
  const twinkle = (st) => (t === null ? st.a : st.a * (0.65 + 0.35 * Math.sin(st.phase + t * 4)));
  const stars = STARS.map((st) => `<circle cx="${st.x.toFixed(1)}" cy="${st.y.toFixed(1)}" r="${st.r.toFixed(2)}" fill="#fff6e0" opacity="${twinkle(st).toFixed(2)}"/>`).join("");
  const shimmer = t === null ? 0 : t;
  // the sun's (or the moon's) path on the water
  const glint = night ? "#cfd8f0" : "#ffc98a";
  let glints = "";
  for (let i = 0; i < 8; i++) {
    const w = (night ? 90 - i * 8 : 160 - i * 17) + 10 * Math.sin(shimmer * 2.5 + i * 1.3);
    glints += `<rect x="${((night ? MOON : 420) - w / 2 + 6 * Math.sin(i * 2.1)).toFixed(1)}" y="${HORIZON + 8 + i * 21}" width="${w.toFixed(1)}" height="${(4 + i * 0.5).toFixed(1)}" rx="2.5" fill="${glint}" opacity="${((night ? 0.4 : 0.75) - i * (night ? 0.045 : 0.085)).toFixed(2)}"/>`;
  }
  let waves = "";
  const rnd = random(7);
  for (let i = 0; i < 26; i++) {
    const y = HORIZON + 30 + rnd() * 320;
    const x = rnd() * W + (t === null ? 0 : Math.sin(t + i) * 12);
    const w = 40 + rnd() * 120;
    waves += `<rect x="${x.toFixed(1)}" y="${y.toFixed(1)}" width="${w.toFixed(1)}" height="2.5" rx="1.2" fill="#9fb4e6" opacity="0.16"/>`;
  }
  const angle = t === null ? -0.18 : -0.18 + Math.sin(t * (Math.PI * 2 / 3)) * 0.55;
  const house = lighthouse(1140, 642, 1, { lit: night || n >= 3, beam: angle, t: t ?? 0 });
  const birds = [
    [690, 210, 1],
    [730, 190, 0.8],
    [760, 228, 0.7],
  ]
    .map(([x, y, s]) => `<path d="M${x - 14 * s},${y} q${7 * s},${-8 * s} ${14 * s},0 q${7 * s},${-8 * s} ${14 * s},0" fill="none" stroke="#24203a" stroke-width="${2.6 * s}" stroke-linecap="round"/>`)
    .join("");
  return `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 ${W} ${H}" width="${W}" height="${H}">
  ${defs()}
  <rect width="${W}" height="${HORIZON}" fill="url(#${night ? "nightsky" : "sky"})"/>
  ${stars}
  ${
    night
      ? `<circle cx="${MOON}" cy="120" r="150" fill="url(#moonglow)"/><circle cx="${MOON}" cy="120" r="40" fill="#f3ecd8"/><circle cx="${MOON + 18}" cy="111" r="36" fill="#0b1126"/>`
      : `<circle cx="420" cy="${HORIZON - 6}" r="260" fill="url(#sunglow)"/><circle cx="420" cy="${HORIZON - 4}" r="74" fill="#ffd9a0"/>`
  }
  <path d="M0,${HORIZON} L0,430 L60,410 L120,440 L190,402 L260,452 L330,470 L380,${HORIZON} Z" fill="#4a3561"/>
  <path d="M0,${HORIZON} L0,470 L80,455 L150,482 L230,474 L300,${HORIZON} Z" fill="#33284d"/>
  <path d="M1460,${HORIZON} L1500,506 L1560,488 L1600,500 L1600,${HORIZON} Z" fill="#46345e"/>
  <rect y="${HORIZON}" width="${W}" height="${H - HORIZON}" fill="url(#sea)"/>
  ${glints}${waves}
  ${house.svg}
  <path d="M960,660 C990,620 1040,602 1090,604 L1190,600 C1250,604 1300,630 1330,668 L1360,700 C1300,712 1040,714 940,700 Z" fill="#2b2440"/>
  <path d="M1010,630 C1060,606 1120,598 1180,600 C1240,602 1280,616 1300,640 C1230,628 1080,628 1010,630 Z" fill="#4c6a49"/>
  <path d="M1050,700 C1100,690 1240,690 1330,698 L1360,700 C1300,712 1040,714 940,700 Z" fill="#1b1730" opacity="0.6"/>
  ${n >= 2 ? boat(610, 600, 0.55) : boat(760, 742, 1.45)}
  ${night ? titleCard() : birds}
</svg>`;
}

// the title screen's lettering: the game's name and the prompt under it, over the night sky
const titleCard = () => `
  <text x="560" y="230" text-anchor="middle" font-family="DejaVu Serif, serif" font-size="112" font-weight="700" letter-spacing="20" fill="#ffe3a6">LANTERN</text>
  <text x="560" y="292" text-anchor="middle" font-family="Ubuntu Sans, DejaVu Sans, sans-serif" font-size="28" letter-spacing="6" fill="#cfd8f0" opacity="0.85">PRESS ANY KEY</text>`;

// the palette card: the lighthouse's colours, each a swatch with its name and hex
export function paletteSvg() {
  const swatches = [
    ["Lamp", "#FFD98A"],
    ["Harbour red", "#C4513D"],
    ["Tower white", "#F1ECE2"],
    ["Deep navy", "#2C3A56"],
    ["Evening sea", "#4B8FB3"],
    ["Moss", "#7EA65A"],
  ];
  const w = 220;
  const gap = 28;
  const x0 = (W - swatches.length * w - (swatches.length - 1) * gap) / 2;
  const cards = swatches
    .map(([name, hex], i) => {
      const x = x0 + i * (w + gap);
      return `<rect x="${x}" y="150" width="${w}" height="470" rx="28" fill="${hex}" stroke="#00000014" stroke-width="2"/>
      <text x="${x + 6}" y="680" font-family="Ubuntu Sans, DejaVu Sans, sans-serif" font-size="30" font-weight="600" fill="#2a2733">${name}</text>
      <text x="${x + 6}" y="722" font-family="Ubuntu Sans Mono, DejaVu Sans Mono, monospace" font-size="26" fill="#6d6878">${hex}</text>`;
    })
    .join("");
  return `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 ${W} ${H}" width="${W}" height="${H}">
  <rect width="${W}" height="${H}" fill="#f7f3ec"/>
  <text x="${x0 + 6}" y="104" font-family="Ubuntu Sans, DejaVu Sans, sans-serif" font-size="40" font-weight="700" fill="#2a2733">Lantern · harbour palette</text>
  ${cards}
</svg>`;
}

// the app icon: the lighthouse on a dusk tile
export function iconSvg() {
  const S = 1024;
  const house = lighthouse(560, 806, 1.3, { lit: true, beam: -0.32 });
  return `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 ${S} ${S}" width="${S}" height="${S}">
  ${defs()}
  <clipPath id="tile"><rect width="${S}" height="${S}" rx="228"/></clipPath>
  <g clip-path="url(#tile)">
    <rect width="${S}" height="${S}" fill="url(#sky)"/>
    <circle cx="250" cy="770" r="230" fill="url(#sunglow)"/>
    <circle cx="250" cy="772" r="80" fill="#ffd9a0"/>
    <rect y="770" width="${S}" height="${S - 770}" fill="url(#sea)"/>
    ${house.svg}
    <path d="M360,850 C400,808 470,790 560,790 C650,790 720,808 760,850 L800,880 C700,896 430,896 320,880 Z" fill="#2b2440"/>
    <path d="M410,818 C470,798 520,794 570,794 C630,795 680,802 712,818 C640,810 480,810 410,818 Z" fill="#4c6a49"/>
    <rect x="${S * 0.62}" y="914" width="120" height="4" rx="2" fill="#9fb4e6" opacity="0.2"/>
    <rect x="${S * 0.12}" y="944" width="160" height="4" rx="2" fill="#9fb4e6" opacity="0.2"/>
  </g>
</svg>`;
}

// an SVG as a PNG `width` pixels wide
export const png = (svg, width) => sharp(Buffer.from(svg)).resize({ width }).png().toBuffer();

// the title loop: 3 s of the night sea at 24 fps, the beam sweeping under the title, as an H.264 MP4 at `out`
export async function titleLoop(out, scratch) {
  const frames = join(scratch, "frames");
  mkdirSync(frames, { recursive: true });
  for (let i = 0; i < 72; i++) {
    writeFileSync(join(frames, `f${String(i).padStart(3, "0")}.png`), await png(seaSvg({ n: 2, t: i / 24, night: true }), 1280));
  }
  run("ffmpeg", ["-y", "-loglevel", "error", "-framerate", "24", "-i", join(frames, "f%03d.png"), "-c:v", "libx264", "-pix_fmt", "yuv420p", "-crf", "20", "-movflags", "+faststart", out]);
  rmSync(frames, { recursive: true, force: true });
}

// the foghorn: two low tones a fifth apart with a slow swell, over a quiet sea; v2 lower and longer
export function foghorn(out, n) {
  const [f, d] = n >= 2 ? [87, 5] : [98, 4];
  const tone = `sine=f=${f}:d=${d}`;
  const fifth = `sine=f=${(f * 1.5).toFixed(1)}:d=${d}`;
  const octave = `sine=f=${f * 2}:d=${d}`;
  const sea = `anoisesrc=c=brown:d=${d}:a=0.08:seed=3`;
  run("ffmpeg", [
    "-y", "-loglevel", "error",
    "-f", "lavfi", "-i", tone,
    "-f", "lavfi", "-i", fifth,
    "-f", "lavfi", "-i", octave,
    "-f", "lavfi", "-i", sea,
    "-filter_complex",
    `[0]volume=0.55[a];[1]volume=0.3[b];[2]volume=0.12[c];[a][b][c]amix=inputs=3:normalize=0,tremolo=f=5:d=0.15,afade=t=in:d=0.35,afade=t=out:st=${d - 1.6}:d=1.6[horn];[horn][3]amix=inputs=2:normalize=0,alimiter=limit=0.9`,
    "-ar", "48000", "-ac", "1", out,
  ]);
}
