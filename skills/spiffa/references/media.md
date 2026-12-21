# Pictures, text, video and audio

Read this when you publish pictures, a plan or other text, a video or a sound, or read the owner's notes on one. Publishing, reading and answering in general are in SKILL.md.

## Pictures and text

Publish concept paintings, references, sheets and screenshots as image assets: `publish_version` with kind `image` and each picture in role `image`; a round's candidates `variant:a` … `variant:d`, which the owner picks from; extra pictures `reference`. Link them with `link_assets`: `made_from`, `plans`, `implements`, `reference`. Big pictures are fine: Spiffa makes zoom tiles. Never send pictures to the owner by other means when they are for review.

Plans and specs in git: `spiffa publish <slug> --git <file>` once (`publish_version` with `git: {path}`); every commit that changes the file becomes a version, with the commit's subject as its note. Commit before asking for review: uncommitted changes are not in Spiffa. Other text, such as a manuscript, is published as a file in role `text`.

Reading notes (`get_thread`, `list_threads`, or `spiffa threads ASSET --images DIR`, which writes the crops there):
- A pin on a picture: `concept.png at 1203,880`, in pixels of the file as it shows upright (a phone photo turned as its EXIF orientation says, as every size and crop Spiffa gives is; when you read the original file yourself, apply its EXIF orientation first, such as sharp's `autoOrient()` or PIL's `ImageOps.exif_transpose`); the crop of the picture around it shows the spot. A rectangle: `concept.png box 1100,800–1300,960 (200×160 px)`. A Screenshot: the marked picture and its numbered pins, each at its spot.
- A note on a video: `02:13.042–02:15.500 (frames 3193–3252 at 24 fps)`, frames counted from 0 at that rate, with `, at 25%, 40%` or `, from 10%, 20% to 40%, 65%` of the frame; on a sound: `00:12.000–00:14.500, 200–800 Hz`. `on its mix:today file near.wav` names the file.
- A passage: `plan.md lines 120–122, §6.4 "quote"`, then the quote in full. The quote is the markdown source: search for it in the file.
- "Moved on v14, now lines 130–132": the passage moved, or was reworded, and the note with it; its source there follows. "Outdated on v14": the passage is not in that version as it was, or the picture changed under the note: check whether it still holds.
- Answer each thread (`reply`), or name it in the `answers` (`--answers`) of the version that answers it.

Writing a note on a passage (`new_thread`): send the exact markdown source as `quote`, `anchor: {"kind": "text", "name": "plan.md", "quote": "…"}`, with `start` and `end` in code points when you have them. Spiffa fills the rest, and asks for a longer quote when it appears more than once.

## Video and audio

Publish every reviewable cut or mix as a version; test renders are drafts (`draft: true`, `--draft`), then `promote_version` the one to review. Roles:
- `video`: a video asset's file; several files when there are several cuts, each named by its file (`cut-a.mp4`, `cut-b.mp4`).
- `audio`: a sound.
- `mix:<mix>` with files named `<situation>.<ext>`: the listening room, a mix per row and a situation per column (`mix:today` `near.wav`, `far.wav`).
- `situation:<situation>`: that situation's reference (`situation:near` `ref-near.wav`).
- `variant:a` … `variant:d` for a pick, `reference` for others.

A vertical video with platform UI zones: pass `--file-meta <name>='{"uiZones":[{"name":…,"top":…,"bottom":…,"left":…,"right":…}]}'` (`meta` of the file in `publish_version`), each edge 0–1 of the frame, with the numbers read from your project's own source of them when you publish, never typed by hand. `get_thread`, `list_threads`, `get_asset` and `spiffa threads` give the zones back in words, each as percentages of the frame.

Listening rounds: one change per round, with `today`, the mix as it is, as the first mix. Check your numbers with your project's own checks before publishing; Spiffa does not replace them.

Reading notes on a video or a sound:
- Frames count from 0 at the version's review rate, given in the words: `(frames 120–179 at 24 fps)`; frame n starts at n / rate seconds.
- You get words, numbers and a picture, never sound: `Frame 120 of the playable copy, 1280 px wide` (the first frame of the range), or `Picture of the sound from … to …, the note's range and band outlined`; under a sound note its loudness, `Integrated −14.2 LUFS, true peak −1.0 dBTP on v4`. `spiffa threads ASSET --images DIR` writes them as `<id>-frame.png` and `<id>-sound.png`. Use the picture, and run ffmpeg on your own file for the range.
- "Outdated on v4": the frames or the sound changed there. "Moved on v4 to …": the same frames or sound sit elsewhere, at the times given. A re-render whose frames are not byte-equal outdates its notes.
