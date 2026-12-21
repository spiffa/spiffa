import { useContext, useEffect, useMemo, useRef, useState, useSyncExternalStore } from "react";
import { Button, Input, Modal, Skeleton, Spinner, TextArea, TextField, toast } from "@heroui/react";
import { ArrowUturnCcwLeft, TrashBin } from "@gravity-ui/icons";
import { api, blobUrl, upload } from "../api.js";
import { Actions, ComposerHint } from "../Thread.jsx";
import { pending } from "../ui.jsx";
import { MarkTools } from "../viewer/PinComposer.jsx";
import { encodePng, EXACT } from "../image/composeView.js";
import { burnMarks, composePanels, shotBody, shotPanelAt, shotSize } from "./compose.js";
import NotesLayer from "./NotesLayer.jsx";
import { sendFailed, sendOnce, unansweredWords } from "./send.js";

// The Screenshot (ui-spec.md section 18, "Screenshot"): every panel shown at one moment in one picture,
// marked in an overlay over the whole page with numbered pins, each with its text and its hit on the panel under it,
// and the notes layer's marks; Send makes a thread on the page's version with the marks burned into the picture.
// Everything is the Screenshot's server draft (keys.js noteDraftKey): its anchor, its note, its marks (data: pins,
// shapes, and `made`, the lists its marks went into in the order they were made, which Undo goes back along) and the
// clean picture (role screenshot, meta {clean: true}), so a reload opens it again as it was.

// the tools, in ui-spec's order
const TOOLS = [
  ["pin", "Pin"],
  ["freehand", "Freehand"],
  ["arrow", "Arrow"],
  ["rect", "Rectangle"],
  ["ellipse", "Ellipse"],
  ["text", "Text"],
];
// what the overlay says while its Screenshot may be on the server and cannot change
const UNANSWERED = unansweredWords("cancel it");
const NONE = [];
// a point kept to a tenth of a pixel
const tenth = (v) => Math.round(v * 10) / 10;

// The panels shown (`shown`: [{h, source, label}], their hosts, sources and labels "A · v12", in order) taken at this
// moment as a new Screenshot under `key`, on the page's version `page` ({asset, version}), each panel `size` CSS pixels
// ([width, height]) as the first is. The camera stopped, its draft is there once the panels have drawn where it stopped,
// with its anchor (anchor(camera, image, places): the content's, viewer/content.js screenshotAnchor, from the first
// panel's camera and the picture's size) and no marks; the answer is the clean picture's PNG, once each panel is
// captured at its share of the picture (shotSize) and they are composed (composePanels). A content that takes its own
// picture (`capture`: content.js capture, () → {image, places, data, picture}) gives its size, the panels' places in it
// and what its draft keeps besides (data) at once, its draft is there at once, and its picture is its promise's.
export async function takeScreenshot(key, { shown, size, page, anchor, capture }) {
  const draft = (camera, image, places, data) =>
    api.drafts.put(key, { body: "", asset: page.asset, version: page.version, anchor: anchor(camera, image, places), data: { pins: [], shapes: [], made: [], ...data } });
  if (capture) {
    const shot = capture();
    draft(null, shot.image, shot.places, shot.data);
    return shot.picture;
  }
  await Promise.all(shown.map(({ h }) => h.panel.settle()));
  const each = shotSize(size, shown.length);
  draft(shown[0].h.panel.getCamera(), [each.width * shown.length, each.height]);
  const images = [];
  try {
    for (const { h } of shown) images.push(await createImageBitmap((await h.panel.capture(each)).blob));
    const canvas = composePanels(
      images,
      shown.map((p) => p.label),
      each.width / size[0],
    );
    return await pngOf(canvas);
  } finally {
    for (const image of images) image.close();
  }
}

const pngOf = (canvas) =>
  new Promise((resolve, reject) => canvas.toBlob((png) => (png ? resolve(png) : reject(new Error("The picture could not be made."))), "image/png"));

// the picture at `src` on a canvas of its own whose context keeps its pixels exact, alpha too (image/composeView.js
// EXACT; burnMarks draws on that context)
async function canvasOf(src) {
  const image = await createImageBitmap(await (await fetch(src)).blob(), { premultiplyAlpha: "none", colorSpaceConversion: "none" });
  const canvas = document.createElement("canvas");
  canvas.width = image.width;
  canvas.height = image.height;
  canvas.getContext("2d", EXACT).drawImage(image, 0, 0);
  image.close();
  return canvas;
}

