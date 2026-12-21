import { useCallback, useEffect, useRef, useState } from "react";
import { Button, Chip, Link, Skeleton, Typography } from "@heroui/react";
import { Folder, TriangleExclamation } from "@gravity-ui/icons";
import Chrome, { Banners, LiveAlert } from "./Chrome.jsx";
import { StateCard } from "./ui.jsx";
import { useLive } from "./live.js";
import { api, fmt, NAME, relativeTime } from "./api.js";
import { NO_PROJECT, projectUrl } from "./project.js";
import { projectName } from "./ProjectSwitcher.jsx";

// events this close together reload the list once
const RELOAD_AFTER = 150;

// The project list (/projects, ui-spec.md section 40): every project Spiffa lists, the one changed last first, with what
// waits for the owner in each. With ?slug=, an old link's asset that several projects have: only those, each opening
// its asset there, and No project when an asset in no project has the slug too, opening it at /p/-/a/<slug>.
export default function Projects() {
  const [slug] = useState(() => new URLSearchParams(location.search).get("slug") ?? "");
  const [list, setList] = useState(null);
  // the assets in no project that are not archived, and those of them waiting for the owner; null when there are none
  const [none, setNone] = useState(null);
  // with ?slug=, the asset in no project of that slug; null when there is none
  const [loose, setLoose] = useState(null);
  const [error, setError] = useState(null);
  const request = useRef(0);
  const reload = useRef(null);

  const load = useCallback(() => {
    const n = ++request.current;
    const assets = (filter) => (slug ? Promise.resolve([]) : api("GET", `/api/assets?noProject=1${filter}`));
    const loneAsset = slugPath(slug)
      ? api("GET", `/api/assets/${slugPath(slug)}?project=${NO_PROJECT}`).catch((e) => (e.status === 404 ? null : Promise.reject(e)))
      : Promise.resolve(null);
    Promise.all([
      api("GET", `/api/projects?listed=1${slug ? `&slug=${encodeURIComponent(slug)}` : ""}`),
      assets(""),
      assets("&waiting=1"),
      loneAsset,
    ]).then(
      ([next, all, waiting, lone]) => {
        if (n !== request.current) return;
        setList(next);
        setNone(all.length > 0 ? { assets: all.length, waiting: waiting.length } : null);
        setLoose(lone);
        setError(null);
      },
      (e) => n === request.current && setError(e.message),
    );
  }, [slug]);

  const { state } = useLive({}, () => {
    reload.current ??= setTimeout(() => {
      reload.current = null;
      load();
    }, RELOAD_AFTER);
  });
  useEffect(() => () => clearTimeout(reload.current), []);
  useEffect(() => {
    document.title = `Projects · ${NAME}`;
    load();
  }, [load]);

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
          <Typography.Heading level={1} className="text-3xl wrap-anywhere">
            {slug ? `${slug} is in several projects` : "Projects"}
          </Typography.Heading>
          <Typography.Paragraph size="sm" color="muted">
            {slug ? "Choose the project whose asset you meant." : "Each repository whose agents publish here, the one changed last first."}
          </Typography.Paragraph>
        </div>
        {error ? (
          <StateCard icon={TriangleExclamation} tone="danger" title="Couldn't load the projects" description={error}>
            <Button size="sm" variant="secondary" onPress={load}>
              Try again
            </Button>
          </StateCard>
        ) : list === null ? (
          <ul className="flex flex-col divide-y divide-separator" aria-busy>
            {[0, 1].map((i) => (
              <li key={i} className="flex flex-col gap-2 py-4">
                <Skeleton className="h-4 w-48 max-w-full rounded-lg" />
                <Skeleton className="h-3 w-64 max-w-full rounded-lg" />
              </li>
            ))}
          </ul>
        ) : list.length === 0 && !none && !loose ? (
          <StateCard
            icon={Folder}
            title={slug ? `No project has ${slug}` : "No projects yet"}
            description={slug ? undefined : `Run spiffa open in a repository, or tell your agent “let's review this in ${NAME}”.`}
          />
        ) : (
          <ul className="flex flex-col divide-y divide-separator">
            {list.map((p) => (
              <ProjectRow key={p.handle} p={p} href={projectUrl(p.handle, slug ? `a/${slug}` : "")} />
            ))}
            {none && <NoProjectRow none={none} />}
            {loose && <LooseAssetRow asset={loose} slug={slug} />}
          </ul>
        )}
      </main>
    </>
  );
}

// A project: its name, a link (the project it opens becomes the one used last), with its handle and when one of its
// assets was last active, and what waits for the owner in it, its threads and its pending requests
function ProjectRow({ p, href }) {
  return (
    <li className="flex flex-col gap-3 py-4 sm:flex-row sm:items-center">
      <div className="flex min-w-0 flex-1 flex-col gap-1">
        <Link href={href} className="self-start text-sm font-medium">
          {projectName(p)}
        </Link>
        <span className="text-xs text-muted">
          {[p.name && p.name !== p.handle && p.handle, p.changed ? `Changed ${relativeTime(p.changed)}` : "No assets yet"].filter(Boolean).join(" · ")}
        </span>
      </div>
      <div className="flex shrink-0 flex-wrap items-center gap-2">
        <Chip size="sm" variant="soft" color={p.awaitingOwner > 0 ? "accent" : "default"}>
          {`${fmt(p.awaitingOwner)} waiting for you`}
        </Chip>
        {p.pendingRequests > 0 && (
          <Link href={projectUrl(p.handle, "requests")} className="text-xs">
            {p.pendingRequests === 1 ? "1 request" : `${fmt(p.pendingRequests)} requests`}
          </Link>
        )}
      </div>
    </li>
  );
}

// No project, last: the assets in no project, such as the owner's uploads, which no project lists, a link to /assets
function NoProjectRow({ none }) {
  return (
    <li className="flex flex-col gap-3 py-4 sm:flex-row sm:items-center">
      <div className="flex min-w-0 flex-1 flex-col gap-1">
        <Link href="/assets" className="self-start text-sm font-medium">
          No project
        </Link>
        <span className="text-xs text-muted">{none.assets === 1 ? "1 asset" : `${fmt(none.assets)} assets`}</span>
      </div>
      <div className="flex shrink-0 flex-wrap items-center gap-2">
        <Chip size="sm" variant="soft" color={none.waiting > 0 ? "accent" : "default"}>
          {`${fmt(none.waiting)} waiting for you`}
        </Chip>
      </div>
    </li>
  );
}

// ?slug= comes from the address: a slug as the server's store.CheckSlug takes one (lowercase letters, digits and `._-`
// in parts that start with a letter or digit, so never `..`), which needs no escaping, else null
const slugPath = (slug) => (/^[a-z0-9][a-z0-9._-]*(\/[a-z0-9][a-z0-9._-]*)*$/.test(slug) ? slug : null);

// With ?slug=, No project, last: the asset in no project that has the slug too, such as an upload, a link to its page
// among the assets in no project, /p/-/a/<slug>
function LooseAssetRow({ asset, slug }) {
  return (
    <li className="flex flex-col gap-1 py-4">
      <Link href={projectUrl(NO_PROJECT, `a/${slugPath(slug)}`)} className="self-start text-sm font-medium">
        No project
      </Link>
      <span className="text-xs text-muted">{asset.name}</span>
    </li>
  );
}
