import { Fragment, useCallback, useEffect, useRef, useState } from "react";
import { Alert, AlertDialog, Button, Card, ProgressBar, Skeleton, Typography } from "@heroui/react";
import { Globe } from "@gravity-ui/icons";
import { pending } from "./ui.jsx";
import { REMOTE_ACCESS_DOC } from "./about.js";
import { api, bytes, sentence } from "./api.js";

// Remote access turned on and off in Devices (ui-spec.md section 15), by a Cloudflare quick tunnel that Spiffa sets up.

const POLL = 400;

// Remote access as GET /api/remote answers it (RemoteAccess), null until it does: read again as long as it is being
// turned, by this page or another; `turn(mode)` turns it, `error` is why that was refused, and `read()` reads it again.
// onTurned(mode, why) hears each end of a turn that this page saw: the mode then, and why it was not turned on, "" when
// it was.
export function useRemoteAccess(onTurned) {
  const [access, setAccess] = useState(null);
  const [error, setError] = useState(null);
  const heard = useRef(onTurned);
  heard.current = onTurned;
  // the last answer, to tell the end of a turn
  const last = useRef(null);
  const take = useCallback((next) => {
    const before = last.current;
    last.current = next;
    setAccess(next);
    if (before?.step && !next.step) heard.current(next.mode, next.why);
  }, []);
  const read = useCallback(() => api("GET", "/api/remote").then(take, (e) => setError((known) => known ?? e.message)), [take]);
  useEffect(() => {
    read();
  }, [read]);
  const turning = Boolean(access?.step);
  useEffect(() => {
    if (!turning) return undefined;
    let timer;
    let live = true;
    const again = () => {
      timer = setTimeout(() => read().then(() => live && again()), POLL);
    };
    again();
    return () => {
      live = false;
      clearTimeout(timer);
    };
  }, [turning, read]);
  const turn = useCallback(
    async (mode) => {
      setError(null);
      try {
        take(await api("POST", "/api/remote", { mode }));
      } catch (e) {
        setError(e.message);
        read();
      }
    },
    [read, take],
  );
  return { access, error, turn, read };
}

// what each step of turning it on says, and how far along the bar it is; a download fills the bar up to its end
const STEPS = {
  download: { words: "Getting ready", at: 5 },
  start: { words: "Connecting to Cloudflare", at: 84 },
  address: { words: "Connecting to Cloudflare", at: 88 },
  answer: { words: "Waiting until the address answers", at: 94 },
};
const DOWNLOADED = 80;

function Progress({ access }) {
  const { step, done, total } = access;
  const downloading = step === "download" && total > 0;
  const { words, at } = STEPS[step] ?? STEPS.download;
  const value = downloading ? Math.max(at, (done / total) * DOWNLOADED) : at;
  const text = downloading ? `Downloading cloudflared, ${bytes(done)} of ${bytes(total)}` : words;
  return (
    <div className="flex flex-col gap-2">
      <ProgressBar aria-label="Turning on remote access" aria-valuetext={text} value={value}>
        <ProgressBar.Track>
          <ProgressBar.Fill />
        </ProgressBar.Track>
      </ProgressBar>
      <p className="text-sm tabular-nums" role="status">{`${text}…`}</p>
    </div>
  );
}

// The card that says how remote access is, in one place whether it is off, on or down: `words` under its title, then the
// rest, all of it on the title's edge.
const TONES = { off: "bg-default text-muted", on: "bg-success-soft text-success-soft-foreground", down: "bg-warning-soft text-warning-soft-foreground" };

function AccessCard({ tone, title, words, children }) {
  return (
    <Card className="max-w-2xl">
      <div className="flex gap-4">
        <span className={`grid size-10 shrink-0 place-items-center rounded-full ${TONES[tone]}`}>
          <Globe className="size-5" aria-hidden />
        </span>
        <div className="flex min-w-0 flex-1 flex-col gap-5">
          <div className="flex min-w-0 flex-col gap-2">
            {/* as tall as the icon beside it */}
            <Typography.Heading level={2} className="flex min-h-10 items-center text-lg">
              {title}
            </Typography.Heading>
            {words}
          </div>
          {children}
        </div>
      </div>
    </Card>
  );
}

