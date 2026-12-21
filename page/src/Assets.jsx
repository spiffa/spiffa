import { Fragment, useCallback, useEffect, useMemo, useRef, useState } from "react";
import { Button, buttonVariants, Chip, Disclosure, Link, ListBox, SearchField, Select, Skeleton, Table, Tabs, toast, Typography } from "@heroui/react";
import { CodePullRequest, Cube, Cubes3, FileText, Filmstrip, Magnifier, MusicNote, Picture, Tray, TriangleExclamation } from "@gravity-ui/icons";
import Chrome, { Banners, LiveAlert } from "./Chrome.jsx";
import { Count, pending, StateCard } from "./ui.jsx";
import { useLive } from "./live.js";
import { api, assetUrl, blobUrl, fmt, NAME, relativeTime } from "./api.js";
import { currentHandle, projectUrl } from "./project.js";
import { shownIn } from "./requests.js";
import { AddFilesButton, AddFilesDialog, DropZone } from "./Drop.jsx";
import { folderOf } from "./drop.js";
import { categoryOptions, groupRows, inCategory } from "./categories.js";
import { ARCHIVED, hasStatus, STATUS, STATUS_OPTIONS, statusLabel, statusParam } from "./statuses.js";

export { folderOf, STATUS };

// The asset list (ui-spec.md section 10), grouped and filtered by category (section 37) and by status (section 38).

// the kinds an asset can be, as the tabs and the Asset column show them, and as the asset page names one
export const KINDS = {
  code: { label: "Code", noun: "Code", icon: CodePullRequest, empty: "No code reviews yet" },
  text: { label: "Text", noun: "Text", icon: FileText, empty: "No texts yet" },
  image: { label: "2D", noun: "Image", icon: Picture, empty: "No 2D assets yet" },
  model: { label: "3D", noun: "3D model", icon: Cube, empty: "No 3D assets yet" },
  scene: { label: "Scenes", noun: "Scene", icon: Cubes3, empty: "No scenes yet" },
  video: { label: "Video", noun: "Video", icon: Filmstrip, empty: "No videos yet" },
  audio: { label: "Audio", noun: "Audio", icon: MusicNote, empty: "No audio yet" },
};

// each tab's rows of the lists the page reads (Assets' load)
const TABS = [
  { id: "waiting", label: "Waiting for you", rows: (lists) => lists.waiting },
  { id: "all", label: "All", rows: (lists) => lists.all },
  ...Object.entries(KINDS).map(([kind, { label }]) => ({ id: kind, label, rows: (lists) => lists.all.filter((a) => a.kind === kind) })),
];

// a part's indent, a level deeper each: its icon under its asset's name
const INDENT = ["", "ps-7", "ps-14", "ps-21"];
// a category option's indent, a level deeper per segment above it (at most 4 segments)
const OPTION_INDENT = ["", "ps-4", "ps-8", "ps-12"];
// the filters' "All categories" and "All statuses", a key no category or status can be
const ALL = "*";

// the kinds whose Asset cell shows the latest version's thumbnail, once the server made one, in place of the kind icon
// (ui-spec.md section 18, Thumbnails)
const PICTURED = ["image", "model", "scene", "video"];

const SEARCH_AFTER = 250;
// events this close together reload the list once
const RELOAD_AFTER = 150;
const LOADING = [0, 1, 2].map((i) => ({ slug: `loading-${i}`, loading: true }));

// "a → b → c": the arrows of a stack's title are muted, each held to the name before it.
// `wrap`: a line breaks only after an arrow, and only a name longer than a whole line wraps inside itself.
export function TitleChain({ title, wrap = false }) {
  const parts = title.split(" → ");
  return parts.map((part, i) => (
    <Fragment key={i}>
      {i > 0 && " "}
      <span className={wrap ? "inline-block max-w-full" : undefined}>
        {part}
        {i < parts.length - 1 && <span className="text-muted">{" →"}</span>}
      </span>
    </Fragment>
  ));
}

