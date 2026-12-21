import { useEffect, useRef } from "react";
import { Button, Form, Label, NumberField } from "@heroui/react";
import { Object3D, Vector3 } from "three/webgpu";
import { api } from "../../api.js";
import { createGizmo } from "../adjust/gizmo.js";
import { adjustOf, moveChange, withAdjust, worldMove } from "./anchors.js";

// Adjust on a scene's prop (ui-spec.md section 20, Adjust): the note being written is an Adjust draft (keys.js kind
// adjust), its anchor's change the prop's move along the path and toward it (on a scene without a path, toward +z and
// +x) and its turn (anchors.js). Over its panel,
// section 18's gizmo (adjust/gizmo.js createGizmo, SVG in the overlay) on a proxy Object3D at the prop, in Spiffa's own
// scene (the scene content's group): arrows that move it on the ground and a ring that turns it about up. In the
// composer, the same change as three NumberFields and Reset. Each change goes into the draft, and the prop is drawn
// where the draft puts it (three-scene.js setPropOverride, Spiffa's own instances) until the draft goes.

const UP = new Vector3(0, 1, 0);
// a turn about up kept between -180 and 180 degrees, to a tenth
const degrees = (radians) => {
  let d = (radians * 180) / Math.PI;
  d -= 360 * Math.round(d / 360);
  return Math.round(d * 10) / 10 + 0;
};

// the draft under `key` with its anchor's change `change` ({along, toward, turn}, anchors.js withAdjust)
function change(key, next) {
  const draft = api.drafts.peek(key);
  if (draft) api.drafts.put(key, { ...draft, anchor: withAdjust(draft.anchor, next) });
}

// The gizmo over the panel of view h (its host: its draw list, its built scene and panel) for the Adjust draft `pin`
// (Pins.jsx's composer pin: its id the draft's key, its anchor the draft's), drawn from the panel's camera after each
// camera it drew (subscribe); the prop drawn moved and turned while it shows.
export function AdjustLayer({ view, pin, panelOf, subscribe }) {
  const layer = useRef(null);
  // the proxy and the gizmo's draw, while the panel shows
  const held = useRef(null);
  const { anchor } = pin;
  const dl = view?.drawList;
  const prop = dl?.props?.find((p) => p.id === anchor.adjust.id) ?? null;
  const built = view?.built;

  // the prop as the draft has it: its instances moved and turned, the proxy and the gizmo there
  const place = () => {
    const now = api.drafts.peek(pin.id)?.anchor ?? anchor;
    const move = worldMove(dl, now);
    const { turn } = adjustOf(now);
    built.setPropOverride(prop.id, { move, yaw: turn });
    view.panel?.render().catch(() => {});
    const h = held.current;
    if (!h) return;
    h.proxy.position.set(...prop.position.map((v, i) => v + move[i]));
    h.proxy.quaternion.setFromAxisAngle(UP, (turn * Math.PI) / 180);
    h.proxy.updateMatrixWorld();
    h.draw();
  };

  useEffect(() => {
    const panel = panelOf();
    if (!panel || !built || !prop) return undefined;
    const proxy = new Object3D();
    proxy.name = "spiffa-adjust";
    built.group.add(proxy);
    // a drag on a handle: the proxy's place and turn, as the change in the path's frame at the prop, else in the scene's
    // axes
    const onChange = (target) => {
      const now = api.drafts.peek(pin.id)?.anchor;
      if (!now) return;
      const moved = [target.position.x - prop.position[0], target.position.z - prop.position[2]];
      const turn = degrees(2 * Math.atan2(target.quaternion.y, target.quaternion.w));
      change(pin.id, moveChange(dl, now, moved, turn));
    };
    const options = { translate: "xz", rotate: "y", view: panel, onChange };
    const move = createGizmo(layer.current, proxy, options);
    const turn = createGizmo(layer.current, proxy, options);
    turn.setMode("turn");
    held.current = {
      proxy,
      draw() {
        move.draw();
        turn.draw();
      },
    };
    place();
    const stop = subscribe(() => held.current?.draw());
    return () => {
      stop();
      move.dispose();
      turn.dispose();
      proxy.removeFromParent();
      held.current = null;
      built.setPropOverride(prop.id, null);
      panel.render().catch(() => {});
    };
    // the gizmo lives as long as the panel's scene and the draft's prop
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [built, prop, pin.id, panelOf, subscribe]);

  // a change of the draft: the prop and the gizmo where it puts them
  const key = JSON.stringify(anchor.adjust);
  useEffect(() => {
    if (built && prop && held.current) place();
    // key names the change
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [key]);

  return <div ref={layer} className="pointer-events-none absolute inset-0" />;
}

// One of the change's fields: a NumberField of `label`, `value`, a `step`; onChange(value) once it is set
function Field({ label, value, step, isDisabled, onChange }) {
  return (
    <NumberField
      value={value}
      step={step}
      formatOptions={{ maximumFractionDigits: step < 1 ? 2 : 1 }}
      isDisabled={isDisabled}
      onChange={(v) => Number.isFinite(v) && onChange(v)}
      className="min-w-0"
    >
      <Label className="text-sm font-normal">{label}</Label>
      <NumberField.Group>
        <NumberField.DecrementButton />
        <NumberField.Input />
        <NumberField.IncrementButton />
      </NumberField.Group>
    </NumberField>
  );
}

// The Adjust draft's change in the composer, under its title: "Along the path (m)", "Toward the path (m)" (on a scene
// without a path, "Toward +z (m)" and "Toward +x (m)") and "Turn (°)", and Reset, which takes it back to none. Fixed
// while its Send got no answer.
export function AdjustForm({ draftKey, draft }) {
  const now = adjustOf(draft.anchor);
  const [alongLabel, towardLabel] = draft.anchor.path ? ["Along the path (m)", "Toward the path (m)"] : ["Toward +z (m)", "Toward +x (m)"];
  const fixed = Boolean(draft.data?.unanswered);
  const set = (patch) => change(draftKey, { ...now, ...patch });
  return (
    <Form className="flex flex-col gap-3" onSubmit={(e) => e.preventDefault()}>
      <div className="grid grid-cols-2 gap-3">
        <Field label={alongLabel} value={now.along} step={0.1} isDisabled={fixed} onChange={(along) => set({ along })} />
        <Field label={towardLabel} value={now.toward} step={0.1} isDisabled={fixed} onChange={(toward) => set({ toward })} />
        <Field label="Turn (°)" value={now.turn} step={1} isDisabled={fixed} onChange={(turn) => set({ turn })} />
      </div>
      <Button size="sm" variant="tertiary" className="self-start" isDisabled={fixed} onPress={() => change(draftKey, { along: 0, toward: 0, turn: 0 })}>
        Reset
      </Button>
    </Form>
  );
}
