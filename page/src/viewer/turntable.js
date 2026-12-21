// The turntable (ui-spec.md section 18): the camera rig's camera orbits its target about the up axis (+Y) at
// TURN_SPEED degrees a second, a step each animation frame. The viewer starts and stops it: the Turntable button and
// key T toggle it, any pointer or key input on the canvas stops it.

// degrees a second
export const TURN_SPEED = 20;
// the longest step a frame takes, in seconds, so a page that comes back from the background does not jump
const LONGEST_STEP = 0.1;

// orbit({position, target}, degrees) → {position, target}: the camera turned `degrees` about the vertical through its
// target (positive: by the right-hand rule about +Y), at the same height and distance
export function orbit({ position, target }, degrees) {
  const angle = (degrees * Math.PI) / 180;
  const [x, z] = [position[0] - target[0], position[2] - target[2]];
  const [cos, sin] = [Math.cos(angle), Math.sin(angle)];
  return { position: [target[0] + x * cos + z * sin, position[1], target[2] - x * sin + z * cos], target: [...target] };
}

// createTurntable(rig) → {start(), stop(), running}: rig is the viewer's camera rig (camera.js)
export function createTurntable(rig) {
  let frame = 0;
  let last = 0;
  const step = (now) => {
    const seconds = Math.min(LONGEST_STEP, (now - last) / 1000);
    last = now;
    rig.set(orbit(rig.get(), TURN_SPEED * seconds));
    frame = requestAnimationFrame(step);
  };
  return {
    start() {
      if (frame) return;
      last = performance.now();
      frame = requestAnimationFrame(step);
    },
    stop() {
      cancelAnimationFrame(frame);
      frame = 0;
    },
    get running() {
      return frame !== 0;
    },
  };
}
