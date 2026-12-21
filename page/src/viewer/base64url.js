// base64url of UTF-8 text, and back, as the address keeps JSON (url.js `ps` and `mo`, lineup.js `line`)
export const toBase64url = (text) => {
  const base64 = btoa(String.fromCharCode(...new TextEncoder().encode(text)));
  return base64.replaceAll("+", "-").replaceAll("/", "_").replace(/=+$/, "");
};
export const fromBase64url = (b64) => new TextDecoder().decode(Uint8Array.from(atob(b64.replaceAll("-", "+").replaceAll("_", "/")), (c) => c.charCodeAt(0)));
