import { useCallback, useEffect, useRef, useState } from "react";
import { Button, Chip, EmptyState, Skeleton, Table, toast, Typography } from "@heroui/react";
import { TriangleExclamation } from "@gravity-ui/icons";
import Chrome, { noteRemote } from "./Chrome.jsx";
import { pending, StateCard } from "./ui.jsx";
import { PairButton, PairingCard, usePairing } from "./Pairing.jsx";
import { TurnedOn, TurnOff, TurnOn, useRemoteAccess } from "./RemoteAccess.jsx";
import { api, NAME, relativeTime } from "./api.js";

// The owner's devices and agents' tokens (ui-spec.md section 15), locally only.

function When({ iso }) {
  return (
    <time className="text-sm text-muted" dateTime={iso} title={new Date(iso).toLocaleString()}>
      {relativeTime(iso)}
    </time>
  );
}

// a revoked one's Chip, else its Revoke button, which acts at once
function Revoke({ revoked, label, onPress }) {
  const [busy, setBusy] = useState(false);
  if (revoked) return <Chip size="sm">Revoked</Chip>;
  return (
    <Button
      size="sm"
      variant="danger-soft"
      aria-label={label}
      isPending={busy}
      onPress={async () => {
        setBusy(true);
        await onPress();
        setBusy(false);
      }}
    >
      {pending("Revoke")}
    </Button>
  );
}

// what an empty table says, within the part of it that is on screen: on a narrow one the table scrolls sideways
function Empty({ children }) {
  return (
    <EmptyState className="sticky left-0 flex w-[min(100%,calc(100vw-4.5rem))] flex-col items-center gap-3 px-2 py-6 text-center">
      <span className="text-sm text-muted">{children}</span>
    </EmptyState>
  );
}

// How remote access is, and what there is to do about it: off, the one thing is to turn it on (TurnOn), after which the
// pairing code is made as Pair a device would; on, its address, Pair a device and Turn off; and under that the code.
function RemoteAccess({ access, refused, turn, remote, busy, make, pairing, error }) {
  if (!access && !refused) return <Skeleton className="h-40 max-w-2xl rounded-3xl" />;
  const off = access && (access.mode === "off" || (access.step && access.step !== "off"));
  return (
    <section aria-label="Remote access" className="flex flex-col gap-4">
      {off ? (
        <TurnOn access={access} error={refused} turn={turn} />
      ) : (
        <>
          <TurnedOn remote={remote} fixed={access?.canTurnOff ? "" : access?.fixed} settings={access?.settings}>
            <PairButton busy={busy} make={make} />
            {access?.canTurnOff && <TurnOff access={access} turn={turn} />}
          </TurnedOn>
          <PairingCard pairing={pairing} error={error} busy={busy} make={make} down={Boolean(remote?.why)} />
        </>
      )}
    </section>
  );
}

// How often the list, health and remote access are read again while the page is on screen, so that it answers by itself: to a device that
// pairs while a code is up, and otherwise to one that comes in, or to remote access that goes down.
const CODE_POLL = 1500;
const POLL = 5000;

// how a newcomer gets to a first paired device, by how remote access is (RemoteAccess)
function firstDevice(access) {
  if (!access || access.step || (access.mode === "off" && (access.fixed || access.settings))) return "";
  return ` Press ${access.mode === "off" ? "Turn on remote access" : "Pair a device"} above, and scan the code with the device you want to review on.`;
}

