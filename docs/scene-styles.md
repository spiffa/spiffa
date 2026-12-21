# Scenes and scene styles

What a scene's draw list holds, and how a project teaches Spiffa's scene viewer its own prop kinds, cameras and layers:
for agents, scripts and people who publish scenes or write a project's scene styles. The overview of Spiffa is in the
[README](../README.md).

## A scene's draw list

A scene is a set of placed props on a terrain, seen as a map and in 3D. A version of a `scene` asset holds one draw list
or more, each a file of role `scene` or `scene:<key>` (such as `scene:7` for a generated scene's seed 7), a JSON object of
the format `spiffa-scene/3` (`internal/scene/drawlist.go`, `page/src/viewer/scene/drawlist.js`):
```
{
  "format": "spiffa-scene/3",
  "scene": "yard-t",
  "seed": 7,
  "size": 120, "n": 201, "heights": [...], "colors": [...],
  "props": [{"id": "shed-3", "kind": "shed", "asset": "shed", "kit": "buildings.glb", "position": [10, 0, 4],
             "yaw": 1.2, "scale": 1, "tilt": 0, "fit": [2, 1.5, 3]}],
  "path": {"points": [[0, 0, -50], [0, 0, 0], [30, 0, 30]], "distances": [0, 50, 92.4], "width": 4},
  "water": [{"id": "pond-1", "center": [-30, -0.2, 30], "radius": [8, 5], "outline": [[8, 0], ...]}],
  "overlays": [{"kind": "ring", "role": "pin", "points": [[5, 0, 5]], "radius": 2, "label": "Gate"}],
  "marks": {"poi": 40},
  "layers": {"plots": [...]},
  "style": {...}
}
```
- `format` is `spiffa-scene/3`, or another family's `<name>-scene/3` (lowercase letters, digits and `-`); any other is
  refused. `scene` names it, `seed` and `request` are a generator's.
- The terrain is a square `size` metres across, centred on the origin, of `n` × `n` `heights` (index `ix*n+iz`, at
  x = (ix/(n−1) − 0.5)·size and z likewise; y is up), with `colors` (r, g, b from 0 to 1 per height) if it has them.
- `props` are what is placed: `id`, `kind`, the kit node `asset` in the kit file `kit` (none: drawn by the style's shape
  of its kind, else a magenta box), `position`, `yaw` in radians, `scale`, and the optional `tilt`, `fit` (half sizes the
  model is stretched to) and `quat`.
- `path` is optional: a line the scene is laid out along, such as a corridor, a river, a track or a street. Its `points`
  run from its start to its end, `distances` are each point's metres along it (none given: its length on the ground),
  and `width` its width (0 for a line). Where a scene has a path, notes also tell their place along it, a span notes a
  stretch of it, the cameras and layers may name places along it, and two arrows show its direction. A scene without
  one works fully: notes are told by their point, what they are on and the prop nearest them.
- `water`, `overlays`, `marks`, `layers` and `style` are for the page: water shapes, overlay lines, rings and labels,
  values the style's cameras and layers name by their field, lists the style's layers draw, and the draw list's own
  style ([below](#where-the-style-comes-from)). Spiffa reads no other key; an exporter may write its own.

## Scene styles

Spiffa's scene viewer knows no prop kind, camera or layer of a project's: a prop whose kit has no node for it is a
magenta box, a prop turns by its yaw alone, and Spiffa names only its generic cameras and layer
([below](#spiffas-own-cameras-and-layer)). A project adds its kinds, its cameras and its layers with a scene style, a
JSON object (`page/src/viewer/scene/style.js`, checked by `internal/scene/style.go`):
```
{
  "shapes": {"crate": {"box": [1, 1, 1], "colour": "#806040"},
             "barrel": {"cylinder": [0.4, 0.4, 1.0], "segments": 16, "axis": "x", "colour": "#5a6470"}},
  "nodes": {"rock-polished": "rock"},
  "turns": {"log": 90},
  "tilts": ["fence"],
  "cameras": [
    {"id": "overview", "label": "Overview", "look": [{"kinds": ["house", "hall"]}, {"path": "middle"}],
     "from": {"look": true, "offset": [60, 45, -60]}},
    {"id": "gate", "label": "Gate", "look": {"path": "start", "by": 20, "up": 1.2},
     "from": {"path": "start", "along": -8, "ground": 1.6}},
    {"id": "lookout", "label": "Lookout", "look": {"path": "marks.poi"}, "from": {"field": "marks.lookout", "up": 1.7}},
    {"id": "posts", "label": "Posts", "frame": {"kinds": ["post"]}, "direction": [0, 1, 0]},
    {"id": "plan", "label": "Plan", "projection": "orthographic", "shows": 80, "frame": "all"}
  ],
  "layers": [
    {"id": "pins", "label": "Pins", "overlays": "pin", "on": true},
    {"id": "paths", "label": "Paths", "field": "layers.paths", "shape": "band", "width": "width"},
    {"id": "plots", "label": "Plots", "field": "layers.plots", "shape": "rectangle", "text": "use"},
    {"id": "posts", "label": "Posts", "kinds": ["post"], "radius": 2}
  ]
}
```

### Shapes, nodes, turns and tilts

`shapes` are a kind's plain shape, drawn where no kit node is, standing on its origin: a `box` of its sizes, or a
`cylinder` of its top and bottom radii and its height, lying along `axis` (`y`, the default, `x` or `z`), with
`segments` round it (default 32), in `colour` (`#rrggbb`, default grey); a fitted prop stretches it to its `fit`. `nodes`
give another kit node name to try for an asset's (after `<asset>_runtime` and the asset's own name). `turns` turn a
kind's shape about up, in degrees, on top of its yaw; `tilts` are the kinds that lean by their `tilt`, about their own z
after the yaw.

### Cameras

`cameras` are the Cameras menu's cameras, in its order. Each has an `id` (letters, digits, `-`, `_` and `.`, up to 64,
but not 1 to 9, the bookmarks), which the address's `preset` and a note's camera keep, and a `label`, the menu's words.
It is `"projection": "perspective"` (the default, shown in 3D, with `fov` in degrees, default 50) or `"orthographic"`
(shown in Map, `shows` metres from top to bottom, default the terrain's side). It is placed one of two ways:
- `frame`: `"all"` (the terrain), `{"kinds": [...]}` or `{"items": [...]}` (the props of those kinds or ids): it looks
  at the middle of their bounds from `direction` (`[x, y, z]`, default `[1, 0.75, -1]`), as far back as keeps a sphere
  round them, of 1 m at least, in its field of view;
- `look` and `from`: what it looks at and where it stands, each a place or a list of places, of which the first the draw
  list has wins. A place is one of `{"point": [x, y, z]}`; `{"path": S}`, the path's centre line `S` metres along it:
  metres, `"start"`, `"middle"`, `"end"`, or the field of a number in the draw list (`"marks.poi"`), moved `by` metres
  along the path (none on a scene without a path); `{"kinds": [...]}`, the first prop of any of those kinds;
  `{"items": [...]}`, the first prop of any of those ids; `{"field": "<field>"}`, the point `[x, y, z]` the draw list
  holds there (`"marks.spots.0.position"`: keys and list indexes joined by dots); and in `from` only `{"look": true}`,
  the point it looks at. The place is then moved, in this order, `along` metres the way the path runs there (+z away
  from the path) and `left` metres to its left (+x), by `offset` `[x, y, z]`, and set `ground` metres above the ground
  there or raised `up` metres.

A camera whose places the draw list does not have is listed, disabled, "Not in this scene file".

### Layers

`layers` are the Layers menu's layers, in its order, each listed while the draw list has anything for it. Each has an
`id` (the address's `layers`, as a camera's), a `label`, `on` (`true`: on while the address names no layers) and what it
shows, one of: `overlays`, the draw list's overlays of that `role`, each drawn as its `kind` says (a polyline, a ring, a
label); `field`, the list at that field of the draw list, each item drawn as `shape` says: `line` (the default, through
its `points`), `band` (along its `points`, as wide as its key `width` says, or its key `halfWidths` at each point, else
`half` metres each side, 0.5), `rectangle` (its `center`, `size` `[x, z]` and `yaw`), `stretch` (the path from its
`start` metres along it to its `end`, as wide as the path; none on a scene without a path) or `ring` (round its `position`, `radius` metres); `kinds` or `tags`,
a ring of `radius` metres (default 1) round each prop of those kinds, or with any of those `tags`; or `"all": true`,
every overlay and every list under the draw list's `layers`, as lines. `text` names the item's key whose value is
written at it.

### Spiffa's own cameras and layer

Spiffa's own cameras and layer are its whole generic set: the camera `map` ("Map": top-down, orthographic, over the whole
terrain from 300 m, with +z up the screen) and the camera `overview` ("Overview": `"frame": "all"`), always first, which
a style may define again but not take away; and the layer `all` ("All": `"all": true`), only while no style defines a
layer. A note, a bookmark or an address may name a camera or a layer by an id the data does not define (an older
style's, say): the note shows at its own camera, and the page names the id and says "this camera is not in this scene's
data" (a layer: "This layer is not in this scene's data").

### Where the style comes from

The style comes from two places, the later winning: per kind for `shapes`, `nodes` and `turns`, per id for `cameras` and
`layers` (a later one of an id takes the earlier one's place in the order; a new id goes after), its `tilts` whole. The
first is a style of the scene's project: its `spiffa.json` names its styles (`sceneStyles`, `{name: file}`,
[*Projects and spiffa.json*](projects.md)), and the allowed settings hold each style's text, which the server serves at
`GET /api/scene-style?project=<handle>&name=<name>`, read at each scene's load. A scene names its style when it is
published (`spiffa publish --scene-style NAME`, MCP's `scene_style`), which must be one its project allows, else a 400
that names those it allows; a scene that names none is drawn with the project's style when the project allows exactly
one, else with none. Then comes the draw list's own `style`. A style file that holds another key, a shape of neither a
box nor a cylinder, or a camera or a layer that breaks a rule above (no id or label, an id twice, a camera placed
neither way, a layer showing nothing or two things), is refused when Spiffa reads `spiffa.json`, so it never reaches the
owner's allow.

