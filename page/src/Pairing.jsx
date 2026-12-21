import { useCallback, useEffect, useRef, useState } from "react";
import { Alert, Button, Card, toast, Typography } from "@heroui/react";
import { CircleCheck, Clock, Copy, QrCode } from "@gravity-ui/icons";
import QRCode from "qrcode";
import { pending } from "./ui.jsx";
import { api } from "./api.js";

// The pairing code in Devices (ui-spec.md section 15): from its making until a device took it, or it no longer works.

// a code is let go of this long before the server does, so none on the screen is refused
const EARLY = 3000;

// The pairing code made last. `make()` makes one, then `refresh()` is called. `pairing` is null until then, else {url,
// expires, device (the one that paired since), over (why the code no longer works, "time" or "address")}; `busy` while
// one is made, and `error` is why none could be. `seen(devices, remote)` is told of each reading of the list and of
// health, which end the code; `clear()` takes it away.
export function usePairing(refresh) {
  const [pairing, setPairing] = useState(null);
  const [error, setError] = useState(null);
  const [busy, setBusy] = useState(false);
  const make = useCallback(async () => {
    setBusy(true);
    try {
      const before = new Set((await api("GET", "/api/devices")).map((d) => d.id));
      const made = await api("POST", "/api/pairing");
      setPairing({ ...made, before, device: null, over: null });
      setError(null);
    } catch (e) {
      setPairing(null);
      setError(e.message);
    }
    setBusy(false);
    refresh();
  }, [refresh]);
  const clear = useCallback(() => {
    setPairing(null);
    setError(null);
  }, []);
  const seen = useCallback((devices, remote) => {
    setPairing((p) => {
      if (!p || p.device || p.over) return p;
      const device = devices.find((d) => !p.before.has(d.id) && !d.revoked);
      if (device) return { ...p, device };
      if (Date.now() > new Date(p.expires).getTime() - EARLY) return { ...p, over: "time" };
      // an address that cannot be read for a moment may be the same when it is back
      if (remote?.host && remote.host !== new URL(p.url).host) return { ...p, over: "address" };
      return p;
    });
  }, []);
  return { pairing, error, busy, make, clear, seen, waiting: Boolean(pairing && !pairing.device && !pairing.over) };
}

export function PairButton({ busy, make }) {
  return (
    <Button isPending={busy} onPress={make}>
      {pending("Pair a device", <QrCode aria-hidden />)}
    </Button>
  );
}

// what became of the code, in its place, with the button for another
function Done({ icon: Icon, tone, title, children, button, busy, make }) {
  return (
    <Card className="max-w-2xl flex-row gap-4">
      <span className={`grid size-10 shrink-0 place-items-center rounded-full ${tone}`}>
        <Icon className="size-5" aria-hidden />
      </span>
      <div className="flex min-w-0 flex-col items-start gap-5">
        <div className="flex min-w-0 flex-col gap-2">
          <Typography.Heading level={2} className="flex min-h-10 items-center text-lg wrap-anywhere">
            {title}
          </Typography.Heading>
          <p className="text-sm text-muted">{children}</p>
        </div>
        <Button variant="secondary" isPending={busy} onPress={make}>
          {pending(button, <QrCode aria-hidden />)}
        </Button>
      </div>
    </Card>
  );
}

// The code just made, until it is used or no longer works; then what became of it. While remote access is `down` no code
// leads anywhere, so none shows; it is back when the address is.
export function PairingCard({ pairing, error, busy, make, down }) {
  let card = null;
  if (error) {
    card = (
      <Alert status="danger" className="max-w-2xl">
        <Alert.Indicator />
        <Alert.Content>
          <Alert.Title>Couldn't make a pairing link</Alert.Title>
          <Alert.Description>{error}</Alert.Description>
        </Alert.Content>
      </Alert>
    );
  } else if (pairing?.device) {
    card = (
      <Done icon={CircleCheck} tone="bg-success-soft text-success-soft-foreground" title={`${pairing.device.label || "The device"} is paired`} button="Pair another device" busy={busy} make={make}>
        You can review on it now. The code is used up.
      </Done>
    );
  } else if (pairing?.over) {
    card = (
      <Done icon={Clock} tone="bg-default text-muted" title="This code no longer works" button="Make a new code" busy={busy} make={make}>
        {pairing.over === "time" ? "A code works for 10 minutes, and no device used this one." : "The remote address is a new one since it was made."}
      </Done>
    );
  } else if (pairing && !down) card = <Code pairing={pairing} />;
  // a live region from the start, so that what becomes of the code is heard
  return (
    <div role="status" className="empty:hidden">
      {card}
    </div>
  );
}

// The pairing link: its QR code, the link to copy, and until when it works. A link the QR code could not be drawn for (too
// long for one, or no canvas to draw on) shows alone, with a line that says so.
function Code({ pairing }) {
  const canvas = useRef(null);
  const [copied, setCopied] = useState(null);
  // the link whose QR code could not be drawn
  const [undrawn, setUndrawn] = useState(null);
  const drawn = undrawn !== pairing.url;
  useEffect(() => {
    let live = true;
    // black on white, as scanners need
    QRCode.toCanvas(canvas.current, pairing.url, { width: 200, margin: 2 }).catch(() => live && setUndrawn(pairing.url));
    return () => {
      live = false;
    };
  }, [pairing.url]);
  const until = new Date(pairing.expires).toLocaleTimeString([], { hour: "2-digit", minute: "2-digit" });
  const copy = async () => {
    try {
      await navigator.clipboard.writeText(pairing.url);
      setCopied(pairing.url);
    } catch {
      toast.danger("Couldn't copy the link", { description: "Select it and copy it by hand.", timeout: 10000 });
    }
  };
  return (
    <Card className="max-w-2xl flex-row flex-wrap items-center gap-6">
      {drawn && <canvas ref={canvas} role="img" aria-label="QR code of the pairing link" className="shrink-0 rounded-xl" />}
      <div className="flex min-w-0 flex-1 basis-64 flex-col gap-3">
        <p className="text-sm">{drawn ? "Scan this code with the device's camera, or open this link on it." : "Couldn't draw the QR code. Open this link on the device."}</p>
        <p className="font-mono text-xs break-all select-all">{pairing.url}</p>
        <div className="flex flex-wrap items-center gap-3">
          <Button size="sm" variant="secondary" onPress={copy}>
            <Copy aria-hidden />
            {copied === pairing.url ? "Copied" : "Copy"}
          </Button>
          <span className="text-xs text-muted">{`Works once, until ${until}.`}</span>
        </div>
      </div>
    </Card>
  );
}
