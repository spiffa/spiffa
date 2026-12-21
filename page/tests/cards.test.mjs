// A thread's card by its anchor's kind (src/conversation/cards.js): a video's and a sound's go to their own cards:
//   node --test page/tests/cards.test.mjs
// cards.js is bundled with esbuild, as node reads no JSX, the cards `standIn` matches each stood in for by one that
// answers its name.
import assert from "node:assert/strict";
import { test } from "node:test";
import { build } from "esbuild";

async function cards(standIn) {
  const stand = {
    name: "stand-in-cards",
    setup(b) {
      b.onLoad({ filter: standIn }, ({ path }) => ({ contents: `export default () => ${JSON.stringify(path.match(/(\w+)Card\.jsx$/)[1])};`, loader: "js" }));
    },
  };
  const { outputFiles } = await build({
    entryPoints: [new URL("../src/conversation/cards.js", import.meta.url).pathname],
    bundle: true,
    write: false,
    format: "esm",
    jsx: "automatic",
    logLevel: "silent",
    plugins: [stand],
  });
  return import(`data:text/javascript;base64,${Buffer.from(outputFiles[0].text).toString("base64")}`);
}

const video = { anchor: { kind: "video", frames: [120, 120], rate: [24, 1] } };
const audio = { anchor: { kind: "audio", start: 1 } };

test("each kind's thread goes to its own card: a video's to VideoCard.jsx, a sound's to AudioCard.jsx", async () => {
  const { cardFor } = await cards(/Card\.jsx$/);
  assert.equal(cardFor(video), "Video");
  assert.equal(cardFor(audio), "Audio");
  assert.equal(cardFor({ anchor: { kind: "image", name: "a.png", point: [0, 0] } }), "Image");
  assert.equal(cardFor({ anchor: { kind: "text", quote: "a" } }), "Text");
  assert.equal(cardFor({ anchor: null }), null);
});
