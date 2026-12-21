// The content a viewer draws: Viewer.jsx is a host, its panels, camera rig, address, notes, pins,
// Screenshot and compare modes the same for every content, and a content adapter is what it draws and how a spot of
// it is named. content/model.js is a model's; scene/content.js a scene's; content/image.js a picture's, which
// image/ImageViewer.jsx hosts in place of Viewer.jsx (OpenSeadragon owns its view: no rig, no frame), with the same
// notes (useNotes.js, Pins.jsx, the notes layer). Nothing here runs: it is the interface.
//
// A *view* is a panel's host in the viewer (Panels.jsx PanelSlot): {label, panel (render/panel.js, null until it is
// open), box (the slot's element), role (its file's role), roles, file, inner (the versions it draws besides its
// source's, [{asset, version}]: a model lineup's members, whose notes made on its source's version show on it,
// anchor.page), …} and what the content keeps on it. A
// *source* is a panel's {asset, version, role, profile} (compare.js), the address's p1…p4; `roles` are the files it
// shows (the view's). A *Camera* is the rig's (camera.js): {position, target, fov, projection, height, up?}.
//
// Content {
//   kind: 'model' | 'scene' | 'image' | 'video' | 'audio',
//                                  the anchors it makes and places (anchor.kind)
//   rig?: {controls: 'orbit' | 'map', floor?: (x, z) => number},
//                                  how input moves the camera (camera.js createCameraRig); a content whose controls
//                                  change while it is on screen (a scene's Map and 3D) gives the rig of the moment as
//                                  use()'s rig, which the viewer makes the rig with and reads the address's camera by,
//                                  and changes the live rig itself (rig.setControls) when its view changes (react);
//                                  3D contents only
//   urlKeys: string[],             the address's keys it owns besides the viewer's (url.js), read into the view state
//                                  under their own names
//   words?: {missed, empty, off}   the notes' words for it: a click that pinned nothing ("Click on the model to pin a
//                                  note"), a Screenshot of nothing ("Nothing shows yet: take the screenshot once the
//                                  model is in"), a Screenshot's pin off it ("Off the model: what's here"); the viewer
//                                  says "the view" for a content without
//   load(view, source, {signal, onProgress, open, place, ctx, ...}) → Promise<Info | null>
//                                  puts the source's content into the view's panel: open(profile?, settings?) opens
//                                  the panel from the pool (no profile: Spiffa's own Three.js) with the rig's camera;
//                                  place(info) puts the first camera (frame) or the rig's on it, which the viewer
//                                  does after load when load has not; onProgress({loaded, total}) the bytes come in;
//                                  signal aborts once the panel is let go. Info is {bounds: {min, max}}; null when the
//                                  view stopped (Viewer.jsx stop) and nothing more is drawn. ctx is what the slots
//                                  share (Panels.jsx PanelSlot: the view state's ref, stop, the content's own state…);
//                                  anything else the slot gives it (useSlot's options) comes in the same object.
//   frame?(info, {aspect, projection}) → Camera
//                                  the first camera, for a view of that width / height (key 0); the viewer places
//                                  the named view (or the bookmark, 1–9) the address's preset names in its place;
//                                  3D contents only
//   cameras?(info, ctx) → {name: {camera, note?, ps?} | null}
//                                  the named views of the host's Views Dropdown (ui-spec.md section 27; views.js
//                                  namedCameras gives ctx = {skeleton (xray.js skeletonOf of the panel's model, or
//                                  null), sun (the way to the sun Spiffa finds in the stage, [x, y, z], or null),
//                                  settings (the panel's as it draws now), aspect}): each a Camera (one without a
//                                  projection keeps the rig's), its note (the item's description) and the settings it
//                                  changes (ps); null for one it cannot give now. Without, there is no Views Dropdown
//   camerasLabel: 'Views' | 'Cameras'
//                                  the Dropdown's name
//   cameraGroups: [{title, items: [[name, words, missing?]]}]
//                                  its groups in order (title null: none) and their views, each with why it is
//                                  disabled while cameras gives null for it
//   hit(view, x, y) → Hit | null   the content under (x, y), CSS pixels from the panel's top left: {point, normal?,
//                                  node?, …}; what it hits at a pin's place tells whether the pin is behind the
//                                  surface (hides, pinNode; Pins.jsx)
//   describe(anchor) → string      a pin's spot in words, from the anchor pinAnchor made: "on head_L"; the composer's
//                                  title is "New note " and it, a note of marks alone says "Marks " and it
//   pinAnchor(hit, ctx) → anchor   ctx = {camera (the panel's; none for a panel without one, a picture's), view, page
//                                  (the page's {asset, version} for a pin in a compare panel, else null), state (the
//                                  view state)}
//   rectAnchor?(rect, ctx) → anchor | null
//                                  the anchor of a rectangle drawn with no pin ([x, y, w, h] in the content's own
//                                  units: a picture's 0–1), a rectangle note; ctx as pinAnchor's; null for one on
//                                  nothing
//   preview?: boolean              whether a new note's composer takes the picture of its moment from the panel and
//                                  uploads it (useNotes.js, 800 px on its long side, role preview); true without. A
//                                  picture's is false: the server's crop of its spot is its picture
//   fileRole?(view) → string       the role of the file a note made on the view (a pin, a range, a Screenshot) is on, for
//                                  an anchor that names its file only by name: kept in its draft (data.fileRole) as the
//                                  note is made and sent as its thread's fileRole (notes/send.js)
//   noteOn?(hit, view) → {asset, version} | null
//                                  the version a pin at that hit goes on when it is not the panel's source's (a model
//                                  lineup's member's); null, or without, the panel's
//   screenshotAnchor(ctx) → anchor ctx = {camera (the first panel's), view (the first panel's), state, image: [w, h],
//                                  panels: [{view, source, label, place}]} (place: the panel's place in the picture,
//                                  [x, y, w, h] 0–1, as capture made it); a 3D anchor keeps the camera, view.size (each
//                                  panel's CSS size then) and screenshot {image, panels}, as notes/Screenshot.jsx reads
//                                  it; a picture's keeps the first panel's picture and view and each panel's file and
//                                  place in it
//   capture?(panels, state) → {image, places, data, picture}
//                                  a Screenshot's picture taken by the content itself, of the panels shown ([{view,
//                                  source, label}]) as the view state shows them: its size [w, h], each panel's place,
//                                  what its draft keeps besides (data), and the promise of its PNG; without, each
//                                  panel's capture({width, height}) side by side (notes/Screenshot.jsx takeScreenshot).
//                                  A picture's composes the server's exact pixels (content/image.js), and its overlay
//                                  finds a pin's point with its shotPin(anchor, data.parts, [x, y])
//   screenshotPin(hit, ctx) → object | null
//                                  the `pin` of a Screenshot pin in comment data, ctx = {view}
//   screenshotMember?(hit) → number | undefined
//                                  the `member` of a Screenshot pin in comment data: the index of the model lineup's
//                                  member it is on, in its panel's screenshot `line`; undefined, or without, none
//   pinPoint(thread, source, {sources, onScreen, mark, draft, view}) → [x, y, z] | [x, y] | null
//                                  where a note's pin shows on the panel of `source` among the panels' `sources`
//                                  (onScreen the page's {asset, version}; view that panel's host, or null), null off
//                                  that panel: a world point in 3D, a 0–1 point of the picture in 2D (a rectangle
//                                  note's middle); the anchor's point, or placedAnchor's when the note moved (its
//                                  placement `moved`); `mark` one of a Screenshot thread's pins ({n, panel, pin}), for
//                                  that pin's; `draft` for the note being written ({anchor}), on the panel it was made
//                                  on whatever that shows now
//   pinsOn?(pins, view) → pins     the pins a panel shows of those its notes put there (pinsOf's, and the note being
//                                  written's, with its {asset, version}), as the panel of view (its host, or null)
//                                  shows them: a model lineup's, each on the member it was made on (its anchor's
//                                  view.member, a Screenshot pin's member), with `member`; without, as they are
//   pinPlace?(pin, view) → {point, written}
//                                  where a pin (Pins.jsx's, with its `thread`, or `anchor` for the note being
//                                  written, and `mark` for a Screenshot's) shows on the panel of view (its host) now,
//                                  measured with each camera drawn: a model's follows its surface at the pose shown;
//                                  `written` the pose it was written at in words while the panel shows another (50 %),
//                                  else null; without, at its point
//   pinNode?(thread, mark) → node  the node a note's pin (or with `mark` a Screenshot pin) is on, which the content's
//                                  hit at its place must name for the pin to show in front of the surface (Pins.jsx);
//                                  without, a pin is in front unless the hit there is nearer
//   hides?(hit, pin, nearer) → boolean
//                                  whether the content's hit at a pin's place on the screen hides it (its pin at 40 %),
//                                  `nearer` whether the hit is more than 1 cm nearer than the pin; without, the hit of
//                                  another node than pinNode's, or a nearer one, does (Pins.jsx)
//   media(ctx) → {toScreen(p), toMedia(p), space: 'screen' | 'world-xz' | 'image' | 'frame' | 'time-hz'}
//                                  how a note's marks are kept (data.shapes[].space; none: 'screen') and drawn on a
//                                  panel's notes layer, ctx = {size: {width, height}, view, state (the view state)}; a
//                                  mark kept on the screen shows only at its note's view, one kept in the world (or on
//                                  a picture, in its 0–1 units; on a video's frame, 'frame', 0–1 of the frame; on a
//                                  sound, 'time-hz', [seconds, Hz]) wherever the camera is
//   noteKinds?: string[]           the kinds of note (notes/keys.js) it writes in the composer, whose drafts a reload
//                                  opens again (["pin"] without)
//   holds?(draft) → boolean        whether a note draft with no text and no marks holds something of the content's own
//                                  (a scene's Adjust with a change), so another note beside the viewer keeps it
//   pinWords?(pin) → string | null a Screenshot pin with a hit (screenshotPin's) in words, which its row begins with
//   Tools?, Overlay?, Side?, Compose?
//                                  React components: the toolbar ({own, host}: host its view as it shows, onView,
//                                  phone, pin, onPin, notes, onNotes, onScreenshot), SVG children of a panel's pin
//                                  layer, in its CSS pixels ({own, index, view (the panel's host, or null), source (the
//                                  panel's), notes (its pins as Pins.jsx shows them, each with its `thread`, the
//                                  composer's with its `anchor`), panelOf() (its panel, null while there is none),
//                                  subscribe(fn) (fn after each camera a panel drew)}), the right column's cards after
//                                  the list of notes ({own, host}: host.onSent(thread, index) after a Send), and what
//                                  the composer shows under its title for the draft it writes ({own, draftKey, draft,
//                                  view (the host of its panel)})
//
//   opening?(state, {search, version, chrome}) → state
//                                  the view state the address opens with, as the content opens it (a model's
//                                  candidates, a panel each)
//   use?(host) → own               the content's state in the viewer, a React hook the viewer calls on each render
//                                  (Viewer.jsx gives `host`, whose note(index, kind, anchorOf) writes a note of the
//                                  content's own kind on the panel of that index as a pin is written: anchorOf(ctx)
//                                  makes its anchor with pinAnchor's ctx; it answers the draft's key, null for none):
//                                  what its components and slots take, and its part of the
//                                  viewer's ways, each optional: word (the look of the version on screen, as a
//                                  source's profile names it; null while it is read; "three" without), rig (the rig
//                                  of the moment, above), say(label, panel) (a panel's words, through
//                                  host.setWords), settings(next) (the view's settings changed to next by a named
//                                  view's ps, applied as its Settings popover applies them), react(patch, next) (a
//                                  change of the view, written), rested(now) →
//                                  keep(next) (the camera at rest: how the view written then is kept), resting()
//                                  (false: a rest is none), stopped(index, override) → patch and
//                                  stoppedWords(stopped) (a panel that stopped), goTo(anchor, index) → {patch, anew}
//                                  (Go to view's part besides the camera), input(event?) (any input on the box),
//                                  point(index, at) (the pointer over the panel of that index, at {x, y} of its CSS
//                                  pixels; index null: over none), press(index), click(at) (a click on the canvas
//                                  out of Pin mode, at {index, x, y} on a panel, or null), leave(), key(name, event)
//                                  → taken (the key's name as viewer-keys.js gives it), panelsChanged(), label (the
//                                  box's name; "3D view: <n> panels" without),
//                                  keys({pin, flip}) → the box's aria-keyshortcuts in order, given the viewer's own to
//                                  place among the content's (pin "N" with notes, flip "Space" in A/B flip, else
//                                  false; the viewer's alone without), alerts (above the box), below (under it, with
//                                  the chrome),
//                                  header(index, source, picture, roles) (a panel's while more than one shows),
//                                  under(index) and over(index, notes) (layers under the notes and over the pins;
//                                  notes the panel's pins, as Overlay takes them), dialog; and spiffaViewer's
//                                  (docs/automation.md): panelState(index) → {state, alert} | null (the panel's state
//                                  over one drawn, such as panel A's look with no build), info(view, index, source) →
//                                  the content's fields of info()'s panel (with `alert`, the words of a panel drawn
//                                  ready but not in the look asked for), live() → the view's fields the address does
//                                  not keep up with (the clock's t and play), animate(next) (setView's clip fields
//                                  on the clock) and step(seconds) (the clock held and moved on)
//   useSlot?(args) → slot          a panel's slot's state, a React hook Panels.jsx PanelSlot calls on each render: the
//                                  file it shows, its run key and states, and what shows while it loads (Panels.jsx
//                                  plainSlot is a content's without)
// }
export {};
