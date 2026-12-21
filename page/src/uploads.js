import { Upload } from "tus-js-client";
import { bytes } from "./api.js";

// The owner's files go to Spiffa through tus (ui-spec.md section 35): in pieces that resume where a dropped connection,
// a locked screen or a reload stopped them, at /api/uploads on either listener.

// a request's most: one piece is 50 MiB locally, and 16 MiB remotely, where a slow connection loses less with a
// dropped piece
const LOCAL_CHUNK = 52428800;
const REMOTE_CHUNK = 16777216;
// how long a dropped request waits before each of its tries again, about 70 s in all
const RETRY_DELAYS = [0, 1000, 3000, 5000, 10000, 20000, 30000];

// How `file` ({name, size}) goes to the server whose health is `health` ({local, uploadMax}; remote health has no
// local): {chunkSize}, the piece a request carries, or {refuse}, the words for a file over the server's uploadMax.
export function planUpload(file, health) {
  if (file.size > health.uploadMax) return { refuse: `${file.name} is ${bytes(file.size)}; Spiffa takes files up to ${bytes(health.uploadMax)}` };
  return { chunkSize: health.local === true ? LOCAL_CHUNK : REMOTE_CHUNK };
}

// the HTTP status of a tus-js-client error's answer; 0 when it had none
const statusOf = (error) => error?.originalResponse?.getStatus() ?? 0;

// the statuses Cloudflare's edge answers when it cannot reach the local machine behind a quick tunnel: a bad gateway,
// an origin unavailable or timed out (502-504) and its own 520-530; Spiffa's own 500 (a full disk, say) is none of them
const EDGE = (status) => (status >= 502 && status <= 504) || (status >= 520 && status <= 530);

// What a failed upload asks of the owner: "pair-again" after a 401 (this device was revoked), or on a remote address
// that moves, a quick tunnel's, when the retries are used up with no answer or an edge's 5xx (Cloudflare's edge
// answers those for an address that is gone); "failed", which Try again resumes, for anything else: Spiffa's own
// 500 too, and a remote address that stays, where pairing again would not mend it.
export function uploadFailure(error, health) {
  const status = statusOf(error);
  if (status === 401) return "pair-again";
  const unreachable = error?.originalRequest != null && (status === 0 || EDGE(status));
  return health.local !== true && !health.remote?.stable && unreachable ? "pair-again" : "failed";
}

// An upload that ended without its blob, with its `state`: failed, not-stored or pair-again.
export class UploadError extends Error {
  constructor(state, cause) {
    super(`the upload ended: ${state}`, { cause });
    this.state = state;
  }
}

// Sends `file` to the server whose health is `health` and answers its blob, {hash, size, mime}, as the server's
// Spiffa-Blob header names it. The newest earlier upload of the same file (by tus-js-client's fingerprint, in this
// origin's localStorage) is resumed from the last byte Spiffa has. `onProgress(sent, total)` hears the bytes Spiffa has;
// `onState(state)` hears uploading, waiting (a dropped request tries again), resuming (it continues an earlier
// upload), and at the end failed, not-stored (every byte arrived but Spiffa didn't store the file; the upload is deleted
// on the server, so the next try starts afresh) or pair-again, with which the promise fails (an UploadError, its
// `state`). Aborting `signal` stops it, deletes the upload on the server and fails the promise with an AbortError.
// Anything else that goes wrong in tus-js-client before the upload starts (reading this origin's earlier uploads,
// say) fails the promise with its own error, and no end state.
// A file over uploadMax is planUpload's to refuse before.
export function uploadFile(file, { health, onProgress, onState, signal }) {
  const { chunkSize } = planUpload(file, health);
  return new Promise((resolve, reject) => {
    // the state the upload goes back to after waiting
    let base = "uploading";
    let state = null;
    const set = (next) => {
      if (next === state) return;
      state = next;
      onState?.(next);
    };
    // whether the next answer to a HEAD tells where an earlier upload of this file stopped
    let resumed = false;
    const options = {
      endpoint: "/api/uploads/",
      headers: { "X-Spiffa": "1" },
      metadata: { name: file.name },
      chunkSize,
      uploadDataDuringCreation: true,
      removeFingerprintOnSuccess: true,
      retryDelays: RETRY_DELAYS,
      // a 401 is never tried again; anything but a refusal (a 4xx other than 409 and 423) is, offline too, so a
      // device that changes networks waits for its connection
      onShouldRetry: (error) => {
        const status = statusOf(error);
        const retry = status !== 401 && (status < 400 || status >= 500 || status === 409 || status === 423);
        if (retry) set("waiting");
        return retry;
      },
      onAfterResponse: (req, res) => {
        if (!resumed || req.getMethod() !== "HEAD") return;
        resumed = false;
        const offset = Number(res.getHeader("Upload-Offset"));
        if (res.getStatus() !== 200 || !(offset > 0)) return;
        onProgress?.(offset, file.size);
        base = "resuming";
        set(base);
      },
      onProgress: (sent, total) => {
        if (state === "waiting") set(base);
        onProgress?.(sent, total);
      },
      onSuccess: ({ lastResponse }) => {
        signal?.removeEventListener("abort", stop);
        const blob = lastResponse.getHeader("Spiffa-Blob");
        if (blob) {
          resolve(JSON.parse(blob));
          return;
        }
        // every byte arrived but Spiffa didn't store the file: tus never finishes an upload twice, so it goes
        Upload.terminate(upload.url, options).catch(() => {});
        set("not-stored");
        reject(new UploadError("not-stored"));
      },
      onError: (error) => {
        const failure = uploadFailure(error, health);
        set(failure);
        reject(new UploadError(failure, error));
      },
    };
    const upload = new Upload(file, options);
    const stop = () => {
      upload.abort(true).catch(() => {});
      reject(new DOMException("The upload was stopped.", "AbortError"));
    };
    if (signal?.aborted) {
      stop();
      return;
    }
    signal?.addEventListener("abort", stop, { once: true });
    set(base);
    upload.findPreviousUploads().then((previous) => {
      if (signal?.aborted) return;
      const newest = previous.sort((a, b) => Date.parse(b.creationTime) - Date.parse(a.creationTime))[0];
      if (newest) {
        upload.resumeFromPreviousUpload(newest);
        resumed = true;
      }
      upload.start();
    }).catch(reject);
  });
}