// Sends the Screenshot under `key` as a thread on the page's version, once (send.js sendOnce): the clean picture
// (`src`) with its marks burned in at `unit` picture pixels to a CSS pixel, as the overlay shows them, goes as the
// attachment screenshot, its pixels away from the marks the clean picture's exactly (encodePng); its text is the note, else what compose.js shotBody says; its pins and shapes are the first
// comment's data. Answers the thread.
async function sendShot(key, src, unit, actions) {
  const { anchor, body, data } = api.drafts.peek(key);
  const { pins = [], shapes = [] } = data ?? {};
  const canvas = await canvasOf(src);
  burnMarks(canvas, { pins, shapes }, unit);
  const png = await encodePng(canvas.getContext("2d", EXACT).getImageData(0, 0, canvas.width, canvas.height));
  const { hash } = await upload(new File([png], "screenshot.png", { type: "image/png" }));
  return sendOnce(key, actions, { anchor, body: shotBody(body, pins, shapes), files: [{ hash, role: "screenshot", meta: {} }], data: { pins, shapes } });
}

// The overlay of the Screenshot under `draftKey`. `picture`, for one just taken, is the promise of its clean PNG
// (takeScreenshot), shown once it comes and stored into the draft; one opened again after a reload shows the draft's;
// while it is not there, a Skeleton, with `preparing` and a Spinner when given ("Preparing the picture").
// onHit(panel, x, y) is the hit at (x, y) in the CSS pixels of the Screenshot's panel of that index, as the viewer
// shows it now, {pin, member?} (member: the lineup member it is on), or null off the content, or where the viewer no
// longer shows that panel as it was; a content whose Screenshot knows its points itself gives pinAt([x, y]) instead,
// the pin at (x, y) of the picture in its pixels, {panel, pin, member?} (pin null off the content); offWords is a
// pin's placeholder there, in the content's words ("Off the model: what's here"); pinWords(pin), the content's
// (viewer/content.js), is a pin with a hit in words, which its row begins with (a scene's readout); onClose() once it
// is cancelled or could not be taken, onSent(thread) after Send. While a Send is on its way, or got no answer, its
// marks and texts do not change.
export default function Screenshot({ draftKey, picture, preparing, offWords, pinWords, onHit, pinAt, onClose, onSent }) {
  const actions = useContext(Actions);
  const draft = useSyncExternalStore(api.drafts.subscribe, () => api.drafts.peek(draftKey));
  const [tool, setTool] = useState(null);
  const [sending, setSending] = useState(false);
  // the picture just taken, at its local address, and the element it is fitted into with its size there
  const [local, setLocal] = useState(null);
  const [area, setArea] = useState(null);
  const [fit, setFit] = useState(null);
  const shown = useRef(null);
  const sendRef = useRef(null);

  useEffect(() => {
    if (!picture) return undefined;
    let live = true;
    let url;
    picture.then(
      async (png) => {
        if (!live) return;
        url = URL.createObjectURL(png);
        setLocal(url);
        try {
          const { hash, mime, size } = await upload(new File([png], "screenshot.png", { type: "image/png" }));
          const now = api.drafts.peek(draftKey);
          if (now) api.drafts.put(draftKey, { ...now, attachments: [{ hash, mime, size, role: "screenshot", meta: { clean: true }, url: blobUrl(hash) }] });
        } catch (e) {
          toast.danger("Couldn't store the screenshot", { description: `${e.message} It is kept on this page until it is sent.`, timeout: 10000 });
        }
      },
      (e) => {
        if (!live) return;
        toast.danger("Couldn't take the screenshot", { description: e.message, timeout: 10000 });
        api.drafts.remove(draftKey);
        onClose();
      },
    );
    return () => {
      live = false;
      if (url) URL.revokeObjectURL(url);
    };
    // the picture of this Screenshot, once
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [picture]);

  const [width, height] = draft?.anchor.screenshot.image ?? [1, 1];
  // the picture as large as it fits into its place
  useEffect(() => {
    if (!area) return undefined;
    const observer = new ResizeObserver(() => {
      const { clientWidth: w, clientHeight: h } = area;
      setFit(w / h > width / height ? { width: (h * width) / height, height: h } : { width: w, height: (w * height) / width });
    });
    observer.observe(area);
    return () => observer.disconnect();
  }, [area, width, height]);

  const data = draft?.data ?? {};
  const shapes = data.shapes ?? NONE;
  // the shapes as the notes layer takes them, from 0 to 1 across and down the picture
  const media = useMemo(() => shapes.map((s) => ({ ...s, points: s.points.map(([x, y]) => [x / width, y / height]) })), [shapes, width, height]);

  if (!draft) return null;
  const { anchor, body, attachments = [] } = draft;
  const pins = data.pins ?? NONE;
  const made = data.made ?? NONE;
  const src = local ?? attachments.find((f) => f.role === "screenshot")?.url;
  const canSend = Boolean(src) && Boolean(body.trim() || pins.length || shapes.length);
  // a Send got no answer: the Screenshot may be on the server as it is
  const unanswered = Boolean(data.unanswered) && !sending;
  const fixed = sending || unanswered;

  // the draft's data changed: each mark made goes on its list and on `made`, which Undo takes back in its order
  const change = (next) => {
    const now = api.drafts.peek(draftKey);
    if (now) api.drafts.put(draftKey, { ...now, data: next(now.data ?? {}) });
  };
  const add = (list, mark) =>
    change((d) => ({ ...d, [list]: [...(d[list] ?? []), typeof mark === "function" ? mark(d[list] ?? []) : mark], made: [...(d.made ?? []), list] }));
  // the pin at a point of the picture (its pixels): {panel, pin, member?}
  const pinOn = (screen) => {
    if (pinAt) return pinAt(screen);
    const at = shotPanelAt(anchor, screen);
    const hit = onHit(at.panel, at.x, at.y);
    return { panel: at.panel, pin: hit?.pin ?? null, member: hit?.member };
  };
  const onPin = ([x, y]) => {
    const screen = [tenth(x * width), tenth(y * height)];
    const { panel, pin, member } = pinOn(screen);
    add("pins", (list) => ({ n: list.length + 1, screen, text: "", panel, ...(member !== undefined && { member }), pin: pin ?? null }));
  };
  const onShape = (shape) => add("shapes", { ...shape, points: shape.points.map(([x, y]) => [tenth(x * width), tenth(y * height)]) });
  const undo = () =>
    change((d) => {
      const list = d.made?.at(-1);
      return list ? { ...d, [list]: d[list].slice(0, -1), made: d.made.slice(0, -1) } : d;
    });
  const clear = () => change((d) => ({ ...d, pins: [], shapes: [], made: [] }));
  const pinText = (i, text) => change((d) => ({ ...d, pins: d.pins.map((p, j) => (j === i ? { ...p, text } : p)) }));

  const send = async () => {
    if (!canSend || sending || !api.drafts.peek(draftKey)) return;
    setSending(true);
    setTool(null);
    try {
      // the marks are burned in as large as the overlay shows them now
      const unit = shown.current ? width / shown.current.getBoundingClientRect().width : 1;
      onSent(await sendShot(draftKey, src, unit, actions));
    } catch (e) {
      sendFailed("screenshot", e, () => sendRef.current());
    }
    setSending(false);
  };
  sendRef.current = send;
  const cancel = () => {
    api.drafts.remove(draftKey);
    onClose();
  };
  const onKeyDown = (e) => {
    if ((e.metaKey || e.ctrlKey) && e.key === "Enter") {
      e.preventDefault();
      send();
    }
  };

  return (
    <Modal.Backdrop isOpen isDismissable={false} isKeyboardDismissDisabled={sending} onOpenChange={(open) => !open && cancel()}>
      <Modal.Container size="full">
        <Modal.Dialog className="bg-background p-3 sm:p-4">
          <div className="flex h-full flex-col gap-3" onKeyDown={onKeyDown}>
            <div className="flex flex-wrap items-center gap-2">
              <Modal.Heading className="me-2 text-base">Screenshot</Modal.Heading>
              <MarkTools tools={TOOLS} tool={fixed ? null : tool} onTool={setTool} isDisabled={fixed || !src} />
              <Button size="sm" variant="tertiary" onPress={undo} isDisabled={fixed || !made.length}>
                <ArrowUturnCcwLeft aria-hidden />
                Undo
              </Button>
              <Button size="sm" variant="tertiary" onPress={clear} isDisabled={fixed || !(pins.length || shapes.length)}>
                <TrashBin aria-hidden />
                Clear
              </Button>
              <Button size="sm" variant="tertiary" className="ms-auto" onPress={cancel} isDisabled={sending}>
                Cancel
              </Button>
            </div>
            {/* the picture, and beside it (under it on the phone) the pins' texts, the note and Send */}
            <div className="flex min-h-0 flex-1 flex-col gap-4 overflow-y-auto md:grid md:grid-cols-[minmax(0,1fr)_20rem] md:overflow-visible">
              <div ref={setArea} className="grid h-[55dvh] shrink-0 place-items-center md:h-auto md:min-h-0">
                {fit && (
                  <div ref={shown} className="relative" style={{ width: fit.width, height: fit.height }}>
                    {src ? (
                      <img
                        src={src}
                        alt="The screenshot"
                        draggable={false}
                        className="absolute inset-0 size-full rounded-2xl outline outline-separator select-none"
                      />
                    ) : (
                      <>
                        <Skeleton className="absolute inset-0 rounded-2xl" />
                        {preparing && (
                          <div className="absolute inset-0 flex items-center justify-center gap-2 text-sm text-muted">
                            <Spinner size="sm" color="current" />
                            {preparing}
                          </div>
                        )}
                      </>
                    )}
                    {src && <NotesLayer shapes={media} tool={fixed ? null : tool} onShape={onShape} onPin={onPin} />}
                    {pins.map((p) => (
                      <span
                        key={p.n}
                        data-shot-pin={p.n}
                        aria-hidden
                        className="pointer-events-none absolute grid size-6 -translate-x-1/2 -translate-y-1/2 place-items-center rounded-full bg-accent text-xs font-medium text-accent-foreground tabular-nums"
                        style={{ left: `${(p.screen[0] / width) * 100}%`, top: `${(p.screen[1] / height) * 100}%` }}
                      >
                        {p.n}
                      </span>
                    ))}
                  </div>
                )}
              </div>
              <div className="flex flex-col gap-3 md:min-h-0 md:overflow-y-auto">
                {pins.length > 0 && (
                  <ol aria-label="Pins" className="flex flex-col gap-2">
                    {pins.map((p, i) => {
                      const field = (
                        <TextField aria-label={`Pin ${p.n}`} value={p.text} onChange={(text) => pinText(i, text)} isReadOnly={fixed} className="min-w-0 flex-1">
                          <Input variant="secondary" placeholder={p.pin ? "What's here" : offWords} />
                        </TextField>
                      );
                      const words = p.pin && pinWords?.(p.pin);
                      return (
                        <li key={p.n} className="flex items-center gap-2">
                          <span
                            aria-hidden
                            className="grid size-6 shrink-0 place-items-center rounded-full bg-accent text-xs font-medium text-accent-foreground tabular-nums"
                          >
                            {p.n}
                          </span>
                          {words ? (
                            <div className="flex min-w-0 flex-1 flex-col gap-1">
                              <p data-readout className="truncate font-mono text-code text-muted">
                                {words}
                              </p>
                              {field}
                            </div>
                          ) : (
                            field
                          )}
                        </li>
                      );
                    })}
                  </ol>
                )}
                <TextArea
                  aria-label="Note"
                  placeholder="Leave a note"
                  rows={3}
                  fullWidth
                  variant="secondary"
                  value={body}
                  readOnly={fixed}
                  onChange={(e) => api.drafts.put(draftKey, { ...api.drafts.peek(draftKey), body: e.target.value })}
                />
                {unanswered && <p className="text-sm text-muted">{UNANSWERED}</p>}
                <div className="flex flex-wrap items-center gap-2">
                  <ComposerHint draftKey={draftKey} verb="Send" cancels />
                  <Button size="sm" className="ms-auto" isPending={sending} isDisabled={!canSend} onPress={send}>
                    {pending("Send")}
                  </Button>
                </div>
              </div>
            </div>
          </div>
        </Modal.Dialog>
      </Modal.Container>
    </Modal.Backdrop>
  );
}
