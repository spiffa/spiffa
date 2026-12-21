// The worker profile's module Worker (index.js): its import of word.js, beside it in the build, is a request from the
// worker's own origin.
import { word } from "./word.js";

postMessage(word);