// a link within a sentence to the documentation of remote access, or a section of it, in a new tab
export function DocLink({ section, children }) {
  return (
    <a href={`${REMOTE_ACCESS_DOC}${section ? `#${section}` : ""}`} target="_blank" rel="noreferrer" className="font-medium text-foreground underline underline-offset-4">
      {children}
    </a>
  );
}

// what the last try did not do, `title`, and why, in plain words; then the technical line, small, and where the way round
// is told
function Failed({ title, why, detail, help }) {
  return (
    <Alert status="danger">
      <Alert.Indicator />
      <Alert.Content className="min-w-0">
        <Alert.Title>{title}</Alert.Title>
        <Alert.Description className="flex flex-col gap-2 wrap-anywhere">
          <span>
            {sentence(why)}
            {help && (
              <>
                {" "}
                <DocLink section={help}>The documentation</DocLink> has a way round.
              </>
            )}
          </span>
          {detail && <span className="text-xs text-muted">{detail}</span>}
        </Alert.Description>
      </Alert.Content>
    </Alert>
  );
}

// a line of spiffa.env that does not read, and where: turning it off works all the same, and nothing else
function Unread({ settings }) {
  return (
    <Alert status="warning">
      <Alert.Indicator />
      <Alert.Content className="min-w-0">
        <Alert.Title>Spiffa cannot read a line of its settings</Alert.Title>
        <Alert.Description className="wrap-anywhere">
          {`${sentence(settings)} Remote access can be turned off all the same, but not on, and Spiffa does not start again until the line is mended.`}
        </Alert.Description>
      </Alert.Content>
    </Alert>
  );
}

// Remote access off: what turning it on gives and what it means, in words, before the one button that does it; its
// progress, with Cancel, in the button's place; and why the last try did not work. Where turning it off left something
// (`unfinished`), the first button tries that again.
export function TurnOn({ access, error, turn }) {
  const { step, why, detail, help, download, fixed, unfinished, settings } = access;
  const [asked, setAsked] = useState(false);
  const turning = Boolean(step) && step !== "off";
  useEffect(() => setAsked(false), [step]);
  const start = (mode) => {
    setAsked(true);
    turn(mode).then(() => setAsked(false));
  };
  if (turning) {
    return (
      <AccessCard
        tone="off"
        title="Turning on remote access"
        words={<p className="text-sm">The code to scan with your other device comes up here, usually within a minute.</p>}
      >
        <div className="flex flex-col items-start gap-3">
          <div className="w-full">
            <Progress access={access} />
          </div>
          <Button size="sm" variant="tertiary" isPending={asked} onPress={() => start("off")}>
            {pending("Cancel")}
          </Button>
        </div>
      </AccessCard>
    );
  }
  const failed = error ? { why: error } : why ? { why, detail, help } : null;
  const words = fixed ? (
    <p className="text-sm wrap-anywhere">{`It is not turned on here: ${sentence(fixed)}`}</p>
  ) : (
    <>
      <p className="text-sm">Turn it on to review from your other devices, wherever you are. You then get a code to scan with each one.</p>
      <p className="text-sm text-muted">
        {"Opens an address on the internet through Cloudflare, and lets in only devices you pair, which can do nearly everything you can. Cloudflare can read the traffic. You need no account there."}
        {download > 0 && ` Downloads Cloudflare's program for it, cloudflared (about ${Math.round(download / 1e6)} MB).`}
      </p>
    </>
  );
  return (
    <AccessCard tone="off" title="Remote access is off" words={words}>
      {failed && <Failed title={unfinished ? "Remote access was not turned off completely" : "Remote access was not turned on"} {...failed} />}
      {settings && <Unread settings={settings} />}
      <div className="flex flex-wrap items-center gap-x-4 gap-y-3">
        {!fixed && unfinished && (
          <Button isPending={asked || step === "off"} onPress={() => start("off")}>
            {pending("Try again")}
          </Button>
        )}
        {!fixed && !settings && (
          <Button
            variant={unfinished ? "tertiary" : "primary"}
            isPending={!unfinished && (asked || step === "off")}
            isDisabled={unfinished && (asked || step === "off")}
            onPress={() => start("quick-tunnel")}
          >
            {pending(failed && !unfinished ? "Try again" : "Turn on remote access")}
          </Button>
        )}
        {!failed?.help && (
          <p className="text-sm text-muted">
            <DocLink>The documentation</DocLink>
            {" has other ways, such as your own domain or network."}
          </p>
        )}
      </div>
    </AccessCard>
  );
}

// what the remote address means, by the mode of remote access; direct mode's is by its certificate
const MEANS = {
  "quick-tunnel":
    "Anyone can open this address, but only devices you pair get in. It goes through Cloudflare, which can read the traffic. After a restart of this machine it is a new one, and each device pairs again.",
  url: "It leads through your own HTTPS front door. Only devices you pair get in.",
};

// the owner's own certificate in direct mode: until when it is valid, or since when it is not
function ownCertificate({ notAfter, expired }) {
  const day = new Date(notAfter).toLocaleDateString([], { dateStyle: "long" });
  return expired ? `Direct, but your certificate expired on ${day}: browsers warn about it until you renew it.` : `Direct, with your certificate, valid until ${day}.`;
}

// a fingerprint that breaks its line after a colon only
function Fingerprint({ hex }) {
  return hex.split(":").map((pair, i) => (
    <Fragment key={i}>
      {i > 0 && (
        <>
          :<wbr />
        </>
      )}
      {pair}
    </Fragment>
  ));
}

// the address while remote access is up, and what it means, with direct mode's certificate
function Address({ remote }) {
  const { mode, host, certificate } = remote;
  const selfSigned = mode === "direct" && certificate?.selfSigned;
  return (
    <div className="flex flex-col gap-3 text-sm">
      <div className="flex flex-col gap-2">
        <p className="wrap-anywhere">
          The remote address is <span className="font-medium select-all">{`https://${host}`}</span>
        </p>
        <p className={certificate?.expired ? "text-warning" : "text-muted"}>
          {selfSigned ? "Direct, with a self-signed certificate: safe on your own network only." : mode === "direct" ? ownCertificate(certificate) : MEANS[mode]}
        </p>
      </div>
      {selfSigned && (
        <div className="flex flex-col gap-1">
          <p className="font-medium" id="fingerprint-label">
            Certificate fingerprint (SHA-256)
          </p>
          <div role="group" aria-labelledby="fingerprint-label" className="font-mono text-xs select-all">
            <Fingerprint hex={certificate.fingerprint} />
          </div>
          <p className="text-muted">Each device's browser warns about this certificate once. Before you accept it there, check that the browser shows this fingerprint.</p>
        </div>
      )}
    </div>
  );
}

// Remote access on, or down, from local health's `remote` (RemoteStatus; null until health answers, {unread} when it
// could not be read): the address and what it means, or why it is down; `children` are its actions. `fixed` is why it is
// not turned off here, and `settings` what in spiffa.env does not read.
export function TurnedOn({ remote, fixed, settings, children }) {
  let title = "Remote access is on";
  let tone = "on";
  let words;
  if (remote === null) words = <Skeleton className="h-5 w-72 max-w-full rounded-lg" />;
  else if (remote.unread) words = <p className="text-sm text-warning">{`Couldn't read how remote access is: ${remote.unread}`}</p>;
  else if (remote.why) {
    title = "Remote access is down";
    tone = "down";
    words = (
      <p className="text-sm wrap-anywhere">
        {`Your devices cannot reach Spiffa: ${sentence(remote.why)}`}
        {!fixed && " If it stays so, turn remote access off and on again."}
      </p>
    );
  } else words = <Address remote={remote} />;
  return (
    <AccessCard tone={tone} title={title} words={words}>
      <div className="flex flex-wrap items-center gap-3">{children}</div>
      {fixed && <p className="text-sm wrap-anywhere text-muted">{`It is not turned off here: ${sentence(fixed)}`}</p>}
      {settings && <Unread settings={settings} />}
      {remote?.public && remote.listening && (
        <Alert status="warning">
          <Alert.Indicator />
          <Alert.Content>
            <Alert.Title>{`The remote listener answers on ${remote.listen}`}</Alert.Title>
            <Alert.Description>
              Other networks may reach it; only pairing keeps them out. <DocLink>The documentation</DocLink> explains the risk.
            </Alert.Description>
          </Alert.Content>
        </Alert>
      )}
    </AccessCard>
  );
}

// Turn off, which asks first
export function TurnOff({ access, turn }) {
  const [open, setOpen] = useState(false);
  const [busy, setBusy] = useState(false);
  const confirm = async () => {
    setBusy(true);
    await turn("off");
    setBusy(false);
    setOpen(false);
  };
  return (
    <>
      <Button variant="tertiary" isDisabled={Boolean(access.step)} onPress={() => setOpen(true)}>
        Turn off remote access
      </Button>
      <AlertDialog.Backdrop isOpen={open} onOpenChange={(isOpen) => !busy && setOpen(isOpen)} isKeyboardDismissDisabled={false}>
        <AlertDialog.Container placement="center">
          <AlertDialog.Dialog className="sm:max-w-[400px]">
            <AlertDialog.CloseTrigger />
            <AlertDialog.Header>
              <AlertDialog.Icon status="warning" />
              <AlertDialog.Heading>Turn off remote access?</AlertDialog.Heading>
            </AlertDialog.Header>
            <AlertDialog.Body>
              <p className="text-sm text-muted">Paired devices are cut off at once. They pair again once remote access is back on, as its address is a new one then.</p>
            </AlertDialog.Body>
            <AlertDialog.Footer>
              <Button slot="close" variant="tertiary">
                Cancel
              </Button>
              <Button variant="danger" isPending={busy} onPress={confirm}>
                {pending("Turn off")}
              </Button>
            </AlertDialog.Footer>
          </AlertDialog.Dialog>
        </AlertDialog.Container>
      </AlertDialog.Backdrop>
    </>
  );
}
