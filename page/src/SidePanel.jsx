import { buttonVariants, Chip, Description, Header, Label, ListBox, ProgressBar, ScrollShadow, Skeleton, Typography } from "@heroui/react";
import { ArrowLeft, Check, CodePullRequest, FileArrowRight, FileMinus, FilePlus, FileText } from "@gravity-ui/icons";
import { KINDS, placeOf, TitleChain } from "./Assets.jsx";
import { short } from "./api.js";
import { homeUrl } from "./project.js";

const STATUS_ICON = {
  added: [FilePlus, "text-success", "added"],
  deleted: [FileMinus, "text-danger", "deleted"],
  renamed: [FileArrowRight, "text-accent", "renamed"],
  copied: [FileArrowRight, "text-accent", "copied"],
  binary: [FileText, "text-muted", "binary"],
  modified: [FileText, "text-muted", "modified"],
};

const basename = (path) => path.split("/").pop();
const dirname = (path) => path.split("/").slice(0, -1).join("/");
const row = (current) => (current ? "min-h-8 rounded-xl bg-default py-1 font-medium" : "min-h-8 rounded-xl py-1");

function byDirectory(files) {
  const groups = new Map();
  for (const f of files) groups.set(dirname(f.path), [...(groups.get(dirname(f.path)) ?? []), f]);
  return groups;
}

// The version's items: the branch, the commit the version recorded, and the item's open threads
function PullRequests({ items, index, openByItem, onItem }) {
  return (
    <section aria-labelledby="prs-title" className="flex flex-col gap-1">
      <h2 id="prs-title" className="px-2 text-nav font-medium text-muted">
        Pull requests
      </h2>
      {/* the current row is drawn by class: selection would make a press on it do nothing.
          -mx-1 cancels the list's padding, so icons line up with the panel's text and the pill reaches past it, as the docs navigation */}
      <ListBox aria-labelledby="prs-title" selectionMode="none" className="-mx-1" onAction={(key) => onItem(Number(key))}>
        {items.map((it, i) => (
          <ListBox.Item key={i} id={String(i)} textValue={it.name} className={row(i === index)}>
            {/* one icon column for every row, as the docs navigation */}
            <CodePullRequest className="size-4 shrink-0 text-muted" aria-hidden />
            <div className="flex min-w-0 flex-col">
              <Label elementType="span" className="truncate">
                {it.name}
              </Label>
              <Description className="font-mono">{short(it.headSha)}</Description>
            </div>
            {openByItem[i] > 0 && (
              <Chip size="sm" color="accent" variant="soft" className="ms-auto tabular-nums" aria-label={`${openByItem[i]} open ${openByItem[i] === 1 ? "thread" : "threads"}`}>
                {openByItem[i]}
              </Chip>
            )}
            {i === index && <span className="sr-only">, current</span>}
          </ListBox.Item>
        ))}
      </ListBox>
    </section>
  );
}

function FileRow({ f, current, viewed }) {
  const [Icon, color, status] = STATUS_ICON[f.status];
  return (
    <ListBox.Item id={f.key} textValue={f.path} className={row(current)}>
      <Icon className={`size-4 shrink-0 ${color}`} aria-hidden />
      {/* wraps rather than truncates, so names that differ only at the end stay apart */}
      <span className="min-w-0 flex-1 text-nav wrap-anywhere" title={f.path}>
        {basename(f.path)}
        <span className="sr-only">{`, ${status}`}</span>
      </span>
      {viewed ? (
        <Check className="size-4 shrink-0 text-success" aria-label="Viewed" />
      ) : (
        <span className="shrink-0 text-xs text-muted tabular-nums">{`+${f.added} −${f.deleted}`}</span>
      )}
    </ListBox.Item>
  );
}

function Files({ files, viewed, currentFile, onFile }) {
  if (!files) {
    return (
      <div className="flex flex-col gap-3 px-2" aria-hidden>
        {[0, 1, 2, 3, 4].map((i) => (
          <Skeleton key={i} className="h-4 rounded-lg" />
        ))}
      </div>
    );
  }
  const count = files.filter((f) => viewed.has(f.path)).length;
  return (
    <section aria-label="Changed files" className="flex flex-col gap-2">
      <ProgressBar size="sm" value={count} maxValue={Math.max(files.length, 1)} valueLabel={`${count} of ${files.length} viewed`} className="px-2">
        <Label className="text-nav font-medium text-muted">Files</Label>
        <ProgressBar.Output className="text-xs text-muted tabular-nums" />
        <ProgressBar.Track>
          <ProgressBar.Fill />
        </ProgressBar.Track>
      </ProgressBar>
      <ListBox aria-label="Changed files" selectionMode="none" className="-mx-1" onAction={(key) => onFile(String(key))}>
        {[...byDirectory(files)].map(([dir, list]) => {
          const rows = list.map((f) => <FileRow key={f.key} f={f} current={f.key === currentFile} viewed={viewed.has(f.path)} />);
          return dir ? (
            <ListBox.Section key={dir}>
              <Header className="truncate" title={dir}>
                {dir}
              </Header>
              {rows}
            </ListBox.Section>
          ) : (
            rows
          );
        })}
      </ListBox>
    </section>
  );
}

// A code review's part of the side panel: its pull requests and the drawn diff's files.
// `files` is null while the diff loads and absent when there is none to list.
export function CodePanel({ items, index, openByItem, onItem, files, viewed, currentFile, onFile }) {
  return (
    <>
      <PullRequests items={items} index={index} openByItem={openByItem} onItem={onItem} />
      {files !== undefined && <Files files={files} viewed={viewed} currentFile={currentFile} onFile={onFile} />}
    </>
  );
}

// ← Assets, the asset's name, its kind and place, then the kind's own part (`children`): the same on every tab.
export default function SidePanel({ asset, children }) {
  const place = placeOf(asset);
  return (
    <nav aria-label="Asset" className="flex h-full min-h-0 flex-col gap-4">
      <div className="flex flex-col gap-1 px-2">
        {/* the arrow on the panel's text edge */}
        <a href={homeUrl()} className={`${buttonVariants({ variant: "ghost", size: "sm" })} -ms-2.5 self-start`}>
          <ArrowLeft aria-hidden />
          Assets
        </a>
        <Typography.Heading level={2} className="mt-2 text-sm break-words">
          <TitleChain title={asset.name} wrap />
        </Typography.Heading>
        <Typography.Paragraph size="xs" color="muted" truncate title={place}>
          {`${KINDS[asset.kind].noun} · ${place}`}
        </Typography.Paragraph>
      </div>
      <ScrollShadow size={24} className="scrollbar-thin -mx-1 flex min-h-0 flex-1 flex-col gap-6 overflow-y-auto px-1">
        {children}
      </ScrollShadow>
    </nav>
  );
}