// The list's rows in order, each part (char-06/head) right after the nearest listed asset its slug continues (char-06),
// a level deeper; a part whose asset is not listed stands on its own.
function withParts(assets) {
  const listed = new Set(assets.map((a) => a.slug));
  const parentOf = (slug) => {
    for (let i = slug.lastIndexOf("/"); i > 0; i = slug.lastIndexOf("/", i - 1)) {
      if (listed.has(slug.slice(0, i))) return slug.slice(0, i);
    }
    return null;
  };
  const parts = new Map();
  const tops = [];
  for (const a of assets) {
    const parent = parentOf(a.slug);
    if (parent) parts.set(parent, [...(parts.get(parent) ?? []), a]);
    else tops.push(a);
  }
  const rows = [];
  const add = (a, depth) => {
    rows.push({ ...a, depth });
    for (const part of parts.get(a.slug) ?? []) add(part, depth + 1);
  };
  for (const a of tops) add(a, 0);
  return rows;
}

// a code review's repository: the folder above its git common dir, so a review opened in a worktree names the
// repository; a bare repository's folder without its ".git"
export function repoOf(a) {
  const parts = a.project.split("/").filter(Boolean);
  const last = parts.pop() ?? "";
  return last === ".git" ? (parts.pop() ?? "") : last.replace(/\.git$/, "");
}
// where an asset comes from: its folder, else its slug
export const placeOf = (a) => folderOf(a) || a.slug;

// the URL's query with one param set, or dropped when empty; the address changes without a new history entry
export function setParam(name, value) {
  const q = new URLSearchParams(location.search);
  if (value) q.set(name, value);
  else q.delete(name);
  const search = String(q);
  history.replaceState(null, "", `${location.pathname}${search && `?${search}`}${location.hash}`);
}