export default function Devices() {
  const [devices, setDevices] = useState(null);
  const [tokens, setTokens] = useState(null);
  // how remote access is: local health's `remote`, null until it answers, {unread} when it could not be read
  const [remote, setRemote] = useState(null);
  const [error, setError] = useState(null);

  const loadRemote = useCallback(
    () =>
      api("GET", "/api/health").then(
        (h) => {
          noteRemote(h);
          setRemote(h.remote);
          return h.remote;
        },
        // a failed read keeps what an earlier one told
        (e) => setRemote((known) => known ?? { unread: e.message }),
      ),
    [],
  );
  const load = useCallback(() => {
    Promise.all([api("GET", "/api/devices"), api("GET", "/api/tokens")]).then(
      ([d, t]) => {
        setDevices(d);
        setTokens(t);
        setError(null);
      },
      (e) => setError(e.message),
    );
    loadRemote();
  }, [loadRemote]);
  useEffect(() => {
    document.title = `Devices · ${NAME}`;
    load();
  }, [load]);

  const { waiting, seen, make, clear, ...pairing } = usePairing(loadRemote);
  const { access, error: refused, turn, read } = useRemoteAccess((mode, why) => {
    clear();
    if (mode === "off") loadRemote();
    else if (!why) make();
  });

  useEffect(() => {
    let live = true;
    let timer;
    const look = async () => {
      if (document.visibilityState === "visible") {
        // a read that fails says nothing new: the next one may
        const [list, now] = await Promise.all([api("GET", "/api/devices").catch(() => null), loadRemote(), read()]);
        if (!live) return;
        if (list) {
          setDevices(list);
          seen(list, now);
        }
      }
      timer = setTimeout(look, waiting ? CODE_POLL : POLL);
    };
    timer = setTimeout(look, waiting ? CODE_POLL : POLL);
    return () => {
      live = false;
      clearTimeout(timer);
    };
  }, [waiting, seen, loadRemote, read]);
  // turned on or off elsewhere, as by spiffa remote, and only one of the two answers of it yet
  const turned = remote?.mode && access && !access.step && remote.mode !== access.mode;

  // The tray's Pair a device opens /devices?pair=1: once health has answered it makes a pairing link when remote access is
  // up, and none otherwise; either way it drops ?pair=1 from the address, so a reload makes none.
  const pairAsked = useRef(new URLSearchParams(location.search).get("pair") === "1");
  useEffect(() => {
    if (!pairAsked.current || remote === null) return;
    pairAsked.current = false;
    const url = new URL(location.href);
    url.searchParams.delete("pair");
    history.replaceState(history.state, "", url.pathname + url.search + url.hash);
    if (remote.host && !remote.why) make();
  }, [remote, make]);

  // a revoke acts at once; the list is read again to show it
  const revoke = async (path) => {
    try {
      await api("DELETE", path);
    } catch (e) {
      toast.danger("Couldn't revoke", { description: e.message, timeout: 10000 });
    }
    load();
  };

  return (
    <>
      <Chrome />
      <main className="list-column flex flex-col gap-8 px-4 pt-6 pb-24 lg:px-8">
        <div className="flex flex-col gap-2">
          {/* HeroUI's h2 size on the page's h1 */}
          <Typography.Heading level={1} className="text-3xl">
            Devices
          </Typography.Heading>
          <Typography.Paragraph size="sm" color="muted">
            Devices that reach {NAME} remotely, and the agents' tokens.
          </Typography.Paragraph>
        </div>
        {error ? (
          <StateCard icon={TriangleExclamation} tone="danger" title="Couldn't load the devices" description={error}>
            <Button size="sm" variant="secondary" onPress={load}>
              Try again
            </Button>
          </StateCard>
        ) : (
          <>
            <RemoteAccess access={access} refused={refused} turn={turn} remote={turned ? null : remote} make={make} {...pairing} />
            <section aria-labelledby="devices-title" className="flex flex-col gap-3">
              <Typography.Heading level={2} id="devices-title" className="text-lg">
                Paired devices
              </Typography.Heading>
              <Table aria-busy={!devices || undefined}>
                <Table.ScrollContainer>
                  <Table.Content aria-labelledby="devices-title" className="min-w-[640px] table-fixed">
                    <Table.Header>
                      <Table.Column isRowHeader>Device</Table.Column>
                      <Table.Column className="w-36">Paired</Table.Column>
                      <Table.Column className="w-56">Last seen</Table.Column>
                      <Table.Column className="w-32 text-end">
                        <span className="sr-only">Revoke</span>
                      </Table.Column>
                    </Table.Header>
                    <Table.Body items={devices ?? []} renderEmptyState={() => <Empty>{devices ? `No paired devices yet.${firstDevice(access)}` : "Loading…"}</Empty>}>
                      {(d) => (
                        <Table.Row id={d.id}>
                          <Table.Cell>
                            <div className="flex min-w-0 flex-col">
                              <span className="truncate text-sm font-medium">{d.label || "A device"}</span>
                              <span className="truncate text-xs text-muted" title={d.userAgent}>
                                {d.userAgent}
                              </span>
                            </div>
                          </Table.Cell>
                          <Table.Cell>
                            <When iso={d.created} />
                          </Table.Cell>
                          <Table.Cell>
                            {d.lastSeen ? (
                              <span className="flex flex-wrap gap-x-2">
                                <When iso={d.lastSeen} />
                                <span className="text-sm text-muted">{d.lastIp}</span>
                              </span>
                            ) : (
                              <span className="text-sm text-muted">Never</span>
                            )}
                          </Table.Cell>
                          <Table.Cell className="text-end">
                            <Revoke revoked={d.revoked} label={`Revoke ${d.label || "this device"}`} onPress={() => revoke(`/api/devices/${d.id}`)} />
                          </Table.Cell>
                        </Table.Row>
                      )}
                    </Table.Body>
                  </Table.Content>
                </Table.ScrollContainer>
              </Table>
            </section>
            <section aria-labelledby="tokens-title" className="flex flex-col gap-3">
              <Typography.Heading level={2} id="tokens-title" className="text-lg">
                Agent tokens
              </Typography.Heading>
              <Table aria-busy={!tokens || undefined}>
                <Table.ScrollContainer>
                  <Table.Content aria-labelledby="tokens-title" className="min-w-[640px] table-fixed">
                    <Table.Header>
                      <Table.Column isRowHeader>Agent</Table.Column>
                      <Table.Column className="w-36">Made</Table.Column>
                      <Table.Column className="w-56">Last used</Table.Column>
                      <Table.Column className="w-32 text-end">
                        <span className="sr-only">Revoke</span>
                      </Table.Column>
                    </Table.Header>
                    <Table.Body items={tokens ?? []} renderEmptyState={() => <Empty>{tokens ? "No agent tokens yet." : "Loading…"}</Empty>}>
                      {(t) => (
                        <Table.Row id={t.id}>
                          <Table.Cell>
                            <span className="font-mono text-sm">{t.agent}</span>
                          </Table.Cell>
                          <Table.Cell>
                            <When iso={t.created} />
                          </Table.Cell>
                          <Table.Cell>{t.lastUsed ? <When iso={t.lastUsed} /> : <span className="text-sm text-muted">Never</span>}</Table.Cell>
                          <Table.Cell className="text-end">
                            <Revoke revoked={t.revoked} label={`Revoke the token of ${t.agent}`} onPress={() => revoke(`/api/tokens/${t.id}`)} />
                          </Table.Cell>
                        </Table.Row>
                      )}
                    </Table.Body>
                  </Table.Content>
                </Table.ScrollContainer>
              </Table>
            </section>
          </>
        )}
      </main>
    </>
  );
}
