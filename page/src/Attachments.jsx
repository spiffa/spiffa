import { useRef, useState } from "react";
import { Button, buttonVariants, Chip, CloseButton, Dropdown, Label, Link, ProgressBar, toast, Tooltip } from "@heroui/react";
import { FileTrigger } from "react-aria-components/FileTrigger";
import { Ellipsis, Paperclip } from "@gravity-ui/icons";
import { blobUrl, bytes, mediaOf, NAME } from "./api.js";
import { readHealth } from "./Chrome.jsx";
import { planUpload, UploadError, uploadFile } from "./uploads.js";
import { newId } from "./ids.js";

// Files on comments (ui-spec.md section 6, and section 18 "Attach"): a comment's list, and a composer's paperclip,
// its uploads and its Chips.

// what an attached file is called: the name it was attached with, else "Attachment"
const nameOf = (f) => f.meta?.name ?? "Attachment";

// A thread's picture as a reference (ui-spec.md section 24): its Reference Chip once marked, and a menu that marks it
// as a reference asset, or unmarks it. `onReference(marked)` does it, a refusal its own toast.
export function ReferenceMenu({ marked, onReference }) {
  const [busy, setBusy] = useState(false);
  const act = async () => {
    setBusy(true);
    await onReference(!marked);
    setBusy(false);
  };
  const words = marked ? "Unmark reference" : "Mark as reference";
  return (
    <div className="flex items-center gap-2">
      {marked && (
        <Chip size="sm" color="accent" variant="soft">
          Reference
        </Chip>
      )}
      <Dropdown>
        <Button isIconOnly size="sm" variant="ghost" aria-label="Picture actions" isDisabled={busy}>
          <Ellipsis aria-hidden />
        </Button>
        <Dropdown.Popover placement="bottom start">
          <Dropdown.Menu onAction={act}>
            <Dropdown.Item id="reference" textValue={words}>
              <Label elementType="span">{words}</Label>
            </Dropdown.Item>
          </Dropdown.Menu>
        </Dropdown.Popover>
      </Dropdown>
    </div>
  );
}

// the media errors that mean this browser cannot play a clip, as against a lost connection
const UNPLAYABLE = new Set([MediaError.MEDIA_ERR_SRC_NOT_SUPPORTED, MediaError.MEDIA_ERR_DECODE]);

// A video or sound attached to a comment (ui-spec.md section 33, "Attached clips"), `kind` its mediaOf: its element,
// which loads nothing until ▶, at most 320 px, with its name and size. One this browser cannot play, by canPlayType of
// its MIME before ▶ or by a media error after it, shows its name and size, why, and Download instead.
function Clip({ file, kind }) {
  const [playable, setPlayable] = useState(() => document.createElement(kind).canPlayType(file.mime) !== "");
  const label = `${nameOf(file)} · ${bytes(file.size)}`;
  if (!playable) {
    return (
      <div className="flex max-w-full flex-col items-start gap-1">
        <p className="max-w-full truncate text-sm">{label}</p>
        <p className="text-sm text-muted">This browser can't play this clip</p>
        <Link href={blobUrl(file.hash, file.meta?.name)} download className={`${buttonVariants({ variant: "secondary", size: "sm" })} no-underline`}>
          Download
        </Link>
      </div>
    );
  }
  const Media = kind;
  return (
    <div className="flex w-80 max-w-full flex-col gap-1">
      <Media
        src={blobUrl(file.hash)}
        controls
        preload="none"
        aria-label={nameOf(file)}
        onError={(e) => UNPLAYABLE.has(e.currentTarget.error?.code) && setPlayable(false)}
        className={kind === "video" ? "max-h-80 w-full rounded-2xl bg-surface-secondary" : "w-full"}
      />
      <p className="truncate text-sm text-muted">{label}</p>
    </div>
  );
}

