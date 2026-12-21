import { useContext } from "react";
import { Card, Chip, Link, Surface, Typography } from "@heroui/react";
import { Clock, Comments } from "@gravity-ui/icons";
import { Actions, AuthorAvatar, Composer, NoteHeader, noteNumbers, Thread } from "./Thread.jsx";
import { StateCard } from "./ui.jsx";
import { anchorKey, isOnLine, pathOn } from "./diff.js";
import { relativeTime } from "./api.js";

// state: "on" the drawn diff, "loading" until it arrives, "outdated" when its code changed, "outside" a comparison
function Location({ thread, state }) {
  const actions = useContext(Actions);
  const where = `${thread.file}:${thread.line}`;
  return (
    <div className="flex flex-col gap-2">
      <div className="flex min-w-0 flex-wrap items-center gap-2">
        {state === "on" || state === "loading" ? (
          <Link className="min-w-0 truncate font-mono text-sm font-medium text-accent" onPress={() => actions.jumpTo(thread.file, thread.side, thread.line)}>
            {where}
          </Link>
        ) : (
          <span className="min-w-0 truncate font-mono text-sm font-medium">{where}</span>
        )}
        <span className="text-xs text-muted">{thread.side === "old" ? "old line" : "new line"}</span>
        {state === "outdated" && (
          <Chip size="sm" color="warning" variant="soft">
            <Clock width={12} aria-hidden />
            <Chip.Label>Outdated</Chip.Label>
          </Chip>
        )}
        {state === "outside" && (
          <Chip size="sm" variant="secondary">
            Not in this comparison
          </Chip>
        )}
      </div>
      {thread.code !== null && (
        <Surface variant="secondary" className="rounded-xl px-3 py-2">
          <pre className="font-mono text-xs/5 whitespace-pre-wrap text-muted wrap-anywhere">{thread.code}</pre>
        </Surface>
      )}
    </div>
  );
}

// Where a line thread stands against the drawn diff. In a comparison only new-side lines are drawn from the head,
// so an old-side thread, or one whose line is not in the comparison, is outside it.
function placeOf(thread, files, comparing) {
  if (!files) return "loading";
  const file = files.find((f) => pathOn(f, thread.side) === thread.file);
  if (comparing) {
    if (thread.side !== "new" || !file || !file.anchors.has(anchorKey(thread.side, thread.line))) return "outside";
    return isOnLine(file, thread) ? "on" : "outdated";
  }
  return file && isOnLine(file, thread) ? "on" : "outdated";
}

// what a verdict did, before its version: "You declined v3"
const VERDICT_WORDS = { approved: "approved", changes_requested: "requested changes on", declined: "declined" };

// The verdicts and picks of version v, oldest first, as History's rows
export function historyOf(v) {
  const rows = v.verdicts.map((r) => ({
    id: r.id,
    created: r.created,
    what: `${r.reviewer} ${VERDICT_WORDS[r.value] ?? r.value} v${v.number}`,
    body: r.body,
  }));
  for (const p of v.picks) {
    const f = v.files.find((x) => x.id === p.file);
    rows.push({ id: p.id, created: p.created, what: `${p.picker} picked ${f ? `${f.role} (${f.name})` : "a file"}`, body: p.body });
  }
  return rows.sort((a, b) => a.created.localeCompare(b.created));
}

// The version's verdicts and picks, oldest first, each as one row with its summary or comment under it
function History({ rows }) {
  return (
    <section aria-labelledby="history-title" className="flex flex-col gap-3">
      {/* HeroUI's h5 size on the section's h2 */}
      <Typography.Heading level={2} id="history-title" className="text-lg">
        Verdicts and picks
      </Typography.Heading>
      <Card className="gap-4">
        {rows.map((r) => (
          <div key={r.id} className="grid grid-cols-[2rem_minmax(0,1fr)] items-center gap-x-3 gap-y-1">
            <AuthorAvatar kind="owner" />
            <p className="flex min-w-0 flex-wrap items-baseline gap-x-2">
              <span className="text-sm font-medium">{r.what}</span>
              <time className="text-xs text-muted" dateTime={r.created} title={new Date(r.created).toLocaleString()}>
                {relativeTime(r.created)}
              </time>
            </p>
            {r.body && <div className="col-start-2 max-w-[90ch] text-sm/6 whitespace-pre-wrap wrap-anywhere">{r.body}</div>}
          </div>
        ))}
      </Card>
    </section>
  );
}

