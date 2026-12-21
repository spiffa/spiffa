import { useEffect, useState } from "react";
import { Alert, Button, Modal, Spinner } from "@heroui/react";
import { sentence } from "../api.js";
import { AlertActions } from "../ui.jsx";
import { argWords, lookName } from "./profile-choice.js";

// The Alert above the canvas while the chosen look has no build to draw (ui-spec.md section 18, "States"), and the
// canvas draws Three.js meanwhile: the look being built, the build that failed with its log and Use Three.js, or no
// build yet with Build for a profile Spiffa builds. A build is named by its arguments, never by a game commit. In the
// viewer's flex column an Alert's content would take the whole Alert's height (HeroUI's h-full) and push its wrapped
// buttons out under it: the content keeps its own height (h-auto).

// how many of the log's last lines Show log shows
const LOG_LINES = 200;

// the build's log at url in a Modal, its last LOG_LINES lines in monospace
function LogModal({ url, onClose }) {
  const [log, setLog] = useState(null);
  useEffect(() => {
    let live = true;
    fetch(url)
      .then((res) => (res.ok ? res.text() : Promise.reject(new Error(`HTTP ${res.status}`))))
      .then(
        (text) => live && setLog(text.trimEnd().split("\n").slice(-LOG_LINES).join("\n")),
        (e) => live && setLog(`Couldn't read the log: ${sentence(e.message)}`),
      );
    return () => {
      live = false;
    };
  }, [url]);
  return (
    <Modal.Backdrop isOpen onOpenChange={(open) => !open && onClose()}>
      <Modal.Container size="lg" scroll="inside">
        <Modal.Dialog aria-label="The build's log">
          <Modal.CloseTrigger />
          <Modal.Header>
            <Modal.Heading>The build's log</Modal.Heading>
          </Modal.Header>
          <Modal.Body>
            <pre className="font-mono text-xs break-all whitespace-pre-wrap">{log ?? "Loading…"}</pre>
          </Modal.Body>
        </Modal.Dialog>
      </Modal.Container>
    </Modal.Backdrop>
  );
}

// The state of panel A while its look has no build to draw (docs/automation.md, Panel states), with the Alert's title:
// {state: 'building' | 'build-failed' | 'no-build', title}, or null while it has one (or is Three.js). `look` is
// viewer/look.js useLook's.
export function buildState({ state, profile, build }) {
  if (!profile) return null;
  const args = argWords(build?.args);
  // "the Game look (copy main)": the look, and the build's arguments when it has any
  const what = `the ${lookName(profile)}${args ? ` (${args})` : ""}`;
  if (state === "queued" || state === "running") return { state: "building", title: `Building ${what}` };
  if (state === "failed") return { state: "build-failed", title: `Couldn't build ${what}` };
  if (state === "none") return { state: "no-build", title: `The ${lookName(profile)} has no build yet` };
  return null;
}

// `look` is viewer/look.js useLook's; onThree() draws Three.js in its place (Use Three.js)
export default function BuildAlert({ look, onThree }) {
  const [logOpen, setLogOpen] = useState(false);
  const [asking, setAsking] = useState(false);
  const shown = buildState(look);
  if (!shown) return null;
  const { profile, build } = look;
  if (shown.state === "building") {
    return (
      <Alert status="accent" role="status">
        <Alert.Indicator>
          <Spinner size="sm" color="current" />
        </Alert.Indicator>
        <Alert.Content>
          <Alert.Title>{shown.title}</Alert.Title>
          <Alert.Description>The view is in Three.js until it is built.</Alert.Description>
        </Alert.Content>
      </Alert>
    );
  }
  if (shown.state === "build-failed") {
    return (
      <Alert status="danger" role="alert" className="flex-wrap">
        <Alert.Indicator />
        <Alert.Content className="h-auto basis-0">
          <Alert.Title>{shown.title}</Alert.Title>
          <Alert.Description>{sentence(build.error || "The build failed")}</Alert.Description>
        </Alert.Content>
        <AlertActions>
          {build.logUrl && (
            <Button size="sm" variant="secondary" onPress={() => setLogOpen(true)}>
              Show log
            </Button>
          )}
          <Button size="sm" variant="secondary" onPress={onThree}>
            Use Three.js
          </Button>
        </AlertActions>
        {logOpen && <LogModal url={build.logUrl} onClose={() => setLogOpen(false)} />}
      </Alert>
    );
  }
  const start = async () => {
    setAsking(true);
    await look.startBuild();
    setAsking(false);
  };
  // no build yet: Build for a profile Spiffa builds, never for a prebuilt one
  return (
    <Alert status="accent" role="status" className="flex-wrap">
      <Alert.Indicator />
      <Alert.Content className="h-auto basis-0">
        <Alert.Title>{shown.title}</Alert.Title>
        <Alert.Description>
          {profile.buildable ? "The view is in Three.js until it is built." : "The view is in Three.js: record a build of it with spiffa profile record."}
        </Alert.Description>
      </Alert.Content>
      {profile.buildable && (
        <AlertActions>
          <Button size="sm" isPending={asking} onPress={start}>
            Build
          </Button>
        </AlertActions>
      )}
    </Alert>
  );
}
