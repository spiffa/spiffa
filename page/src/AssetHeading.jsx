import { useLayoutEffect, useRef, useState } from "react";
import { Alert, Button, Chip, Disclosure, Skeleton, Typography } from "@heroui/react";
import { BranchesDown, CodeCommit } from "@gravity-ui/icons";
import { AuthorAvatar } from "./Thread.jsx";
import { folderOf, KINDS, repoOf, STATUS, TitleChain } from "./Assets.jsx";
import { PairsSkeleton } from "./AssetStates.jsx";
import { bytes, fmt, NAME, short } from "./api.js";
import { entryVersionChip } from "./entry.js";

// The asset page's heading (ui-spec.md section 4): the kicker, the asset's name, the page's actions on the title's
// line, the label/value pairs and the agent's note.

// a label over its value, as the heading's pairs and the side panel's assets.json section show them
export function Meta({ label, children }) {
  return (
    <div className="flex flex-col gap-1.5">
      <dt className="text-xs font-medium text-muted">{label}</dt>
      <dd className="flex min-h-6 items-center gap-2">{children}</dd>
    </div>
  );
}

function RefChip({ icon: Icon, children }) {
  return (
    <Chip size="sm" variant="secondary">
      <Icon width={12} aria-hidden />
      <Chip.Label className="font-mono">{children}</Chip.Label>
    </Chip>
  );
}

// a version's source as the agent sent it (branch, commit, build, tool), a commit cut to 7 characters, its empty
// values left out
function sourceWords(source) {
  const values = source && typeof source === "object" ? Object.values(source) : [];
  return values
    .filter((v) => typeof v === "string" || typeof v === "number")
    .map((v) => String(v).trim())
    .filter(Boolean)
    .map((v) => (/^[0-9a-f]{40}$/.test(v) ? short(v) : v))
    .join(" · ");
}

const fileCount = (n) => `${n} ${n === 1 ? "file" : "files"}`;

// a version's files counted: "3 files · 12.4 MB", with " · 1 missing" when some are missing, and "1 file missing"
// when all are. The size is of the files Spiffa stores, or stored before a purge: a text in git's file, whose bytes live
// in git, adds none, and with only such files no size shows ("1 file")
function filesWords(files) {
  const missing = files.filter((f) => f.missing).length;
  if (missing && missing === files.length) return `${fileCount(missing)} missing`;
  const stored = files.filter((f) => f.hash || f.purged);
  const size = stored.length > 0 && bytes(stored.reduce((k, f) => k + f.size, 0));
  return [fileCount(files.length), size, missing && `${missing} missing`].filter(Boolean).join(" · ");
}

function Pairs({ asset, version, item, drawn }) {
  const [status, color] = STATUS[version.status] ?? [];
  let files;
  if (item) {
    const stat = drawn?.files && {
      files: drawn.files.length,
      added: drawn.files.reduce((k, f) => k + f.added, 0),
      deleted: drawn.files.reduce((k, f) => k + f.deleted, 0),
    };
    files = stat ? (
      <span className="flex gap-2 text-sm tabular-nums">
        <span className={stat.added ? "text-success" : "text-muted"}>{`+${fmt(stat.added)}`}</span>
        <span className={stat.deleted ? "text-danger" : "text-muted"}>{`−${fmt(stat.deleted)}`}</span>
        <span className="text-muted">{`${fmt(stat.files)} ${stat.files === 1 ? "file" : "files"}`}</span>
      </span>
    ) : (
      <span className="text-sm text-muted">—</span>
    );
  } else {
    files = <span className="text-sm tabular-nums">{filesWords(version.files)}</span>;
  }
  const source = sourceWords(version.source);
  return (
    <dl className="flex flex-wrap gap-x-8 gap-y-3">
      <Meta label="Version">
        <span className="text-sm tabular-nums">{`v${version.number}`}</span>
        {version.label && <span className="text-sm text-muted">{version.label}</span>}
        {version.draft && <Chip size="sm">Draft</Chip>}
        {entryVersionChip(version) && (
          <Chip size="sm" color="success" variant="soft">
            {entryVersionChip(version)}
          </Chip>
        )}
      </Meta>
      {/* a code version without an author is one Spiffa recorded; another, such as an imported one, has none */}
      <Meta label="Author">
        {version.author ? (
          <>
            <AuthorAvatar kind={version.authorKind} className="size-5" />
            <span className="text-sm">{version.author}</span>
          </>
        ) : asset.kind === "code" ? (
          <>
            <AuthorAvatar kind="spiffa" className="size-5" />
            <span className="text-sm">{NAME}</span>
          </>
        ) : (
          <span className="text-sm text-muted">—</span>
        )}
      </Meta>
      <Meta label="Source">
        {item ? (
          <>
            <RefChip icon={BranchesDown}>{item.head}</RefChip>
            <RefChip icon={CodeCommit}>{short(item.headSha)}</RefChip>
            <span className="text-sm text-muted">{`on ${item.base}`}</span>
          </>
        ) : (
          <span className={source ? "text-sm" : "text-sm text-muted"}>{source || "—"}</span>
        )}
      </Meta>
      <Meta label="Status">
        {version.draft ? (
          <Chip size="sm">Draft</Chip>
        ) : (
          status && (
            <Chip size="sm" color={color} variant="soft">
              {status}
            </Chip>
          )
        )}
      </Meta>
      <Meta label="Files">{files}</Meta>
    </dl>
  );
}

