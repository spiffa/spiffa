# Scenes

Read this when you publish a scene or read the owner's notes on one. Publishing, reading and answering in general are in SKILL.md.

A scene is a `scene` asset, such as `scene-<kind>`: placed props on a terrain, seen as a map and in 3D, a version per state of the project's generator. It may have a path, a line it is laid out along (a corridor, a river, a track, a street); it works fully without one. A project publishes its scenes with its own exporter (its docs or skill name it), which writes draw lists of the format `spiffa-scene/3` (docs/scene-styles.md in Spiffa's repository, *A scene's draw list*). A version's files:
- `scene:<key>`: the draw list Spiffa draws; for a generated scene the key is the seed, `<seed>-rev` for a reversed one;
- `data:<key>`: the project's own data the draw list was made from;
- `kit`: the model kits its props are drawn from.

A project's own prop kinds (plain shapes for kinds no kit has, turns and tilts) and its scene cameras and layers (ids, labels, placements, what each layer shows) are its scene style: one its `spiffa.json` allows (`sceneStyles`; publish a scene with `--scene-style NAME` or MCP's `scene_style` when the project allows more than one), or the draw list's own `style` (docs/scene-styles.md).

A throwaway draft of a new place is its own asset, such as `scene-draft-<name>`: the draft and each variant published together as one version (`scene`, `variant:<x>`).

Reading notes on a scene (`get_thread`, `list_threads`, `spiffa threads scene-<kind>`), each in words:
- A pin: `scene:7 at (12.3, 0.4, -18.0), on ground, near shed-3 (shed) 4.2 m away; camera map`: the point, what it is on, the prop nearest it, and the camera. On a scene with a path its place along it follows the point: `, 54.2 m along the path, 2.1 m off its left edge`.
- A span: `scene:7 along the path 40.0–75.0 m, left side`; an area: `scene:7 area of 5 corners around (12.0, -18.0), 320 m²`; a Screenshot: the marked PNG and each pin's place.
- An Adjust on a prop: `scene:7 adjust shed-3 (shed) at 54.2 m along the path, left: 2.0 m toward the path, 0.5 m along it, turn -30°` (on a scene without a path `at (10.0, 0.0, 4.0): 2.0 m toward +x, 0.5 m toward -z`): the owner moved that prop by that much. Change the generator so the prop stands there, publish, and answer the thread.
- "Moved on v5": the path, or the prop the note is on, moved since the note, and the note with it; its spot is shown at the new place. "Outdated on v5": the note's spot cannot be matched on that version's draw list, or the draw list is missing: check whether it still holds.