// A model's or a scene's note's facts (Thread.jsx NoteHeader: its picture, its words as the server gives them, its
// Outdated or Moved Chip), with a Go to view link for a note made with a camera, which opens Review at the note's view
function ViewerNote({ thread, n }) {
  const actions = useContext(Actions);
  const goTo = thread.anchor.camera && (
    <Link className="text-sm font-medium text-accent" onPress={() => actions.goToView(thread)}>
      Go to view
    </Link>
  );
  return <NoteHeader thread={thread} n={n} goTo={goTo} />;
}

// Every kind's conversation: the version's verdicts and picks, general comments, then a code review's line comments
// or another kind's notes on a spot, and the general composer. `general` is that composer's draft key and spot;
// `files` are a code review's drawn files (null while they load), `shown` the version on screen.
export default function Conversation({ threads, files, comparing = false, open, shown, history, general }) {
  const unplaced = threads.filter((t) => t.file === null && !t.spot);
  const order = new Map((files ?? []).flatMap((f, i) => [[f.oldName, i], [f.newName, i]]));
  const lined = threads
    .filter((t) => t.file !== null)
    .sort((a, b) => (order.get(a.file) ?? Infinity) - (order.get(b.file) ?? Infinity) || a.file.localeCompare(b.file) || a.line - b.line);
  const notes = threads.filter((t) => t.spot);
  // a model's notes and a scene's are each numbered as their viewer numbers its pins
  const numbers = new Map([...noteNumbers(threads, "model"), ...noteNumbers(threads, "scene")]);

  return (
    <div className="flex flex-col gap-10">
      {history.length > 0 && <History rows={history} />}
      {threads.length === 0 && (
        <StateCard
          icon={Comments}
          title="No comments yet"
          description={files !== undefined ? "Comment on a line in Files changed, or leave a general comment below." : "Leave a comment below."}
        />
      )}
      {unplaced.length > 0 && (
        <section aria-labelledby="general-title" className="flex flex-col gap-3">
          <Typography.Heading level={2} id="general-title" className="text-lg">
            General comments
          </Typography.Heading>
          {unplaced.map((t) => (
            <Thread key={t.id} thread={t} open={open} shown={shown} />
          ))}
        </section>
      )}
      {lined.length > 0 && (
        <section aria-labelledby="line-title" className="flex flex-col gap-3">
          <Typography.Heading level={2} id="line-title" className="text-lg">
            Line comments
          </Typography.Heading>
          {lined.map((t) => (
            <Thread key={t.id} thread={t} open={open} shown={shown} header={<Location thread={t} state={placeOf(t, files, comparing)} />} />
          ))}
        </section>
      )}
      {notes.length > 0 && (
        <section aria-labelledby="notes-title" className="flex flex-col gap-3">
          <Typography.Heading level={2} id="notes-title" className="text-lg">
            Notes
          </Typography.Heading>
          {notes.map((t) => (
            <Thread
              key={t.id}
              thread={t}
              open={open}
              shown={shown}
              header={numbers.has(t.id) ? <ViewerNote thread={t} n={numbers.get(t.id)} /> : <p className="font-mono text-sm text-muted">{t.spot}</p>}
            />
          ))}
        </section>
      )}
      <GeneralComposer general={general} />
    </div>
  );
}

// "Add a comment": a thread with no spot on the version on screen (a code review's: on the item)
export function GeneralComposer({ general }) {
  const actions = useContext(Actions);
  return (
    <section aria-labelledby="add-title" className="flex flex-col gap-3">
      <Typography.Heading level={2} id="add-title" className="text-lg">
        Add a comment
      </Typography.Heading>
      <Composer
        key={general.key}
        draftKey={general.key}
        where={general.where}
        verb="Comment"
        label="Add a comment"
        placeholder="Leave a comment"
        onSave={(text, clientId, files, draft) => actions.newThread(general.where.anchor, text, clientId, files, { draft })}
      />
    </section>
  );
}