// A comment's attached files: pictures fitted under its text, each a link to the file, with its ReferenceMenu when
// `onReference(hash, marked)` is given (`marked`: the hashes marked); videos and sounds as Clips; others as links with
// their name and size, "notes.txt · 1.0 KB" ("Attachment · 1.0 KB" for one attached without a name).
export function Attachments({ files, marked = new Set(), onReference }) {
  return (
    <div className="col-span-2 col-start-2 flex flex-col items-start gap-2">
      {files.map((f) =>
        ["video", "audio"].includes(mediaOf(f.mime)) ? (
          <Clip key={f.hash} file={f} kind={mediaOf(f.mime)} />
        ) : mediaOf(f.mime) === "image" ? (
          <div key={f.hash} className="flex max-w-full flex-col items-start gap-1">
            <a href={blobUrl(f.hash, f.meta?.name)} target="_blank" rel="noreferrer" className="block max-w-full">
              <img src={blobUrl(f.hash)} alt={f.meta?.name ?? "Attached picture"} loading="lazy" className="max-h-80 max-w-full rounded-2xl object-contain" />
            </a>
            {onReference && <ReferenceMenu marked={marked.has(f.hash)} onReference={(m) => onReference(f.hash, m)} />}
          </div>
        ) : (
          <Link key={f.hash} href={blobUrl(f.hash, f.meta?.name)} target="_blank" className="gap-1 text-sm">
            <Paperclip className="size-4" aria-hidden />
            {`${nameOf(f)} · ${bytes(f.size)}`}
          </Link>
        ),
      )}
    </div>
  );
}

// The paperclip, which opens the file picker for one file or more; with no `capture`, a phone offers its camera too.
// A disabled paperclip opens nothing.
export function AttachButton({ onSelect, isDisabled = false }) {
  return (
    <FileTrigger allowsMultiple onSelect={(list) => list && onSelect([...list])}>
      <Button isIconOnly size="sm" variant="ghost" aria-label="Attach files" isDisabled={isDisabled}>
        <Paperclip aria-hidden />
      </Button>
    </FileTrigger>
  );
}

// An upload's state (uploads.js uploadFile) while it still goes, and holds a Send, Create or Publish back
const GOING = new Set(["uploading", "waiting", "resuming"]);
export const isUploading = (u) => GOING.has(u.state);

// why a Send, Create or Publish waits while files upload
export const WAIT_FOR_UPLOADS = "Wait for the uploads to finish";

// What an ended upload's danger line says (ui-spec.md section 35)
const ENDED = {
  failed: (name) => `Couldn't upload ${name}`,
  "not-stored": (name) => `${NAME} didn't store ${name}`,
  "pair-again": () => `Couldn't reach ${NAME}`,
};

// Sends `file` through uploadFile, as the composer's chips and the Add files rows do: `change(update)` hears each
// change of its {sent, state, from (the byte an earlier upload continues from)}, `update(upload)` answering the fields
// that change. A health that could not be read fails at once; a file over the server's uploadMax is `refuse(words)`'s
// and never sent. Answers its blob, or null when it was not stored (its state says why), stopped or refused.
export async function sendFile(file, { signal, change, refuse }) {
  const health = await readHealth();
  if (signal.aborted) return null;
  if (!health) {
    change(() => ({ state: "failed" }));
    return null;
  }
  const plan = planUpload(file, health);
  if (plan.refuse) {
    refuse(plan.refuse);
    return null;
  }
  try {
    return await uploadFile(file, {
      health,
      signal,
      onProgress: (sent) => change(() => ({ sent })),
      onState: (state) => change((u) => ({ state, from: state === "resuming" ? u.sent : u.from })),
    });
  } catch (error) {
    // an UploadError's state tells, and a stopped upload says nothing; anything else failed it too
    if (!(error instanceof UploadError) && !signal.aborted) {
      console.error(`uploading ${file.name}:`, error);
      change(() => ({ state: "failed" }));
    }
    return null;
  }
}

// A composer's files on their way to the server, each {id, file, name, size, sent, state, from, stop} (sendFile).
// `attach(files)` sends each file at once and hands its attachment (role attachment, its name in meta) to `onStored`
// once it is stored; a file over the server's uploadMax is a toast in planUpload's words instead, and never sent. One
// that ends without its blob stays, in its state, until `retry(id)` or `stop(id)`; `stop(id)` stops one and deletes it
// on the server, `stopAll()` every one, quietly: a file stopped as its answer came is not handed on either. `busy`:
// whether any still goes.
export function useUploads(onStored) {
  const [uploads, setUploads] = useState([]);
  const storedRef = useRef(onStored);
  storedRef.current = onStored;
  const drop = (id) => setUploads((list) => list.filter((u) => u.id !== id));
  const start = (upload) => {
    const { id, file } = upload;
    const stop = new AbortController();
    const change = (update) => setUploads((list) => list.map((u) => (u.id === id ? { ...u, ...update(u) } : u)));
    change(() => ({ stop, state: "uploading" }));
    const refuse = (words) => {
      toast.danger(words, { timeout: 10000 });
      drop(id);
    };
    sendFile(file, { signal: stop.signal, change, refuse }).then((blob) => {
      if (!blob || stop.signal.aborted) return;
      const { hash, mime, size } = blob;
      storedRef.current({ hash, mime, size, role: "attachment", meta: { name: file.name } });
      drop(id);
    });
  };
  const attach = (files) => {
    for (const file of files) {
      const upload = { id: newId(), file, name: file.name, size: file.size, sent: 0, state: "uploading", from: null };
      setUploads((list) => [...list, upload]);
      start(upload);
    }
  };
  const retry = (id) => start(uploads.find((u) => u.id === id));
  const stop = (id) => {
    uploads.find((u) => u.id === id)?.stop.abort();
    drop(id);
  };
  const stopAll = () => {
    uploads.forEach((u) => u.stop.abort());
    setUploads([]);
  };
  return { uploads, attach, retry, stop, stopAll, busy: uploads.some(isUploading) };
}

