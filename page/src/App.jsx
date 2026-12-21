import { lazy, Suspense, useEffect, useState } from "react";
import Assets from "./Assets.jsx";
import Asset from "./Asset.jsx";
import Devices from "./Devices.jsx";
import Pair from "./Pair.jsx";
import Requests from "./Requests.jsx";
import Projects from "./Projects.jsx";
import ProjectSettings from "./ProjectSettings.jsx";
import { REMOTE_ACCESS_DOC } from "./about.js";
import { api } from "./api.js";
import { currentHandle, lastHandle, projectUrl, rememberHandle } from "./project.js";
import { captureMode } from "./viewer/automation.js";

// a version in the 3D viewer alone, for capture mode: the page's 3D chunk
const Capture = lazy(() => import("./views/Model.jsx").then((m) => ({ default: m.Capture })));

// the documentation, with the Markdown view it needs
const Docs = lazy(() => import("./Docs.jsx"));

// The page's screen for an address (ui-spec.md sections 3 and 39). An address in a project, /p/<handle>/…, shows the
// project's assets, an asset of it, its requests or its settings. An asset's address reads from its end: a slug may
// hold "/" but never a part "v" followed by a number, so a trailing /v/<n> is always the version; /p/-/a/<slug> is an
// asset in no project (/a/<slug> its old address, which the server leads there), and /assets lists those (No project in the project list). / opens the project used last on this device
// (Home).
function route(path) {
  const inProject = path.match(/^\/p\/[^/]+(\/.*)?$/);
  const rest = inProject ? (inProject[1] ?? "/") : path;
  const asset = rest.match(/^\/a\/(.+?)(?:\/v\/(\d+))?\/?$/);
  if (asset) return { screen: "asset", slug: asset[1], version: asset[2] ? Number(asset[2]) : null };
  if (rest === "/requests") return { screen: "requests" };
  if (inProject && rest === "/settings") return { screen: "settings" };
  if (inProject || path === "/assets") return { screen: "assets" };
  if (path === "/devices") return { screen: "devices" };
  if (path === REMOTE_ACCESS_DOC) return { screen: "docs" };
  if (path === "/pair") return { screen: "pair" };
  if (path === "/projects") return { screen: "projects" };
  return { screen: "home" };
}

// / goes, in place, to the project used last on this device while the project list still lists it, else to the list;
// onGo(path) hears where (a child's effect runs before App listens for popstate)
function Home({ onGo }) {
  useEffect(() => {
    let live = true;
    const go = (to) => {
      if (!live) return;
      history.replaceState(null, "", to);
      onGo(to);
    };
    const last = lastHandle();
    if (!last) {
      go("/projects");
      return undefined;
    }
    api("GET", "/api/projects?listed=1").then(
      (list) => go(list.some((p) => p.handle === last) ? projectUrl(last) : "/projects"),
      () => go("/projects"),
    );
    return () => {
      live = false;
    };
  }, [onGo]);
  return null;
}

export default function App() {
  const [path, setPath] = useState(location.pathname);
  useEffect(() => {
    const onPop = () => setPath(location.pathname);
    addEventListener("popstate", onPop);
    return () => removeEventListener("popstate", onPop);
  }, []);
  const at = route(path);
  const handle = currentHandle();
  // the project shown is the one used last on this device
  useEffect(() => {
    if (handle) rememberHandle(handle);
  }, [handle]);
  // capture mode (ui-spec.md section 18): the canvas alone, with no chrome
  if (at.screen === "asset" && at.version && captureMode(location.search)) {
    return (
      <Suspense fallback={null}>
        <Capture slug={at.slug} n={at.version} />
      </Suspense>
    );
  }
  if (at.screen === "asset") return <Asset key={`${handle}/${at.slug}`} slug={at.slug} version={at.version} />;
  if (at.screen === "devices") return <Devices />;
  if (at.screen === "docs") {
    return (
      <Suspense fallback={null}>
        <Docs />
      </Suspense>
    );
  }
  if (at.screen === "pair") return <Pair />;
  if (at.screen === "requests") return <Requests key={handle} />;
  if (at.screen === "settings") return <ProjectSettings key={handle} />;
  if (at.screen === "projects") return <Projects />;
  if (at.screen === "home") return <Home onGo={setPath} />;
  return <Assets key={handle} />;
}
