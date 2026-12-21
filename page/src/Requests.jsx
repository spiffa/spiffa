import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { Button, Chip, Link, Skeleton, Tabs, toast, Typography } from "@heroui/react";
import { Tray, TriangleExclamation } from "@gravity-ui/icons";
import Chrome, { Banners, LiveAlert } from "./Chrome.jsx";
import { setParam } from "./Assets.jsx";
import { Count, pending, reveal, StateCard } from "./ui.jsx";
import { useLive } from "./live.js";
import { api, blobUrl, bytes, NAME, relativeTime, sentence } from "./api.js";
import { allowedWithAll, anchorOf, buildsLater, detailsOf, mergesOf, nowOf, replacedWords, shownIn, titleOf } from "./requests.js";
import { currentHandle, projectUrl } from "./project.js";
import { projectName, useProjects } from "./ProjectSwitcher.jsx";
import SettingsRequest from "./SettingsRequest.jsx";

// The Requests view (ui-spec.md section 23): what agents asked the owner to allow, pending and decided; in a project,
// the project's requests, then the machine's under "Local machine"; outside one, the machine's alone.

// events this close together reload the list once
const RELOAD_AFTER = 150;
// how long the row a request's address names stays marked
const MARKED_FOR = 2000;

// an error of Decisions.failed as the page words a server's message (api.js)
const sentenceOf = (error) => sentence(error[0].toUpperCase() + error.slice(1));

function When({ iso }) {
  return (
    <time dateTime={iso} title={new Date(iso).toLocaleString()}>
      {relativeTime(iso)}
    </time>
  );
}