export default function Assets() {
  const [query, setQuery] = useState(() => new URLSearchParams(location.search).get("q") ?? "");
  // the chosen tab; without one, decided once when the first lists come
  const [tab, setTab] = useState(() => {
    const chosen = new URLSearchParams(location.search).get("tab");
    return TABS.some((t) => t.id === chosen) ? chosen : null;
  });
  const [lists, setLists] = useState(null);
  // the chosen category, "" for all; and the groups the owner closed, by category, whatever the tab
  const [category, setCategory] = useState(() => new URLSearchParams(location.search).get("category") ?? "");
  const [closed, setClosed] = useState(() => new Set());
  // the chosen status, "" for all (section 38)
  const [status, setStatus] = useState(() => statusParam(new URLSearchParams(location.search).get("status")));
  const [error, setError] = useState(null);
  // the requests waiting for the owner, null while the first count loads
  const [requestCount, setRequestCount] = useState(null);
  // the files the owner dropped or picked, for a new asset; null while the dialog is closed
  const [adding, setAdding] = useState(null);
  const queryRef = useRef(query);
  queryRef.current = query;
  const request = useRef(0);
  const extrasRequest = useRef(0);
  const reload = useRef(null);

  // The lists for the query typed by then: every asset, Waiting for you, by the server's one rule (waiting=1), and the
  // archived assets (archived=1), which the status filter's Archived shows. An answer to an older request is dropped.
  const load = useCallback(() => {
    const n = ++request.current;
    const q = queryRef.current.trim();
    // outside a project (/assets), the assets in no project
    const none = currentHandle() ? "" : "noProject=1";
    const read = (filter) => {
      const params = [q && `q=${encodeURIComponent(q)}`, none, filter].filter(Boolean).join("&");
      return api("GET", `/api/assets${params && `?${params}`}`);
    };
    Promise.all([read(), read("waiting=1"), read("archived=1")]).then(
      ([all, waiting, archived]) => {
        if (n !== request.current) return;
        setLists({ all, waiting, archived });
        setError(null);
      },
      (e) => n === request.current && setError(e.message),
    );
  }, []);

  // the requests' count, whatever the search; a failed one keeps what was shown, and an answer to an older request is
  // dropped
  const loadExtras = useCallback(() => {
    const n = ++extrasRequest.current;
    api("GET", "/api/requests").then(
      (asked) => n === extrasRequest.current && setRequestCount(asked.filter((r) => shownIn(r, currentHandle())).length),
      () => {},
    );
  }, []);

  const { state } = useLive({}, () => {
    reload.current ??= setTimeout(() => {
      reload.current = null;
      load();
      loadExtras();
    }, RELOAD_AFTER);
  });
  useEffect(() => () => clearTimeout(reload.current), []);

  useEffect(() => {
    document.title = `${currentHandle() ? "Assets" : "No project"} · ${NAME}`;
    loadExtras();
  }, [loadExtras]);

  // the first lists at once, a search once the typing pauses
  const searched = useRef(false);
  useEffect(() => {
    if (!searched.current) {
      searched.current = true;
      load();
      return undefined;
    }
    const timer = setTimeout(load, SEARCH_AFTER);
    return () => clearTimeout(timer);
  }, [query, load]);

  // the lists as the chosen category and status keep them, Archived the archived assets in All and the kind tabs, none
  // waiting; and the category filter's options: every category of the lists, the archived assets' too, so the options
  // stay as they are whatever the status, and the chosen one too when no row has it any longer
  const kept = useMemo(() => {
    if (!lists) return null;
    const keep = (rows) => rows.filter((a) => inCategory(a, category) && hasStatus(a, status));
    return status === ARCHIVED ? { all: keep(lists.archived), waiting: [] } : { all: keep(lists.all), waiting: keep(lists.waiting) };
  }, [lists, category, status]);
  const options = useMemo(
    () => (lists ? categoryOptions([...lists.all, ...lists.waiting, ...lists.archived, { category }]) : []),
    [lists, category],
  );

  useEffect(() => {
    if (kept && tab === null) setTab(kept.waiting.length > 0 ? "waiting" : "all");
  }, [kept, tab]);

  const onQuery = (value) => {
    setQuery(value);
    setParam("q", value);
  };
  const onCategory = (key) => {
    const chosen = key === ALL ? "" : String(key);
    setCategory(chosen);
    setParam("category", chosen);
  };
  const onStatus = (key) => {
    const chosen = key === ALL ? "" : String(key);
    setStatus(chosen);
    setParam("status", chosen);
  };
  const onGroup = (key, open) =>
    setClosed((was) => {
      const now = new Set(was);
      if (open) now.delete(key);
      else now.add(key);
      return now;
    });
  const onTab = (id) => {
    setTab(id);
    setParam("tab", id);
  };
  const bringBack = async (a) => {
    try {
      await api("POST", `/api/assets/${a.slug}/-/unarchive`);
    } catch (e) {
      toast.danger(`Couldn't bring ${a.name} back`, { description: e.message, timeout: 10000 });
    }
    load();
    loadExtras();
  };

  return (
    <>
      <Chrome />
      <main className="list-column flex flex-col gap-8 px-4 pt-6 pb-24 lg:px-8">
        {state !== "live" && (
          <Banners>
            <LiveAlert state={state} />
          </Banners>
        )}
        {/* the search and the filters on the title's line while they fit, else on a line of their own under it; each
            the whole width on a narrow screen */}
        <div className="flex flex-wrap items-start gap-x-4 gap-y-3">
          <div className="flex min-w-60 flex-1 flex-col gap-2">
            {/* HeroUI's h2 size on the page's h1 */}
            <Typography.Heading level={1} id="assets-title" className="text-3xl">
              {currentHandle() ? "Assets" : "No project"}
            </Typography.Heading>
            <Typography.Paragraph size="sm" color="muted">
              {currentHandle()
                ? "What agents published for review, the newest version first."
                : "Assets in no project, such as your uploads and what was published with no folder, the newest version first."}
            </Typography.Paragraph>
          </div>
          <AddFilesButton onSelect={setAdding} />
          <Link
            href={currentHandle() ? projectUrl(currentHandle(), "requests") : "/requests"}
            className={`${buttonVariants({ variant: "secondary", size: "sm" })} no-underline`}
          >
            {requestCount === null ? "Requests" : `Requests · ${fmt(requestCount)}`}
          </Link>
          {currentHandle() && (
            <Link href={projectUrl(currentHandle(), "settings")} className={`${buttonVariants({ variant: "secondary", size: "sm" })} no-underline`}>
              Settings
            </Link>
          )}
          <div className="flex w-full flex-wrap items-start gap-3 sm:w-auto">
            <SearchField aria-label="Search assets" value={query} onChange={onQuery} className="w-full sm:w-64">
              <SearchField.Group>
                <SearchField.SearchIcon />
                <SearchField.Input placeholder="Search" />
                <SearchField.ClearButton />
              </SearchField.Group>
            </SearchField>
            {options.length > 0 && <CategorySelect options={options} chosen={category} onChoose={onCategory} />}
            <StatusSelect chosen={status} onChoose={onStatus} />
          </div>
        </div>
        {/* a failed load, first or later, in place of earlier rows, which do not answer the query that failed */}
        {error ? (
          <StateCard icon={TriangleExclamation} tone="danger" title="Couldn't load the assets" description={error}>
            <Button size="sm" variant="secondary" onPress={load}>
              Try again
            </Button>
          </StateCard>
        ) : (
          <Tabs selectedKey={tab ?? "waiting"} onSelectionChange={onTab}>
            <Tabs.ListContainer className="max-w-full self-start">
              <Tabs.List aria-label="Assets">
                {TABS.map((t) => (
                  <Tabs.Tab key={t.id} id={t.id} className="w-auto gap-2">
                    {t.label}
                    <Count n={kept ? t.rows(kept).length : undefined} />
                    <Tabs.Indicator />
                  </Tabs.Tab>
                ))}
              </Tabs.List>
            </Tabs.ListContainer>
            {TABS.map((t) => (
              <Tabs.Panel key={t.id} id={t.id} className="mt-6 p-0">
                <TabRows
                  rows={kept && t.rows(kept)}
                  tab={t.id}
                  query={query.trim()}
                  category={category}
                  status={status}
                  closed={closed}
                  onGroup={onGroup}
                  onBringBack={bringBack}
                />
              </Tabs.Panel>
            ))}
          </Tabs>
        )}
      </main>
      <DropZone label="Drop to add a new asset" isDisabled={adding !== null} onDrop={setAdding} />
      {adding && <AddFilesDialog files={adding} onClose={() => setAdding(null)} />}
    </>
  );
}

