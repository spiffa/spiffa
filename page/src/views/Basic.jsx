import { useEffect, useState } from "react";
import { buttonVariants, Card, Chip, Link, Skeleton, Tooltip } from "@heroui/react";
import { ArrowDownToLine, File, FileXmark } from "@gravity-ui/icons";
import { blobUrl, bytes, mediaOf } from "../api.js";
import { GeneralComposer } from "../Conversation.jsx";
import { MissingFile, StateCard } from "../ui.jsx";

// text over this size is not read into the page
const TEXT_LIMIT = 512 * 1024;

function Message({ children }) {
  return <p className="px-4 py-8 text-center text-sm text-muted">{children}</p>;
}

// a text file read from its blob, as preformatted text
function TextBody({ file }) {
  const [text, setText] = useState(null);
  const [failed, setFailed] = useState(false);
  useEffect(() => {
    let live = true;
    fetch(blobUrl(file.hash, file.name))
      .then((res) => (res.ok ? res.text() : Promise.reject(new Error(res.statusText))))
      .then(
        (t) => live && setText(t),
        () => live && setFailed(true),
      );
    return () => {
      live = false;
    };
  }, [file.hash, file.name]);
  if (failed) return <Message>Couldn't read this file. Download it to look at it.</Message>;
  if (text === null) {
    return (
      <div className="flex flex-col gap-3 p-4" aria-hidden>
        {["w-2/3", "w-1/2", "w-3/4"].map((w) => (
          <Skeleton key={w} className={`h-3 ${w} rounded-lg`} />
        ))}
      </div>
    );
  }
  return <pre className="m-4 mt-0 rounded-2xl bg-surface-secondary p-4 font-mono text-xs/5 whitespace-pre-wrap wrap-anywhere">{text}</pre>;
}

// what the browser can show of a file, by what it is (api.js mediaOf)
function Body({ file }) {
  const url = blobUrl(file.hash, file.name);
  const media = mediaOf(file.mime);
  if (media === "image") {
    return (
      <div className="flex justify-center bg-surface-secondary p-4">
        <img src={url} alt={`${file.role}: ${file.name}`} className="max-h-[70vh] max-w-full object-contain" />
      </div>
    );
  }
  if (media === "video") return <video src={url} controls preload="metadata" className="max-h-[70vh] w-full bg-surface-secondary" />;
  if (media === "audio") {
    return (
      <div className="p-4 pt-0">
        <audio src={url} controls preload="metadata" className="w-full" />
      </div>
    );
  }
  if (media === "text") return file.size > TEXT_LIMIT ? <Message>Too large to show here.</Message> : <TextBody file={file} />;
  return <Message>No preview here yet: download the file to look at it.</Message>;
}

// a file's card: its role, name, size and Download over what the browser can show of it, or over `children`; a missing
// file's (ui-spec.md section 21) has no size and no Download, and says why it is missing
export function FileCard({ file, children }) {
  return (
    <article id={`file-${file.id}`} aria-labelledby={`file-${file.id}-name`} className="scroll-mt-[calc(var(--spiffa-sticky-h)+0.5rem)]">
      <Card className="gap-0 overflow-clip p-0">
        <div className="flex min-h-13 items-center gap-2 py-2 ps-4 pe-2">
          <Chip size="sm" variant="secondary" className="shrink-0">
            <Chip.Label className="font-mono">{file.role}</Chip.Label>
          </Chip>
          <h3 id={`file-${file.id}-name`} className="min-w-0 truncate text-sm font-medium" title={file.name}>
            {file.name}
          </h3>
          {!file.missing && (
            <>
              <span className="shrink-0 text-xs text-muted tabular-nums">{bytes(file.size)}</span>
              <Tooltip delay={300}>
                <Link
                  href={blobUrl(file.hash, file.name)}
                  download={file.name}
                  aria-label={`Download ${file.name}`}
                  className={`${buttonVariants({ variant: "ghost", size: "sm", isIconOnly: true })} ms-auto shrink-0 no-underline`}
                >
                  <ArrowDownToLine aria-hidden />
                </Link>
                <Tooltip.Content>Download</Tooltip.Content>
              </Tooltip>
            </>
          )}
        </div>
        {file.missing ? <MissingFile what="file" reason={file.missing} inCard /> : (children ?? <Body file={file} />)}
      </Card>
    </article>
  );
}

// the version's files one under another; none once the owner purged them (spiffa purge), which leaves their names
export function FileList({ version }) {
  if (version.files.some((f) => f.purged)) return <StateCard icon={FileXmark} title="This version's files were removed" description="Its threads stay." />;
  if (version.files.length === 0) return <StateCard icon={File} title="No files" description="This version has no files." />;
  return (
    <div className="flex flex-col gap-4">
      {version.files.map((f) => (
        <FileCard key={f.id} file={f} />
      ))}
    </div>
  );
}

// The Review tab of every kind but code until its own viewer lands (ui-spec.md section 14): the version's files one
// under another, each shown as the browser can, and the general composer under them. `label` names the version on
// screen; `other` is a version compared with it, {label, version} or {label, error}, shown beside it. A kind with a
// view of its own draws each version with `show` (views/Model.jsx).
export default function Basic({ version, label, other, general, show: Show = FileList }) {
  return (
    <div className="flex flex-col gap-10">
      {other ? (
        // the other version on the left, the one on screen on the right; one above the other below 1024 px
        <div className="grid gap-8 lg:grid-cols-2 lg:gap-6">
          {[other, { label, version }].map((side) => (
            <section key={side.label} aria-label={side.label} className="flex min-w-0 flex-col gap-3">
              <p className="text-sm text-muted">{side.label}</p>
              {side.version ? <Show version={side.version} /> : side.error ? <Message>{side.error}</Message> : <Skeleton className="h-64 rounded-3xl" />}
            </section>
          ))}
        </div>
      ) : (
        <Show version={version} />
      )}
      <GeneralComposer general={general} />
    </div>
  );
}
