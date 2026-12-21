// The demo repository's text: the game's code on main and on the branch feat/beam-timing, which the code review shows,
// and the level plan's versions.

export const MAIN = {
  "README.md": `# Lantern

A small game about a lighthouse keeper on a rock in the northern sea. Keep the lamp lit through the night, guide the
boats home, and get the old lighthouse working again before the winter fog.

\`\`\`
npm install
npm run dev
\`\`\`
`,
  ".gitignore": "node_modules/\ndist/\nexports/\n",
  "package.json": `{
  "name": "lantern",
  "private": true,
  "type": "module",
  "scripts": {
    "dev": "vite",
    "build": "vite build"
  }
}
`,
  "src/config.ts": `export const config = {
  beam: {
    color: 0xffd98a,
    length: 42,
  },
  tide: {
    period: 90,
  },
};
`,
  "src/lighthouse/beam.ts": `import { config } from "../config";

export class Beam {
  angle = 0;

  update() {
    // one step a frame
    this.angle += 0.02;
    if (this.angle > Math.PI * 2) this.angle -= Math.PI * 2;
  }

  intensity(fog: number) {
    return 1 - fog * 0.5;
  }

  get length() {
    return config.beam.length;
  }
}
`,
  "src/main.ts": `import { Beam } from "./lighthouse/beam";

const beam = new Beam();

function frame() {
  beam.update();
  draw(beam);
  requestAnimationFrame(frame);
}

requestAnimationFrame(frame);
`,
};

// the branch's two commits, each the files it writes
export const BRANCH = [
  {
    message: "Sweep the beam by frame time, not by frame",
    files: {
      "src/config.ts": `export const config = {
  beam: {
    color: 0xffd98a,
    length: 42,
    // a full turn every 12 seconds, at any frame rate
    sweepSeconds: 12,
  },
  tide: {
    period: 90,
  },
};
`,
      "src/lighthouse/beam.ts": `import { config } from "../config";

const TURN = Math.PI * 2;

export class Beam {
  angle = 0;

  update(dt: number) {
    this.angle = (this.angle + (TURN * dt) / config.beam.sweepSeconds) % TURN;
  }

  intensity(fog: number) {
    return 1 - fog * 0.5;
  }

  get length() {
    return config.beam.length;
  }
}
`,
      "src/main.ts": `import { Beam } from "./lighthouse/beam";

const beam = new Beam();
let last = performance.now();

function frame(now: number) {
  const dt = (now - last) / 1000;
  last = now;
  beam.update(dt);
  draw(beam);
  requestAnimationFrame(frame);
}

requestAnimationFrame(frame);
`,
    },
  },
  {
    message: "Fog that rolls in after midnight and dims the beam",
    files: {
      "src/config.ts": `export const config = {
  beam: {
    color: 0xffd98a,
    length: 42,
    // a full turn every 12 seconds, at any frame rate
    sweepSeconds: 12,
  },
  fog: {
    // from dusk (0) to dawn (1)
    startsAt: 0.55,
    thickest: 0.8,
  },
  tide: {
    period: 90,
  },
};
`,
      "src/weather/fog.ts": `import { config } from "../config";

/** The fog's density, 0 to 1, at a moment of the night (0 is dusk, 1 is dawn). */
export function fogAt(night: number): number {
  const { startsAt, thickest } = config.fog;
  if (night <= startsAt) return 0;
  const t = Math.min(1, (night - startsAt) / (thickest - startsAt));
  // eased, so the fog creeps in rather than switching on
  return t * t * (3 - 2 * t);
}
`,
      "src/lighthouse/beam.ts": `import { config } from "../config";

const TURN = Math.PI * 2;

export class Beam {
  angle = 0;

  update(dt: number) {
    this.angle = (this.angle + (TURN * dt) / config.beam.sweepSeconds) % TURN;
  }

  /** How bright the beam reads through fog of density 0 to 1. */
  intensity(fog: number) {
    return Math.max(0.15, 1 - fog * 0.85);
  }

  get length() {
    return config.beam.length;
  }
}
`,
      "src/main.ts": `import { Beam } from "./lighthouse/beam";
import { fogAt } from "./weather/fog";
import { night } from "./clock";

const beam = new Beam();
let last = performance.now();

function frame(now: number) {
  const dt = (now - last) / 1000;
  last = now;
  beam.update(dt);
  draw(beam, beam.intensity(fogAt(night())));
  requestAnimationFrame(frame);
}

requestAnimationFrame(frame);
`,
    },
  },
];

// the level plan's versions, each a whole Markdown file
export const PLAN = [
  `# The North Light: level plan

## Goal

The keeper arrives at the lighthouse at dusk and has to keep the lamp lit until dawn.

## Beats

1. Row out to the rock as the sun goes down.
2. Climb the tower and light the lamp.
3. The fog rolls in: find the foghorn and guide the last boat home.

## Puzzles

- The lamp's clockwork has to be wound every few minutes.
- The foghorn needs pressure from the hand pump in the cellar.
`,
  `# The North Light: level plan

## Goal

The keeper arrives at the lighthouse at dusk and has to keep the lamp lit until dawn. It is the first level: it teaches
winding the lamp and reading the boats' lights.

## Beats

1. Row out to the rock as the sun goes down.
2. Climb the tower and light the lamp.
3. The fog rolls in: find the foghorn, pump it up and guide the last boat home before the lamp runs down.

## Puzzles

- The lamp's clockwork has to be wound every few minutes.
- The foghorn needs pressure from the hand pump in the cellar.
- Each boat shows a light pattern; the keeper answers with the horn.
`,
  `# The North Light: level plan

## Goal

The keeper arrives at the lighthouse at dusk and has to keep the lamp lit until dawn. It is the first level: it teaches
winding the lamp and reading the boats' lights.

## Beats

1. Row out to the rock as the sun goes down.
2. Climb the tower and light the lamp.
3. The first night is clear: wind the lamp and answer the boats.
4. On the second night the fog rolls in: pump up the foghorn and guide the last boat home by sound.

## Puzzles

- The lamp's clockwork has to be wound every few minutes.
- The foghorn needs pressure from the hand pump in the cellar.
- Each boat shows a light pattern; the keeper answers with the horn.
`,
];