// An archived asset, as its row in the list says where it comes from, with when it was archived and Bring back.
function ArchivedRow({ a, onBringBack }) {
  const [busy, setBusy] = useState(false);
  const { label, icon: Icon } = KINDS[a.kind];
  const place = placeOf(a);
  const press = async () => {
    setBusy(true);
    await onBringBack(a);
    setBusy(false);
  };
  return (
    <li className="flex flex-wrap items-center gap-x-4 gap-y-2 py-3">
      {/* the name keeps 12 rem: on a narrow screen when it was archived and Bring back go under it */}
      <div className="flex min-w-48 flex-1 items-center gap-3">
        <Icon className="size-4 shrink-0 text-muted" role="img" aria-label={label} />
        <div className="flex min-w-0 flex-col">
          <span className="truncate text-sm font-medium">
            <TitleChain title={a.name} />
          </span>
          <span className="truncate text-xs text-muted" title={place}>
            {place}
          </span>
        </div>
      </div>
      <div className="flex shrink-0 items-center gap-3">
        <time className="text-sm text-muted" dateTime={a.archived} title={new Date(a.archived).toLocaleString()}>
          {`Archived ${relativeTime(a.archived)}`}
        </time>
        <Button size="sm" variant="secondary" aria-label={`Bring back ${a.name}`} isPending={busy} onPress={press}>
          {pending("Bring back")}
        </Button>
      </div>
    </li>
  );
}

// The category filter beside the search: "All categories", then each category, a level deeper per segment
function CategorySelect({ options, chosen, onChoose }) {
  return (
    <Select aria-label="Category" selectedKey={chosen || ALL} onSelectionChange={(key) => key !== null && onChoose(key)} className="w-full sm:w-50">
      <Select.Trigger>
        <Select.Value>{() => (chosen ? chosen.split("/").join(" / ") : "All categories")}</Select.Value>
        <Select.Indicator />
      </Select.Trigger>
      <Select.Popover>
        <ListBox aria-label="Categories">
          <ListBox.Item id={ALL} textValue="All categories">
            All categories
            <ListBox.ItemIndicator />
          </ListBox.Item>
          {options.map((o) => (
            <ListBox.Item key={o.id} id={o.id} textValue={o.id}>
              <span className={OPTION_INDENT[o.depth]}>{o.label}</span>
              <ListBox.ItemIndicator />
            </ListBox.Item>
          ))}
        </ListBox>
      </Select.Popover>
    </Select>
  );
}

// The status filter beside the category's: "All statuses", the four verdict states as the rows' chips word them, then
// Archived, the one way to the archived assets
function StatusSelect({ chosen, onChoose }) {
  return (
    <Select aria-label="Status" selectedKey={chosen || ALL} onSelectionChange={(key) => key !== null && onChoose(key)} className="w-full sm:w-50">
      <Select.Trigger>
        <Select.Value>{() => statusLabel(chosen) || "All statuses"}</Select.Value>
        <Select.Indicator />
      </Select.Trigger>
      <Select.Popover>
        <ListBox aria-label="Statuses">
          <ListBox.Item id={ALL} textValue="All statuses">
            All statuses
            <ListBox.ItemIndicator />
          </ListBox.Item>
          {STATUS_OPTIONS.map((o) => (
            <ListBox.Item key={o.id} id={o.id} textValue={o.label}>
              {o.label}
              <ListBox.ItemIndicator />
            </ListBox.Item>
          ))}
        </ListBox>
      </Select.Popover>
    </Select>
  );
}

