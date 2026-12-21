// tray-icons.mjs: draws the tray's icons from assets/icon.svg into
// src-tauri/icons/tray/ as 32 px PNGs: tray-0 (the app icon), tray-1 … tray-9
// and tray-9plus (the icon with a count badge in the lower right) and
// tray-down (a grey icon: Spiffa down, or its count unreadable). For macOS'
// menu bar, which draws an icon in its own colour by its alpha (a template
// image, 18 pt high) and has the count beside it: tray-mac, the app icon's
// shape in black at 36 px, and tray-mac-down, the same and faint. Run in WSL
// with `npm run icons`; the PNGs are committed, as Windows has no Node.
import { mkdir, readFile } from "node:fs/promises";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";
import sharp from "sharp";

const app = join(dirname(fileURLToPath(import.meta.url)), "..");
const out = join(app, "src-tauri", "icons", "tray");
const SIZE = 32;
const MAC_SIZE = 36;
const MAC_DOWN = 0.4;

// The app icon is drawn on a 1024 grid, so one pixel is 32 units here.
const icon = (await readFile(join(app, "assets", "icon.svg"), "utf8")).trim();

/** The icon at `size` px, with a badge holding `label`, or bare without one. */
function svg(label, size = SIZE) {
	const badge = label
		? `<circle cx="790" cy="790" r="230" fill="#d1242f" stroke="#fff" stroke-width="44"/>
  <text x="790" y="790" dy="0.36em" text-anchor="middle" fill="#fff"
    font-family="DejaVu Sans, sans-serif" font-weight="bold"
    font-size="${label.length > 1 ? 250 : 330}">${label}</text>`
		: "";
	return `<svg xmlns="http://www.w3.org/2000/svg" width="${size}" height="${size}" viewBox="0 0 1024 1024">
  ${icon}
  ${badge}
</svg>`;
}

const render = (label) => sharp(Buffer.from(svg(label))).png();

/** The icon's shape in black, its alpha times `opacity`. */
async function shape(opacity) {
	const size = { width: MAC_SIZE, height: MAC_SIZE };
	const alpha = await sharp(Buffer.from(svg("", MAC_SIZE))).extractChannel("alpha").raw().toBuffer();
	return sharp({ create: { ...size, channels: 3, background: "#000" } })
		.joinChannel(alpha.map((a) => Math.round(a * opacity)), { raw: { ...size, channels: 1 } })
		.png();
}

await mkdir(out, { recursive: true });
const icons = [["tray-0", render()]];
for (let n = 1; n <= 9; n++) icons.push([`tray-${n}`, render(String(n))]);
icons.push(["tray-9plus", render("9+")]);
icons.push(["tray-down", render().grayscale()]);
icons.push(["tray-mac", await shape(1)], ["tray-mac-down", await shape(MAC_DOWN)]);
for (const [name, image] of icons) {
	await image.toFile(join(out, `${name}.png`));
	console.log(`${name}.png`);
}
