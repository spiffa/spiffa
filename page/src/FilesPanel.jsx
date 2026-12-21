import { useState } from "react";
import { Button, Chip, Description, Label, Link, ListBox, TextArea, toast, Tooltip } from "@heroui/react";
import { Cube, File, FileText, Filmstrip, MusicNote, Picture } from "@gravity-ui/icons";
import { fileLine, mediaOf, missingReason, postOnce, relativeTime } from "./api.js";
import { Candidates, candidateName, candidatesOf } from "./Verdict.jsx";
import { AddFilesButton } from "./Drop.jsx";
import { fileParam, viewFor } from "./views/index.js";

// a file's icon by what it is (api.js mediaOf)
const ICONS = { image: Picture, video: Filmstrip, audio: MusicNote, text: FileText, model: Cube };

// A missing file's reason (ui-spec.md section 21) on one line, cut with an ellipsis when long, the whole of it in a
// tooltip; it sits in the row's Description, the option's aria-describedby, so screen readers hear "Missing: <reason>"
// after the name
function MissingReason({ reason }) {
  const words = missingReason(reason);
  return (
    <>
      <span className="sr-only">Missing: </span>
      <Tooltip delay={300}>
        {/* pointer-events-auto: the list item's Description takes none, and the tooltip opens on hover */}
        <Tooltip.Trigger role="presentation" tabIndex={-1} className="pointer-events-auto truncate text-xs text-muted">
          {words}
        </Tooltip.Trigger>
        <Tooltip.Content>{words}</Tooltip.Content>
      </Tooltip>
    </>
  );
}

// whether a file opens in a viewer other than its asset's own (views/index.js): a picture, a text, a video or a sound
// of an asset of another kind
const opensApart = (asset, file) => !file.missing && !file.purged && viewFor(asset, file) !== viewFor(asset, null);

// The side panel's Files of a version of any kind but code (ui-spec.md section 14): each file led by its role, its name
// muted under it, a missing one muted, without a size, with its reason and marked Missing (section 21), a picture, a
// text, a video or a sound of an asset of another kind with Open, and Pick when the version has candidates.
// `onFile(file)` shows the file in Review (Asset.jsx onAssetFile); `onOpen(key)` opens one in its own viewer there (?file=<role>:<name>);
// `onAddFiles(files)`, when given, takes the files Add files picks for the next version (ui-spec.md section 32).
export default function FilesPanel({ slug, asset, version, onFile, onOpen, onAddFiles }) {
  const candidates = candidatesOf(version.files);
  return (
    <>
      <section aria-labelledby="files-title" className="flex flex-col gap-1">
        <div className="flex items-center justify-between gap-2 px-2">
          <h2 id="files-title" className="text-nav font-medium text-muted">
            Files
          </h2>
          {onAddFiles && <AddFilesButton onSelect={onAddFiles} />}
        </div>
        {version.files.length === 0 ? (
          <p className="px-2 text-nav text-muted">No files.</p>
        ) : (
          // -mx-1 cancels the list's padding, so icons line up with the panel's text, as the docs navigation
          <ListBox aria-labelledby="files-title" selectionMode="none" className="-mx-1" onAction={(id) => onFile(version.files.find((f) => String(f.id) === String(id)))}>
            {version.files.map((f) => {
              const Icon = ICONS[mediaOf(f.mime)] ?? File;
              return (
                <ListBox.Item key={f.id} id={String(f.id)} textValue={f.role} className="min-h-8 rounded-xl py-1">
                  <Icon className="size-4 shrink-0 text-muted" aria-hidden />
                  <div className="flex min-w-0 flex-1 flex-col">
                    <Label elementType="span" className="truncate font-mono text-nav">
                      {/* muted on a span: the Label's class merge keeps one text- utility of two, and drops text-nav */}
                      {f.missing ? <span className="text-muted">{f.role}</span> : f.role}
                    </Label>
                    {/* a div: the missing file's reason is a second line of it (MissingReason) */}
                    <Description elementType="div" className="flex min-w-0 flex-col">
                      <span className="truncate">{fileLine(f)}</span>
                      {f.missing && <MissingReason reason={f.missing} />}
                    </Description>
                  </div>
                  {f.missing && (
                    <Chip size="sm" color="warning" variant="soft" className="shrink-0" aria-hidden>
                      Missing
                    </Chip>
                  )}
                  {opensApart(asset, f) && (
                    // a press on the link is its own (react-aria's press events do not reach the row)
                    <Link className="shrink-0 text-nav font-medium text-accent" aria-label={`Open ${f.name}`} onPress={() => onOpen(fileParam(f))}>
                      Open
                    </Link>
                  )}
                </ListBox.Item>
              );
            })}
          </ListBox>
        )}
      </section>
      {candidates.length > 0 && <Pick key={version.number} slug={slug} version={version} candidates={candidates} />}
    </>
  );
}

// The owner's pick of one candidate, with an optional comment. A pick is not a verdict. The version's last pick is
// chosen, again whenever a new one comes (a panel's Pick, or another device's, by the live update).
function Pick({ slug, version, candidates }) {
  const last = version.picks.at(-1);
  const lastFile = last && candidates.find((f) => f.id === last.file);
  const picked = lastFile ? String(lastFile.id) : "";
  const [file, setFile] = useState(picked);
  const [shown, setShown] = useState(last?.id);
  if (shown !== last?.id) {
    setShown(last?.id);
    setFile(picked);
  }
  const [comment, setComment] = useState("");
  const [sending, setSending] = useState(false);
  const pick = async () => {
    setSending(true);
    try {
      await postOnce(`/api/assets/${slug}/-/versions/${version.number}/pick`, { file: Number(file), body: comment });
      setComment("");
    } catch (e) {
      toast.danger("Couldn't pick", { description: e.message, timeout: 10000 });
    }
    setSending(false);
  };
  return (
    <section aria-labelledby="pick-title" className="flex flex-col gap-3 px-2">
      <h2 id="pick-title" className="text-nav font-medium text-muted">
        Pick
      </h2>
      <Candidates label="Pick" files={candidates} value={file} onChange={setFile} />
      {lastFile && <p className="text-xs text-muted">{`${last.picker} picked ${candidateName(lastFile)} ${relativeTime(last.created)}`}</p>}
      <TextArea aria-label="Comment (optional)" placeholder="Comment (optional)" rows={2} value={comment} onChange={(e) => setComment(e.target.value)} />
      <Button size="sm" variant="secondary" className="self-start" isDisabled={!file} isPending={sending} onPress={pick}>
        Pick
      </Button>
    </section>
  );
}
