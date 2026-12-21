// One view on every panel (ui-spec.md section 29, Compare): the panels' OpenSeadragon viewers show the same part of the
// world, each picture placed at the world's width 1 from its top left (OpenSeadragon's own place for a viewer's one
// picture), so a picture of another size shows at panel A's width. The panels' containers are the same size, so the
// same viewport bounds are the same view on the screen.

// syncViews(leader, followers) → unsubscribe: each change of the leader's view (viewport-change) is copied to the
// followers at once, its zoom and its centre as drawn now; the followers are moved to it at once too. A container
// resized (the toolbar's rows, the window, the readout's column) has each viewer change its own view to its new size
// (OpenSeadragon's resize keeps the centre and scales the zoom), each in its own frame, so a follower's view changed by
// its resize is copied again from the leader as its update ends (its viewport-change after the resize).
export function syncViews(leader, followers) {
  const copyTo = (targets) => {
    const zoom = leader.viewport.getZoom(true);
    const centre = leader.viewport.getCenter(true);
    for (const follower of targets) {
      follower.viewport.zoomTo(zoom, null, true);
      follower.viewport.panTo(centre, true);
    }
  };
  const copy = () => copyTo(followers);
  copy();
  leader.addHandler("viewport-change", copy);
  // a follower resized: 'resize' comes before its resize changes its view, its viewport-change after
  const resized = new Set();
  const off = followers.map((follower) => {
    const onResize = () => resized.add(follower);
    const onChange = () => {
      if (!resized.delete(follower)) return;
      copyTo([follower]);
    };
    follower.addHandler("resize", onResize);
    follower.addHandler("viewport-change", onChange);
    return () => {
      follower.removeHandler("resize", onResize);
      follower.removeHandler("viewport-change", onChange);
    };
  });
  return () => {
    leader.removeHandler("viewport-change", copy);
    for (const stop of off) stop();
  };
}