// An upload's lines (ui-spec.md section 35), under a composer's chip or in an Add files row: while it goes its
// ProgressBar, "Uploading 62 MB of 340 MB" or "Waiting for the connection · …", and "Continuing from …" when it
// continues an earlier upload; once it ended without its blob, why, with Try again (`onRetry`).
export function UploadLines({ upload, onRetry }) {
  const { name, size, sent, state, from } = upload;
  if (!isUploading(upload)) {
    return (
      <div className="flex items-center gap-3">
        <div className="flex min-w-0 flex-1 flex-col">
          <p className="text-xs text-danger">{ENDED[state](name)}</p>
          {state === "pair-again" && <p className="text-xs text-muted">Pair this device again from {NAME} on the local machine, then pick the file again</p>}
        </div>
        <Button size="sm" variant="tertiary" onPress={onRetry}>
          Try again
        </Button>
      </div>
    );
  }
  const amount = `${bytes(sent)} of ${bytes(size)}`;
  return (
    <div className="flex flex-col gap-1">
      <ProgressBar aria-label={`Uploading ${name}`} size="sm" value={size ? (sent / size) * 100 : 0}>
        <ProgressBar.Track>
          <ProgressBar.Fill />
        </ProgressBar.Track>
      </ProgressBar>
      <p className="text-xs text-muted tabular-nums">{state === "waiting" ? `Waiting for the connection · ${amount}` : `Uploading ${amount}`}</p>
      {from > 0 && <p className="text-xs text-muted tabular-nums">{`Continuing from ${bytes(from)}`}</p>}
    </div>
  );
}

// A disabled button with the reason it waits in a Tooltip, or the button as it is when `reason` is null. A disabled
// button hears no hover and takes no focus: the tooltip's own trigger carries the reason.
export function WaitTooltip({ reason, children }) {
  if (!reason) return children;
  return (
    <Tooltip delay={300}>
      <Tooltip.Trigger role="presentation" tabIndex={0} className="inline-flex">
        {children}
      </Tooltip.Trigger>
      <Tooltip.Content>{reason}</Tooltip.Content>
    </Tooltip>
  );
}

// a file in a composer: its name and size, and the button that takes it off
function FileChip({ name, size, remove, onRemove }) {
  return (
    <Chip size="lg" variant="secondary" className="max-w-full gap-1 pe-1">
      <Paperclip className="size-3.5 shrink-0" aria-hidden />
      <Chip.Label className="min-w-0">
        <span className="inline-block max-w-48 truncate align-bottom">{name}</span>
        {` · ${bytes(size)}`}
      </Chip.Label>
      <CloseButton aria-label={remove} className="size-5" onPress={onRemove} />
    </Chip>
  );
}

// The files a composer holds, under its text: a Chip for each, and under each one still on its way, or ended without
// its blob, its UploadLines.
export function AttachedFiles({ files, uploads, onRemove, onStop, onRetry }) {
  if (files.length === 0 && uploads.length === 0) return null;
  return (
    <ul aria-label="Attached files" className="flex flex-wrap items-start gap-2">
      {files.map((f) => (
        <li key={f.hash} className="max-w-full">
          <FileChip name={nameOf(f)} size={f.size} remove={`Remove ${nameOf(f)}`} onRemove={() => onRemove(f.hash)} />
        </li>
      ))}
      {uploads.map((u) => (
        <li key={u.id} className="flex max-w-full flex-col gap-1" data-upload={u.name}>
          <FileChip name={u.name} size={u.size} remove={isUploading(u) ? `Stop uploading ${u.name}` : `Remove ${u.name}`} onRemove={() => onStop(u.id)} />
          <UploadLines upload={u} onRetry={() => onRetry(u.id)} />
        </li>
      ))}
    </ul>
  );
}
