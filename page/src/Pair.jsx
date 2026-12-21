import { useEffect, useState } from "react";
import { Alert, Button, Card, Form, Input, Label, TextField, Typography } from "@heroui/react";
import { Smartphone } from "@gravity-ui/icons";
import Chrome from "./Chrome.jsx";
import { pending, StateCard } from "./ui.jsx";
import { api, NAME } from "./api.js";

// Pairing this device for remote access (ui-spec.md section 15).

// a name for this device from its browser, which the owner may change
function guessName() {
  const ua = navigator.userAgent;
  if (/iPhone/.test(ua)) return "iPhone";
  if (/iPad/.test(ua) || (/Macintosh/.test(ua) && navigator.maxTouchPoints > 1)) return "iPad";
  if (/Android/.test(ua)) return /Mobile/.test(ua) ? "Android phone" : "Android tablet";
  if (/Macintosh/.test(ua)) return "Mac";
  if (/Windows/.test(ua)) return "Windows PC";
  return "Device";
}

// the server's refusals as the screen titles them
const TITLES = { 403: "This link doesn't work", 429: "Too many tries" };

export default function Pair() {
  // the code is the link's fragment, which never reaches a server's log; it leaves the address bar at once. A link
  // opened in a tab on this screen changes only the fragment, so the screen takes its code then too.
  const [code, setCode] = useState(() => location.hash.slice(1));
  const [label, setLabel] = useState(guessName);
  const [error, setError] = useState(null);
  const [busy, setBusy] = useState(false);
  useEffect(() => {
    document.title = `Pair this device · ${NAME}`;
    const take = () => {
      if (!location.hash) return;
      setCode(location.hash.slice(1));
      setError(null);
      history.replaceState(null, "", location.pathname + location.search);
    };
    take();
    addEventListener("hashchange", take);
    return () => removeEventListener("hashchange", take);
  }, []);

  const pair = async () => {
    setBusy(true);
    try {
      await api("POST", "/api/pair", { code, label: label.trim() });
      location.replace("/");
    } catch (e) {
      setError(e);
      setBusy(false);
    }
  };

  return (
    <>
      <Chrome devices={false} />
      <main className="mx-auto max-w-md px-4 pt-10 pb-24">
        {code ? (
          <Card className="gap-5 p-6">
            <div className="flex flex-col gap-2">
              <Typography.Heading level={1} className="text-2xl">
                Pair this device
              </Typography.Heading>
              <Typography.Paragraph size="sm" color="muted">
                This device can then do nearly everything you can in {NAME}: read, comment, approve and delete files. Pair only devices that are yours.
              </Typography.Paragraph>
            </div>
            {error && (
              <Alert status="danger">
                <Alert.Indicator />
                <Alert.Content>
                  <Alert.Title>{TITLES[error.status] ?? "Couldn't pair this device"}</Alert.Title>
                  <Alert.Description>{error.message}</Alert.Description>
                </Alert.Content>
              </Alert>
            )}
            <Form
              className="flex flex-col gap-4"
              onSubmit={(e) => {
                e.preventDefault();
                pair();
              }}
            >
              <TextField value={label} onChange={setLabel} maxLength={100}>
                <Label>Device name</Label>
                <Input variant="secondary" autoComplete="off" />
              </TextField>
              <Button type="submit" className="self-start" isPending={busy}>
                {pending("Pair this device", <Smartphone aria-hidden />)}
              </Button>
            </Form>
          </Card>
        ) : (
          <StateCard icon={Smartphone} title="No pairing code" titleAs="h1" description="Open the pairing link from the local machine again: spiffa pair, or Devices on the local machine." />
        )}
      </main>
    </>
  );
}
