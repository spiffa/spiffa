// app-icons.mjs: draws the app's icons from assets/icon.svg: the desktop app's
// set in src-tauri/icons/ (the PNGs, icon.ico and icon.icns the bundler takes) and the
// page's app icons in ../internal/server/pwa/icons/, which the server embeds.
// The maskable icons fill their square with a pale ground and keep the bubble
// inside the circle a launcher may crop them to. Run in WSL with
// `npm run icons`; the files are committed.
import { mkdir, readFile, writeFile } from "node:fs/promises";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";
import sharp from "sharp";

const app = join(dirname(fileURLToPath(import.meta.url)), "..");
const tauri = join(app, "src-tauri", "icons");
const pwa = join(app, "..", "internal", "server", "pwa", "icons");
const icon = (await readFile(join(app, "assets", "icon.svg"), "utf8")).trim();

const MASK_GROUND = "#f1efff";
const MASK_SCALE = 0.68;

/** The icon at `size` px, bare, or maskable: on the ground, shrunk to the safe zone. */
function png(size, maskable = false) {
	const svg = maskable
		? `<svg xmlns="http://www.w3.org/2000/svg" width="${size}" height="${size}" viewBox="0 0 1024 1024">
  <rect width="1024" height="1024" fill="${MASK_GROUND}"/>
  <g transform="translate(512 512) scale(${MASK_SCALE}) translate(-512 -545)">${icon}</g>
</svg>`
		: icon.replace(/width="1024" height="1024"/, `width="${size}" height="${size}"`);
	return sharp(Buffer.from(svg)).png().toBuffer();
}

/** An .ico holding the PNGs of `sizes`. */
async function ico(sizes) {
	const images = await Promise.all(sizes.map((s) => png(s)));
	const head = Buffer.alloc(6 + 16 * sizes.length);
	head.writeUInt16LE(1, 2);
	head.writeUInt16LE(sizes.length, 4);
	let offset = head.length;
	sizes.forEach((s, i) => {
		const e = 6 + 16 * i;
		head.writeUInt8(s >= 256 ? 0 : s, e);
		head.writeUInt8(s >= 256 ? 0 : s, e + 1);
		head.writeUInt16LE(1, e + 4);
		head.writeUInt16LE(32, e + 6);
		head.writeUInt32LE(images[i].length, e + 8);
		head.writeUInt32LE(offset, e + 12);
		offset += images[i].length;
	});
	return Buffer.concat([head, ...images]);
}

// the images of an .icns that hold a PNG, by their type, and its size in px
const ICNS = [["ic07", 128], ["ic08", 256], ["ic09", 512], ["ic10", 1024], ["ic11", 32], ["ic12", 64], ["ic13", 256], ["ic14", 512]];

/** An .icns, macOS' icon file, holding the PNGs of `ICNS`. */
async function icns() {
	const part = (type, data) => {
		const head = Buffer.alloc(8);
		head.write(type, "latin1");
		head.writeUInt32BE(8 + data.length, 4);
		return Buffer.concat([head, data]);
	};
	const images = await Promise.all(ICNS.map(async ([type, size]) => part(type, await png(size))));
	return part("icns", Buffer.concat(images));
}

const files = [
	[tauri, "32x32.png", () => png(32)],
	[tauri, "64x64.png", () => png(64)],
	[tauri, "128x128.png", () => png(128)],
	[tauri, "128x128@2x.png", () => png(256)],
	[tauri, "icon.png", () => png(512)],
	[tauri, "StoreLogo.png", () => png(50)],
	...[30, 44, 71, 89, 107, 142, 150, 284, 310].map((s) => [tauri, `Square${s}x${s}Logo.png`, () => png(s)]),
	[tauri, "icon.ico", () => ico([16, 24, 32, 48, 64, 256])],
	[tauri, "icon.icns", icns],
	[pwa, "icon-192.png", () => png(192)],
	[pwa, "icon-512.png", () => png(512)],
	[pwa, "maskable-192.png", () => png(192, true)],
	[pwa, "maskable-512.png", () => png(512, true)],
];
for (const dir of new Set(files.map(([d]) => d))) await mkdir(dir, { recursive: true });
for (const [dir, name, make] of files) {
	await writeFile(join(dir, name), await make());
	console.log(name);
}
