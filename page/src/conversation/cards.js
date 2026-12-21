import audioCard from "./AudioCard.jsx";
import imageCard from "./ImageCard.jsx";
import textCard from "./TextCard.jsx";
import videoCard from "./VideoCard.jsx";

// A thread's card by its anchor's kind: each kind's card function takes the thread and answers what Thread.jsx draws
// of its spot, {header, pictured} (header: the element over its comments in place of the one the list gives; pictured:
// the hash of the root comment's attachment the header shows, so it is not shown again under the comment's text), or
// null, and the thread is drawn as a general thread or a model's or scene's note is.
const CARDS = { image: imageCard, text: textCard, video: videoCard, audio: audioCard };

export const cardFor = (thread) => CARDS[thread.anchor?.kind]?.(thread) ?? null;
