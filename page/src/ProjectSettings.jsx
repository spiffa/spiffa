import { useCallback, useEffect, useRef, useState } from "react";
import { Alert, Button, Link, Skeleton, Typography } from "@heroui/react";
import { TriangleExclamation } from "@gravity-ui/icons";
import Chrome from "./Chrome.jsx";
import { StateCard } from "./ui.jsx";
import { api, NAME, relativeTime } from "./api.js";
import { currentHandle, projectUrl } from "./project.js";
import { anchorOf } from "./requests.js";
import { projectName } from "./ProjectSwitcher.jsx";

// The project's settings page (/p/<handle>/settings, ui-spec.md section 41): its approved spiffa.json and what it gives,
// the folders agents may publish from, why the spiffa.json at HEAD cannot be read, and the change waiting for the owner.
export default function ProjectSettings() {
  const handle = currentHandle();
  const [project, setProject] = useState(undefined);
  const [error, setError] = useState(null);
  const request = useRef(0);
  const load = useCallback(() => {
    const n = ++request.current;
    api("GET", "/api/projects").then(
      (list) => {
        if (n !== request.current) return;
        setProject(list.find((p) => p.handle === handle) ?? null);
        setError(null);
      },
      (e) => n === request.current && setError(e.message),
    );
  }, [handle]);
  useEffect(load, [load]);
  useEffect(() => {
    document.title = `Settings · ${project ? projectName(project) : handle} · ${NAME}`;
  }, [project, handle]);

  return (
    <>
      <Chrome />
      <main className="list-column flex flex-col gap-8 px-4 pt-6 pb-24 lg:px-8">
        <div className="flex flex-col gap-2">
          {/* HeroUI's h2 size on the page's h1 */}
          <Typography.Heading level={1} className="text-3xl">
            Settings
          </Typography.Heading>
          <Typography.Paragraph size="sm" color="muted">
            What the spiffa.json you approved gives this project.
          </Typography.Paragraph>
        </div>
        {error ? (
          <StateCard icon={TriangleExclamation} tone="danger" title="Couldn't load the settings" description={error}>
            <Button size="sm" variant="secondary" onPress={load}>
              Try again
            </Button>
          </StateCard>
        ) : project === undefined ? (
          <div className="flex flex-col gap-3" aria-busy>
            <Skeleton className="h-4 w-64 max-w-full rounded-lg" />
            <Skeleton className="h-24 w-full rounded-lg" />
          </div>
        ) : project === null ? (
          <StateCard icon={TriangleExclamation} title={`No project ${handle}`} />
        ) : (
          <Settings project={project} />
        )}
      </main>
    </>
  );
}

// a part of the page: a small heading and what it holds
function Part({ title, children }) {
  return (
    <section aria-label={title} className="flex flex-col gap-2">
      <Typography.Heading level={2} className="text-sm font-medium text-muted">
        {title}
      </Typography.Heading>
      {children}
    </section>
  );
}

// a list of names or folders in mono, "None" for none
function Names({ values }) {
  if (!values?.length) return <span className="text-sm text-muted">None</span>;
  return (
    <ul className="flex flex-col gap-1">
      {values.map((v) => (
        <li key={v} className="font-mono text-xs wrap-anywhere">
          {v}
        </li>
      ))}
    </ul>
  );
}

const TEXT = "overflow-x-auto rounded-xl bg-default p-3 font-mono text-xs whitespace-pre-wrap wrap-anywhere";

// The approved settings of `project` (api.Project), its settings error and its pending settings request. The folders
// agents may publish from are its checkouts and the roots its settings give.
function Settings({ project }) {
  const s = project.settings;
  const folders = [...new Set([...project.checkouts.map((c) => c.folder), ...(s?.roots ?? [])])];
  return (
    <>
      {project.settingsError && (
        <Alert status="danger">
          <Alert.Indicator />
          <Alert.Content>
            <Alert.Title>The spiffa.json at HEAD can't be used</Alert.Title>
            <Alert.Description>{project.settingsError}</Alert.Description>
          </Alert.Content>
        </Alert>
      )}
      {project.settingsRequest && (
        <Alert status="accent">
          <Alert.Indicator />
          <Alert.Content>
            <Alert.Title>A change of these settings waits for you</Alert.Title>
            <Alert.Description>
              <Link href={`${projectUrl(project.handle, "requests")}#${anchorOf(project.settingsRequest)}`}>See the request</Link>
            </Alert.Description>
          </Alert.Content>
        </Alert>
      )}
      <Part title="spiffa.json">
        {s ? (
          <>
            <span className="text-xs text-muted">{`Approved ${relativeTime(s.approved)} by ${s.approvedBy}`}</span>
            <pre className={TEXT}>{s.file}</pre>
          </>
        ) : (
          <span className="text-sm text-muted">None approved: the project has the default settings.</span>
        )}
      </Part>
      <Part title="Folders agents may publish from">
        <Names values={folders} />
      </Part>
      <Part title="Scene styles">
        <Names values={s?.sceneStyles} />
      </Part>
      <Part title="Profiles">
        <Names values={s?.profiles} />
      </Part>
      <Part title="Guide">{s?.guide ? <pre className={TEXT}>{s.guide}</pre> : <span className="text-sm text-muted">None</span>}</Part>
    </>
  );
}