// The empty state of a search or a filter that keeps no row, null when none of them is on
function FilteredEmpty({ query, category, status }) {
  if (query) return <StateCard icon={Magnifier} title={`No assets match “${query}”`} description="Try other words or another tab." />;
  const label = statusLabel(status);
  if (category && label) return <StateCard icon={Tray} title={`No assets in ${category} with status ${label}`} description="Try another category or status." />;
  if (category) return <StateCard icon={Tray} title={`No assets in ${category}`} description="Try another category." />;
  if (label) return <StateCard icon={Tray} title={`No assets with status ${label}`} description="Try another status." />;
  return null;
}

// One tab's assets: Archived's as the archived list; else, while any row has a category, a Disclosure per category
// with its table, open unless the owner closed it; else the one table
function TabRows({ rows, tab, query, category, status, closed, onGroup, onBringBack }) {
  if (rows && status === ARCHIVED) {
    if (rows.length === 0) return <FilteredEmpty query={query} category={category} status={status} />;
    return (
      <ul aria-label="Archived assets" className="flex flex-col divide-y divide-separator">
        {rows.map((a) => (
          <ArchivedRow key={a.slug} a={a} onBringBack={onBringBack} />
        ))}
      </ul>
    );
  }
  const groups = rows && groupRows(rows);
  if (!groups) return <AssetTable rows={rows && withParts(rows)} tab={tab} query={query} category={category} status={status} />;
  return (
    <div className="flex flex-col gap-6">
      {groups.map((g) => (
        <Disclosure key={g.key} isExpanded={!closed.has(g.key)} onExpandedChange={(open) => onGroup(g.key, open)}>
          <Disclosure.Heading>
            <Disclosure.Trigger className="flex items-center gap-2 text-sm font-medium">
              {g.label}
              <Count n={g.rows.length} />
              <Disclosure.Indicator />
            </Disclosure.Trigger>
          </Disclosure.Heading>
          <Disclosure.Content>
            <Disclosure.Body className="pt-3">
              <AssetTable rows={withParts(g.rows)} tab={tab} query={query} category={category} status={status} label={g.label} />
            </Disclosure.Body>
          </Disclosure.Content>
        </Disclosure>
      ))}
    </div>
  );
}

// A list of assets, skeleton rows while they load (rows null), or the state card when there are none; `label` names a
// group's table, else the page's title names it.
function AssetTable({ rows, tab, query, category, status, label }) {
  if (rows?.length === 0) {
    if (query || category || status) return <FilteredEmpty query={query} category={category} status={status} />;
    if (tab === "waiting")
      return <StateCard icon={Tray} title="Nothing waiting for you" description="A version waiting for your verdict, or a thread an agent answered, shows up here." />;
    if (tab === "all")
      return (
        <StateCard
          icon={Tray}
          title="No assets yet"
          description={
            <>
              Run <Typography.Code>spiffa open</Typography.Code> in a repository, or tell your agent “let's review this in {NAME}”.
            </>
          }
        />
      );
    return <StateCard icon={Tray} title={KINDS[tab].empty} />;
  }
  return (
    <Table aria-busy={!rows || undefined}>
      <Table.ScrollContainer>
        <Table.Content
          aria-label={label}
          aria-labelledby={label ? undefined : "assets-title"}
          // fixed layout: the narrow columns keep their widths and the name truncates
          className="min-w-[880px] table-fixed"
          // the whole row opens the asset; the link in its first cell is there for keyboards and middle clicks
          onRowAction={(slug) => rows && location.assign(assetUrl(slug))}
        >
          <Table.Header>
            <Table.Column isRowHeader>Asset</Table.Column>
            <Table.Column className="w-64 whitespace-nowrap">Latest</Table.Column>
            <Table.Column className="w-40 whitespace-nowrap">Status</Table.Column>
            <Table.Column className="w-36 text-end whitespace-nowrap">Open threads</Table.Column>
            <Table.Column className="w-32 whitespace-nowrap">Updated</Table.Column>
          </Table.Header>
          {/* every row by its slug, so a row that comes in above or moves keeps its own id (React Aria's collections key
              rows without an id by their place, and refuse a place whose id changes) */}
          <Table.Body items={rows ?? LOADING}>{(a) => (a.loading ? <LoadingRow id={a.slug} /> : <AssetRow id={a.slug} a={a} />)}</Table.Body>
        </Table.Content>
      </Table.ScrollContainer>
    </Table>
  );
}