// The agent's note, cut after 6 lines as drawn (144 px: text-sm's 24 px lines), without line-clamp's ellipsis, which
// would take the sixth line's end; a longer one has Show more under it, then Show less
function Note({ text }) {
  const ref = useRef(null);
  const [long, setLong] = useState(false);
  const [open, setOpen] = useState(false);
  // measured while clamped, again whenever its width changes (a phone's Details opening draws it first)
  useLayoutEffect(() => {
    const el = ref.current;
    if (open) return undefined;
    const measure = () => setLong(el.scrollHeight > el.clientHeight + 1);
    measure();
    const observer = new ResizeObserver(measure);
    observer.observe(el);
    return () => observer.disconnect();
  }, [text, open]);
  return (
    <div className="flex flex-col items-start gap-1">
      <Typography.Paragraph ref={ref} size="sm" className={open ? "max-w-[90ch] whitespace-pre-line" : "max-h-36 max-w-[90ch] overflow-hidden whitespace-pre-line"}>
        {text}
      </Typography.Paragraph>
      {(long || open) && (
        <Button size="sm" variant="ghost" className="-ms-3" aria-expanded={open} onPress={() => setOpen(!open)}>
          {open ? "Show less" : "Show more"}
        </Button>
      )}
    </div>
  );
}

// A withdrawn version's Alert (ui-spec.md section 21), under the pairs, or on a phone under the Details line
const WithdrawnAlert = () => (
  <Alert>
    <Alert.Indicator />
    <Alert.Content>
      <Alert.Title>This version was withdrawn.</Alert.Title>
      <Alert.Description>It is kept as the evidence of its verdicts.</Alert.Description>
    </Alert.Content>
  </Alert>
);

// The heading of `version`, the version on screen: null while another version loads (`loading`), whose pairs are
// skeletons meanwhile, or while the asset has none. On a phone the pairs and the note fold into Details, so the tabs
// start above the fold. `withdrawn` tells that the version on screen is withdrawn, as the asset's list of versions
// does, so its kicker's chip stays while it loads. `children` are the actions.
export default function AssetHeading({ asset, version, loading, withdrawn, item, index, items, drawn, wide, draftsFailed, children }) {
  const kind = KINDS[asset.kind];
  const folder = (asset.kind === "code" && repoOf(asset)) || folderOf(asset).split("/").filter(Boolean).pop();
  const kicker = [kind.noun, folder, items.length > 1 && `Pull request ${index + 1} of ${items.length}`].filter(Boolean).join(" · ");
  let details = null;
  if (version) {
    const pairs = <Pairs asset={asset} version={version} item={item} drawn={drawn} />;
    const note = version.note && <Note key={version.number} text={version.note} />;
    details = wide ? (
      <>
        {pairs}
        {withdrawn && <WithdrawnAlert />}
        {note}
      </>
    ) : (
      <>
        <Disclosure>
          <Disclosure.Heading>
            <Disclosure.Trigger className="flex items-center gap-2 text-sm font-medium">
              Details
              <Disclosure.Indicator />
            </Disclosure.Trigger>
          </Disclosure.Heading>
          <Disclosure.Content>
            <Disclosure.Body className="flex flex-col gap-4 pt-3">
              {pairs}
              {note}
            </Disclosure.Body>
          </Disclosure.Content>
        </Disclosure>
        {withdrawn && <WithdrawnAlert />}
      </>
    );
  } else if (loading) {
    // the pairs, or on a phone the Details line
    details = wide ? <PairsSkeleton /> : <Skeleton className="h-5 w-20 rounded-lg" aria-hidden />;
  }
  return (
    <section aria-labelledby="asset-title" className="flex flex-col gap-5">
      <div className="flex flex-wrap items-end gap-x-4 gap-y-3">
        <div className="min-w-0 flex-1 basis-64">
          <div className="flex flex-wrap items-center gap-x-2 gap-y-1">
            <Typography.Paragraph size="sm" color="muted" weight="medium">
              {kicker}
            </Typography.Paragraph>
            {withdrawn && <Chip size="sm">Withdrawn</Chip>}
          </div>
          {/* HeroUI's h2 size on the page's h1 */}
          <Typography.Heading level={1} id="asset-title" tabIndex={-1} className="mt-1 text-3xl break-words outline-none">
            <TitleChain title={asset.name} />
          </Typography.Heading>
        </div>
        <div className="flex flex-wrap items-center gap-2">{children}</div>
      </div>
      {details}
      {draftsFailed && <p className="text-xs text-warning">Your drafts aren't loaded — retrying</p>}
    </section>
  );
}