export default function Requests() {
  const handle = currentHandle();
  const { list: projects } = useProjects();
  const project = projects?.find((p) => p.handle === handle);
  const [tab, setTab] = useState(() => (new URLSearchParams(location.search).get("tab") === "decided" ? "decided" : "pending"));
  // every request, the pending the newest first, then the decided, the one decided last first
  const [list, setList] = useState(null);
  const [error, setError] = useState(null);
  // "allow" or "deny" while Allow all or Deny all is on its way
  const [busy, setBusy] = useState(null);
  // the anchor of the row the address names, while it is marked
  const [marked, setMarked] = useState(null);
  // the row the address names (#r-<id8>) until it is shown: the address's at first, then a hash typed by hand
  const [wanted, setWanted] = useState(() => location.hash.slice(1));
  const request = useRef(0);
  const reload = useRef(null);

  // the list as it is now; an answer to an older request is dropped
  const load = useCallback(() => {
    const n = ++request.current;
    api("GET", "/api/requests?status=all").then(
      (next) => {
        if (n !== request.current) return;
        setList(next);
        setError(null);
      },
      (e) => n === request.current && setError(e.message),
    );
  }, []);

  const { state } = useLive({}, () => {
    reload.current ??= setTimeout(() => {
      reload.current = null;
      load();
    }, RELOAD_AFTER);
  });
  useEffect(() => () => clearTimeout(reload.current), []);

  useEffect(() => {
    document.title = `Requests · ${NAME}`;
    load();
  }, [load]);
  useEffect(() => {
    const onHash = () => setWanted(location.hash.slice(1));
    addEventListener("hashchange", onHash);
    return () => removeEventListener("hashchange", onHash);
  }, []);

  const onTab = useCallback((id) => {
    setTab(id);
    setParam("tab", id === "decided" ? id : "");
  }, []);

  // the rows, once the list came
  const ready = list !== null;
  // the requests this view shows (shownIn)
  const shown = useMemo(() => list?.filter((r) => shownIn(r, handle)) ?? null, [list, handle]);
  const pendingRows = shown?.filter((r) => r.status === "pending") ?? null;
  const decidedRows = shown?.filter((r) => r.status !== "pending") ?? null;

  // the row the address names: its tab, then the row brought into view and marked
  useEffect(() => {
    if (!ready || !wanted) return;
    setWanted("");
    const r = shown.find((x) => anchorOf(x.id) === wanted);
    if (!r) return;
    onTab(r.status === "pending" ? "pending" : "decided");
    setMarked(wanted);
    reveal(() => document.getElementById(wanted));
  }, [ready, shown, wanted, onTab]);
  useEffect(() => {
    if (!marked) return undefined;
    const timer = setTimeout(() => setMarked(null), MARKED_FOR);
    return () => clearTimeout(timer);
  }, [marked]);

  const decide = async (r, verb) => {
    try {
      await api("POST", `/api/requests/${r.id}/${verb}`);
    } catch (e) {
      toast.danger(`Couldn't ${verb} ${titleOf(r)}`, { description: e.message, timeout: 10000 });
    }
    load();
  };

  // Allow all or Deny all: every row shown, so one filed since is never decided unseen; Allow all leaves out the
  // settings requests that widen anything, for the owner to open and allow one by one
  const allowable = pendingRows?.filter(allowedWithAll) ?? null;
  const decideAll = async (verb) => {
    const rows = verb === "allow" ? allowable : pendingRows;
    const left = pendingRows.length - rows.length;
    setBusy(verb);
    try {
      const d = await api("POST", `/api/requests/${verb}`, { ids: rows.map((r) => r.id) });
      if (verb === "allow") {
        const description =
          left === 1
            ? "A settings request widens what agents may do: allow it on its own."
            : left > 1
              ? `${left} settings requests widen what agents may do: allow each on its own.`
              : undefined;
        toast.success(`Allowed ${d.allowed}`, description ? { description, timeout: 10000 } : undefined);
      }
      for (const f of d.failed) {
        const r = rows.find((x) => x.id === f.id);
        toast.danger(`Couldn't ${verb} ${titleOf(r)}`, { description: sentenceOf(f.error), timeout: 10000 });
      }
    } catch (e) {
      toast.danger(`Couldn't ${verb} the requests`, { description: e.message, timeout: 10000 });
    }
    setBusy(null);
    load();
  };

  const listProps = { handle, name: project ? projectName(project) : handle, marked, onDecide: decide };
  // outside a project, the projects that have requests of their own, each a link to its Requests view
  const asking = handle ? [] : (projects ?? []).filter((p) => p.pendingRequests > 0);
  return (
    <>
      <Chrome />
      <main className="list-column flex flex-col gap-8 px-4 pt-6 pb-24 lg:px-8">
        {state !== "live" && (
          <Banners>
            <LiveAlert state={state} />
          </Banners>
        )}
        <div className="flex flex-col gap-2">
          {/* HeroUI's h2 size on the page's h1 */}
          <Typography.Heading level={1} className="text-3xl">
            Requests
          </Typography.Heading>
          <Typography.Paragraph size="sm" color="muted">
            What agents asked you to allow, the newest first.
          </Typography.Paragraph>
          {asking.length > 0 && (
            <Typography.Paragraph size="sm" color="muted">
              {"Projects have requests of their own: "}
              {asking.map((p, i) => (
                <span key={p.handle}>
                  {i > 0 && ", "}
                  <Link href={projectUrl(p.handle, "requests")} className="text-sm">{`${projectName(p)} · ${p.pendingRequests}`}</Link>
                </span>
              ))}
            </Typography.Paragraph>
          )}
        </div>
        {/* a failed load, first or later, in place of earlier rows, which might have been decided since */}
        {error ? (
          <StateCard icon={TriangleExclamation} tone="danger" title="Couldn't load the requests" description={error}>
            <Button size="sm" variant="secondary" onPress={load}>
              Try again
            </Button>
          </StateCard>
        ) : (
          <Tabs selectedKey={tab} onSelectionChange={onTab}>
            {/* Allow all and Deny all at the tab line's right, under the tabs on a narrow screen */}
            <div className="flex flex-wrap items-center justify-between gap-3">
              <Tabs.ListContainer className="max-w-full">
                <Tabs.List aria-label="Requests">
                  <Tabs.Tab id="pending" className="w-auto gap-2">
                    Pending
                    <Count n={pendingRows?.length} />
                    <Tabs.Indicator />
                  </Tabs.Tab>
                  <Tabs.Tab id="decided" className="w-auto gap-2">
                    Decided
                    <Tabs.Indicator />
                  </Tabs.Tab>
                </Tabs.List>
              </Tabs.ListContainer>
              {tab === "pending" && (
                <div className="flex gap-2">
                  <Button size="sm" variant="secondary" isDisabled={!pendingRows?.length} isPending={busy === "deny"} onPress={() => decideAll("deny")}>
                    {pending("Deny all")}
                  </Button>
                  <Button size="sm" isDisabled={!allowable?.length} isPending={busy === "allow"} onPress={() => decideAll("allow")}>
                    {pending("Allow all")}
                  </Button>
                </div>
              )}
            </div>
            <Tabs.Panel id="pending" className="mt-6 p-0">
              <RequestList rows={pendingRows} {...listProps}>
                <StateCard icon={Tray} title="No requests" description="When an agent asks for something only you may do, it shows up here." />
              </RequestList>
            </Tabs.Panel>
            <Tabs.Panel id="decided" className="mt-6 p-0">
              <RequestList rows={decidedRows} {...listProps}>
                <StateCard icon={Tray} title="No decided requests yet" />
              </RequestList>
            </Tabs.Panel>
          </Tabs>
        )}
      </main>
    </>
  );
}

