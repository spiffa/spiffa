import { useEffect, useRef, useState, useSyncExternalStore } from "react";
import { Alert, buttonVariants, Link, Spinner, ToggleButton, ToggleButtonGroup, Tooltip, useTheme } from "@heroui/react";
import { Display, Moon, Smartphone, Sun } from "@gravity-ui/icons";
import { api, NAME } from "./api.js";
import { currentHandle } from "./project.js";
import ProjectSwitcher from "./ProjectSwitcher.jsx";

const THEMES = [
  ["dark", "Dark", Moon],
  ["light", "Light", Sun],
  ["system", "System", Display],
];

// HeroUI's theme controller: one per page, here in the header. The page's <head> applied the same choice before the first paint.
function ThemeSwitch() {
  const { theme, setTheme } = useTheme("dark");
  return (
    <ToggleButtonGroup
      aria-label="Theme"
      size="sm"
      selectionMode="single"
      disallowEmptySelection
      selectedKeys={[theme]}
      onSelectionChange={(keys) => {
        const [next] = [...keys];
        if (next) setTheme(next);
      }}
    >
      {THEMES.map(([id, label, Icon], i) => (
        <Tooltip key={id} delay={300}>
          <ToggleButton id={id} isIconOnly aria-label={label}>
            {i > 0 && <ToggleButtonGroup.Separator />}
            <Icon aria-hidden />
          </ToggleButton>
          <Tooltip.Content>{label}</Tooltip.Content>
        </Tooltip>
      ))}
    </ToggleButtonGroup>
  );
}

// The server's health (GET /api/health), asked once per page load: {local, uploadMax, …} locally, only {ok, version,
// uploadMax, remote: {mode, stable}} remotely; null when it could not be read, which the next reader asks again.
let asked = null;
// the answer, once it came: undefined until then
let known;
export function readHealth() {
  asked ??= api("GET", "/api/health").then(
    (h) => {
      noteRemote(h);
      return (known = h);
    },
    () => {
      asked = null;
      return (known = null);
    },
  );
  return asked;
}

// The health answer for a component: undefined until it comes (and while `ask` is false), null when there is none.
export function useHealth(ask = true) {
  const [health, setHealth] = useState(() => (ask ? known : undefined));
  useEffect(() => {
    if (!ask) return undefined;
    let live = true;
    readHealth().then((h) => live && setHealth(h));
    return () => {
      live = false;
    };
  }, [ask]);
  return health;
}

// Whether the page is on the local listener, where the owner's Devices screen is and the 3D viewer loads originals: the
// remote listener's health never says `local`, so anything but `local: true` is remote access (never
// location.hostname, which is 127.0.0.1 on both in a test). Read from useHealth, unless `ask` is false; null until the
// answer comes, and false when there is none.
export function useLocal(ask = true) {
  const health = useHealth(ask);
  return health === undefined ? null : health?.local === true;
}

// Whether remote access is on, as the last health read by this page says: the header's, Devices' own, which reads it more
// often, or its first. Only local health says what it needs to.
let remoteOn = false;
const remoteListeners = new Set();
export function noteRemote(health) {
  const on = health?.local === true && Boolean(health.remote) && health.remote.mode !== "off";
  if (on === remoteOn) return;
  remoteOn = on;
  for (const listener of remoteListeners) listener();
}
const subscribeRemote = (listener) => {
  remoteListeners.add(listener);
  return () => remoteListeners.delete(listener);
};

// how often the header reads health again, locally, while the page is on screen: remote access may be turned on or off in
// another tab, or a terminal
const REMOTE_POLL = 30000;

function useRemoteOn() {
  useEffect(() => {
    const read = () => document.visibilityState === "visible" && api("GET", "/api/health").then(noteRemote, () => {});
    const timer = setInterval(read, REMOTE_POLL);
    document.addEventListener("visibilitychange", read);
    return () => {
      clearInterval(timer);
      document.removeEventListener("visibilitychange", read);
    };
  }, []);
  return useSyncExternalStore(subscribeRemote, () => remoteOn);
}

// the owner's Devices screen, locally, with a dot and in its name for as long as remote access is on, so that nobody's
// Spiffa is open to the internet unseen
function DevicesLink() {
  const on = useRemoteOn();
  const name = on ? "Devices: remote access is on" : "Devices";
  return (
    <Tooltip delay={300}>
      <Link href="/devices" aria-label={name} className={`${buttonVariants({ variant: "ghost", size: "sm", isIconOnly: true })} relative no-underline`}>
        <Smartphone aria-hidden />
        {on && <span className="absolute top-1 right-1 size-2 rounded-full bg-success-soft-foreground ring-2 ring-background" aria-hidden data-remote-on />}
      </Link>
      <Tooltip.Content>{name}</Tooltip.Content>
    </Tooltip>
  );
}

// The sticky header. File headers stick right under it and the banners. `devices` false leaves out the Devices link
// and its health check, for the pairing screen, which an unpaired device opens before it may ask anything. In a
// project, the project switcher follows the name (ui-spec.md section 39).
export default function Chrome({ start, context, devices = true }) {
  const isLocal = useLocal(devices);
  const handle = currentHandle();
  return (
    <header className="sticky top-0 z-30 flex h-(--spiffa-topbar-h) items-center gap-3 bg-background px-4 lg:px-6">
      {start}
      {/* on the side panel's text edge */}
      <Link href="/" className="text-base font-semibold tracking-tight no-underline lg:ms-2">
        {NAME}
      </Link>
      {handle && <ProjectSwitcher handle={handle} />}
      {context}
      <div className="ms-auto flex items-center gap-2">
        {isLocal && <DevicesLink />}
        <ThemeSwitch />
      </div>
    </header>
  );
}

// Banners (a newer version, live updates off) stuck at the top of the content column, so the side panel stays put.
// Their height goes to `--spiffa-banners-h`, so file headers stick under them.
export function Banners({ children }) {
  const ref = useRef(null);
  useEffect(() => {
    const root = document.documentElement.style;
    const observer = new ResizeObserver(([entry]) => root.setProperty("--spiffa-banners-h", `${entry.target.offsetHeight}px`));
    observer.observe(ref.current);
    return () => {
      observer.disconnect();
      root.removeProperty("--spiffa-banners-h");
    };
  }, []);
  return (
    <div ref={ref} className="sticky top-(--spiffa-topbar-h) z-20 flex flex-col gap-2 bg-background pb-3">
      {children}
    </div>
  );
}

// what the banner says in each state off live (live.js)
const LIVE_TITLES = {
  polling: "Live updates are paused",
  down: `Can't reach the ${NAME} server`,
  failing: `The ${NAME} server answered with an error`,
};

// The banner while live updates are off (live.js state): polling every 4 seconds, the server out of reach, or the
// server answering the polls with an error.
export function LiveAlert({ state }) {
  return (
    <Alert status="warning">
      <Alert.Indicator>
        <Spinner size="sm" color="warning" />
      </Alert.Indicator>
      <Alert.Content>
        <Alert.Title>{LIVE_TITLES[state]}</Alert.Title>
        <Alert.Description>Retrying every 4 seconds.</Alert.Description>
      </Alert.Content>
    </Alert>
  );
}
