// The once-only Send of a note's server draft (ui-spec.md section 18, "New pin", "Screenshot" and "Adjust"): a pin's
// composer, a Screenshot and Adjust each send their draft as a new thread through sendOnce, and say the same while its
// Send got no answer, and when it failed.
import { toast } from "@heroui/react";
import { api, forGood } from "../api.js";
import { noteDraftOf } from "./keys.js";

// what a note says while its Send got no answer and it is kept as it was sent; `out` is its other way out
export const unansweredWords = (out) => `Its Send got no answer: send it again as it is, or ${out}.`;

// sendOnce(key, actions, {anchor, body, files, data}) → the thread: the draft under `key` (a pin's, a Screenshot's or
// an Adjust's, keys.js) sent as a thread on the asset and version its key names, with the clientId it names, once: a
// Send whose answer was lost and is sent again finds the thread the first made. `anchor` is the thread's, `body` its
// root comment's text, `files` its attachments and `data` its data; its file's role is the anchor's view's, else the one
// the draft kept as the note was made (content.js fileRole). From the moment it goes until an answer the draft
// keeps the anchor sent and `data.unanswered`, which keeps the note as it was sent: the server answers a clientId it
// has seen with the first thread, so a change made after a Send that reached it would be dropped. A refusal (api.js
// forGood: nothing was made) lets the note change again. The server removes the draft in the write that makes the
// thread, and drops a save of it that lands after that write (this unanswered mark, 500 ms on, on a slower Send), so a
// page that leaves right after Send leaves none behind: after a reload the note is kept as it was sent only while its
// Send has not reached the server, and is its thread once it has. An answer removes it from memory too, and its
// delete is the fallback.
export async function sendOnce(key, actions, { anchor, body, files = [], data }) {
  const draft = api.drafts.peek(key);
  if (!draft.data?.unanswered) api.drafts.put(key, { ...draft, anchor, data: { ...draft.data, unanswered: true } });
  const { asset, version, clientId } = noteDraftOf(key);
  let thread;
  try {
    thread = await actions.newThread(anchor, body, clientId, files, { asset, version, fileRole: anchor.view?.role ?? draft.data?.fileRole, data });
  } catch (e) {
    const now = api.drafts.peek(key);
    if (now && forGood(e)) {
      const { unanswered, ...kept } = now.data ?? {};
      api.drafts.put(key, { ...now, data: kept });
    }
    throw e;
  }
  api.drafts.remove(key);
  return thread;
}

// the toast of a Send that failed, error `e`, on a note that is a `what` ("note", "screenshot", "adjustment"): it says
// the note is kept, and its Try again calls again()
export function sendFailed(what, e, again) {
  const id = toast.danger(`Couldn't send the ${what}`, {
    description: `${e.message} Your ${what} is kept.`,
    timeout: 10000,
    actionProps: {
      children: "Try again",
      size: "sm",
      variant: "secondary",
      onPress: () => {
        toast.close(id);
        again();
      },
    },
  });
}