// The Asset cell's content: the latest version's thumbnail (PICTURED), else the kind's icon, the name, a link, and
// where the asset comes from; a part a level deeper
function AssetName({ a }) {
  const { label, icon: Icon } = KINDS[a.kind];
  const place = placeOf(a);
  return (
    <div className={`flex min-w-0 items-center gap-3 ${INDENT[Math.min(a.depth, INDENT.length - 1)]}`}>
      {a.thumb && PICTURED.includes(a.kind) ? (
        <img src={blobUrl(a.thumb)} alt={label} loading="lazy" className="size-10 shrink-0 rounded-lg bg-surface-secondary object-contain" />
      ) : (
        <Icon className="size-4 shrink-0 text-muted" role="img" aria-label={label} />
      )}
      <div className="flex min-w-0 flex-col">
        {/* the span truncates, so the link's own box never clips its first letter */}
        <Link href={assetUrl(a.slug)} className="max-w-full text-sm font-medium">
          <span className="block truncate">
            <TitleChain title={a.entryName || a.name} />
          </span>
        </Link>
        <span className="truncate text-xs text-muted" title={place}>
          {place}
        </span>
      </div>
    </div>
  );
}

// The Updated cell's content: the latest version's time, else the asset's, with the exact time in its title
const Updated = ({ a }) => (
  <time className="text-sm text-muted" dateTime={a.updated} title={new Date(a.updated).toLocaleString()}>
    {relativeTime(a.updated)}
  </time>
);

function AssetRow({ id, a }) {
  const [status, color] = STATUS[a.status] ?? [];
  return (
    <Table.Row id={id} className="cursor-pointer">
      <Table.Cell>
        <AssetName a={a} />
      </Table.Cell>
      <Table.Cell>
        {a.latest ? (
          <span className="block truncate text-sm">
            <span className="tabular-nums">{`v${a.latest.number}`}</span>
            <span className="text-muted">{[relativeTime(a.latest.created), a.latest.author || (a.kind === "code" && NAME)].filter(Boolean).map((part) => ` · ${part}`)}</span>
          </span>
        ) : (
          <span className="text-sm text-muted">No version yet</span>
        )}
      </Table.Cell>
      <Table.Cell>
        <div className="flex flex-wrap items-center gap-1">
          {status && (
            <Chip size="sm" color={color} variant="soft">
              {status}
            </Chip>
          )}
          {a.notInFile && (
            <Chip size="sm" variant="soft">
              Not in assets.json
            </Chip>
          )}
        </div>
      </Table.Cell>
      <Table.Cell className="text-end">
        <div className="flex flex-col items-end gap-1">
          {a.open > 0 ? (
            <Chip size="sm" color="accent" variant="soft" className="tabular-nums">
              {a.open}
            </Chip>
          ) : (
            <span className="text-sm text-muted tabular-nums">0</span>
          )}
          {a.awaiting > 0 && <span className="text-xs whitespace-nowrap text-muted">{`${a.awaiting} waiting for agent`}</span>}
        </div>
      </Table.Cell>
      <Table.Cell className="whitespace-nowrap">
        <Updated a={a} />
      </Table.Cell>
    </Table.Row>
  );
}

function LoadingRow({ id }) {
  return (
    <Table.Row id={id}>
      <Table.Cell>
        <div className="flex flex-col gap-2">
          <Skeleton className="h-4 w-64 max-w-full rounded-lg" />
          <Skeleton className="h-3 w-80 max-w-full rounded-lg" />
        </div>
      </Table.Cell>
      <Table.Cell>
        <Skeleton className="h-4 w-40 rounded-lg" />
      </Table.Cell>
      <Table.Cell />
      <Table.Cell />
      <Table.Cell>
        <Skeleton className="h-4 w-20 rounded-lg" />
      </Table.Cell>
    </Table.Row>
  );
}