// A tab's requests, skeleton rows while they load (rows null), or its empty state (children) when there are none: in
// a project (handle), its own under its name, then the machine's (no project) under "Local machine", each part only
// when it has any; outside one, the machine's under "Local machine".
function RequestList({ rows, handle, name, marked, onDecide, children }) {
  if (!rows) return <LoadingRows />;
  if (rows.length === 0) return children;
  const parts = [
    [handle, name, rows.filter((r) => handle && r.project === handle)],
    ["", "Local machine", rows.filter((r) => !r.project)],
  ].filter(([, , list]) => list.length > 0);
  return (
    <div className="flex flex-col gap-6">
      {parts.map(([key, title, list]) => (
        <section key={key} aria-label={title} className="flex flex-col gap-2">
          <Typography.Heading level={2} className="text-sm font-medium text-muted">
            {title}
          </Typography.Heading>
          <ul className="flex flex-col divide-y divide-separator">
            {list.map((r) => (
              <RequestRow key={r.id} r={r} marked={marked === anchorOf(r.id)} onDecide={onDecide} />
            ))}
          </ul>
        </section>
      ))}
    </div>
  );
}

// A request: what it does, what changed since a request it replaced, a look's details (with what a replace changes is
// now, or once allowed was) and files, whether a folder's later builds are used without asking (not on a denied row), an
// import's counts, problems and job (kept as history), an assets request's entry counts and merges, the reason, who asked
// and when; Deny and Allow, or, decided, the decision.
function RequestRow({ r, marked, onDecide }) {
  const [busy, setBusy] = useState(null);
  const title = titleOf(r);
  const replaced = replacedWords(r);
  const details = detailsOf(r);
  const now = nowOf(r);
  const nowWord = r.status === "allowed" ? "Was" : "Now";
  const files = r.look?.files ?? [];
  const merges = mergesOf(r);
  const press = async (verb) => {
    setBusy(verb);
    await onDecide(r, verb);
    setBusy(null);
  };
  // its text on the column's edges, the marked box reaching 12 px past them, between the separators
  return (
    <li id={anchorOf(r.id)} className="scroll-mt-[calc(var(--spiffa-sticky-h)+1rem)] py-1">
      <div className={`-mx-3 flex flex-col gap-3 rounded-2xl px-3 py-3 transition-colors sm:flex-row sm:items-start ${marked ? "bg-default" : ""}`}>
        <div className="flex min-w-0 flex-1 flex-col gap-2">
          <span className="text-sm font-medium">{title}</span>
          {replaced && <span className="text-xs text-warning">{replaced}</span>}
          {r.settings && <SettingsRequest id={r.id} ask={r.settings} />}
          {details.length > 0 && (
            <dl className="grid grid-cols-[auto_minmax(0,1fr)] gap-x-4 gap-y-1">
              {details.map(([label, value]) => (
                <div key={label} className="contents">
                  <dt className="text-xs text-muted">{label}</dt>
                  <dd className="font-mono text-xs wrap-anywhere">
                    {label === "Build" && value !== "none" ? <Typography.Code className="text-xs">{value}</Typography.Code> : value}
                    {now[label] !== undefined && (
                      <span className="block font-sans text-muted">
                        {`${nowWord} `}
                        <span className="font-mono">{now[label]}</span>
                      </span>
                    )}
                  </dd>
                </div>
              ))}
            </dl>
          )}
          {/* a decided request has let go of its files, so only a pending one links them */}
          {files.length > 0 && (
            <ul className="flex flex-col gap-1">
              {files.map((f) => (
                <li key={f.path} className="flex items-baseline gap-2 text-xs">
                  {r.status === "pending" ? (
                    <Link href={blobUrl(f.hash, f.path)} className="font-mono text-xs wrap-anywhere">
                      {f.path}
                    </Link>
                  ) : (
                    <span className="font-mono wrap-anywhere">{f.path}</span>
                  )}
                  <span className="text-muted tabular-nums">{bytes(f.size)}</span>
                </li>
              ))}
            </ul>
          )}
          {buildsLater(r) && r.status !== "denied" && <span className="text-xs text-muted">Later builds of this folder are used without asking.</span>}
          {merges.length > 0 && (
            <div className="flex flex-col gap-1">
              <span className="text-xs text-muted">Merged into one entry each:</span>
              <ul className="flex flex-col gap-1">
                {merges.map((m) => (
                  <li key={m} className="font-mono text-xs wrap-anywhere">
                    {m}
                  </li>
                ))}
              </ul>
            </div>
          )}
          {r.reason && (
            <Typography.Paragraph size="sm" color="muted">
              {r.reason}
            </Typography.Paragraph>
          )}
          <span className="text-xs text-muted">
            {`${r.agentName} · `}
            <When iso={r.created} />
          </span>
        </div>
        {r.status === "pending" ? (
          <div className="flex shrink-0 items-center gap-2">
            <Button size="sm" variant="secondary" aria-label={`Deny ${title}`} isPending={busy === "deny"} onPress={() => press("deny")}>
              {pending("Deny")}
            </Button>
            <Button size="sm" aria-label={`Allow ${title}`} isPending={busy === "allow"} onPress={() => press("allow")}>
              {pending("Allow")}
            </Button>
          </div>
        ) : (
          <div className="flex shrink-0 flex-col items-start gap-1 sm:items-end">
            <Chip size="sm" variant="soft" color={r.status === "allowed" ? "success" : "default"}>
              {r.status === "allowed" ? "Allowed" : "Denied"}
            </Chip>
            <span className="text-xs text-muted">
              {`by ${r.decidedBy} · `}
              <When iso={r.decided} />
            </span>
          </div>
        )}
      </div>
    </li>
  );
}

function LoadingRows() {
  return (
    <ul className="flex flex-col divide-y divide-separator" aria-busy>
      {[0, 1].map((i) => (
        <li key={i} className="flex flex-col gap-2 py-4">
          <Skeleton className="h-4 w-64 max-w-full rounded-lg" />
          <Skeleton className="h-3 w-40 max-w-full rounded-lg" />
        </li>
      ))}
    </ul>
  );
}
