// A version's pictures, as every viewer that shows one names them (the 2D viewer's File Select and panels, the panel
// source compare.js writes): the files of a picture role whose type the browser draws or the server tiles. No page
// state here, so compare.js and the node tests import it.

// the roles of a version's pictures
const PICTURE_ROLE = /^(image|reference|(variant|texture|render):.+)$/;

// the picture types the browser draws whole, and those the server makes zoom tiles of (files.IsPictureType)
export const DRAWN = ["image/png", "image/jpeg", "image/gif", "image/webp", "image/avif", "image/svg+xml"];
const TILED = ["image/png", "image/jpeg", "image/gif", "image/webp", "image/tiff"];

// the version's pictures, in its order
export const picturesOf = (version) => version.files.filter((f) => PICTURE_ROLE.test(f.role) && (DRAWN.includes(f.mime) || TILED.includes(f.mime)));

// the picture an image asset's Review shows when the address names none: its first of role `image`, else its first
export const firstPicture = (version) => {
  const pictures = picturesOf(version);
  return pictures.find((f) => f.role === "image") ?? pictures[0] ?? null;
};
