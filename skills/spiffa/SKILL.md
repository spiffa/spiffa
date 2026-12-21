---
name: spiffa
description: Use when you have a result the owner should review (an image, render, 3D model, scene, text, video, audio or a code branch) and publish it, when the owner asks to review or open something in Spiffa ("review this in Spiffa", "open it in Spiffa"), when the owner says "check Spiffa" or asks about their Spiffa comments or feedback, or when you wait for their verdict. Spiffa is the owner's review suite on the local machine, with numbered versions of assets, comment threads on spots of them, verdicts, and GitHub-style reviews of local git branches.
license: Apache-2.0
compatibility: Needs Spiffa running on the local machine, with its MCP server or the spiffa command
---

# Spiffa: the owner's review suite

Spiffa keeps the owner's reviews on the local machine: assets (code, text, images, 3D models, scenes, video, audio) with numbered versions, the owner's comment threads on spots of them, and verdicts. You publish versions, read the threads that await you and answer them. Use the `spiffa` MCP server's tools first; the `spiffa` command does the same where MCP is not there.

## Publish

Publish every result the owner should review as the next version of its asset: `publish_version` with the asset's slug (such as `char-06` or `char-06/head`), files by absolute path on the local disk, each with a role (`image`, `model`, `text`, `render:front`, `variant:a`…), and a note on what changed and what to look at. A new asset needs its kind. A test build is a draft (`draft: true`): never the newest version and no notice to the owner; `promote_version` makes it the newest later. Give the owner the URL it answers with.

Always pass your working directory as `project`: every tool on a project's data takes it; only the tools that name a thread by its id do without. Call `get_project` when you start work on a project: it gives the project's handle, the folders you publish from, its looks and scene styles, the decisions in its `assets.json`, and its guide. A project's guide adds to this skill and never replaces it. Files are published only from the allowed folders: your checkouts of the project, the roots its `spiffa.json` gives, and `SPIFFA_ROOTS`. A project's `spiffa.json` changes only when the owner allows it in Spiffa, so editing it gives an agent nothing.

Slugs are flat (`char-06`); a `/` names a part of the asset before it (`char-06/head`), and a new slug with a `/` whose asset does not exist is refused. Group assets with a category instead: `--category environment/trees` (`category` on `publish_version`); `spiffa category ASSET CAT` (or `publish_version` with `category` alone) sets it later; a part shows its asset's. Commit `assets.json` when the answer says it was written.

## Read and answer

- `list_threads` with `awaiting_only` and `project` (any folder of your checkout: your working directory, as for `publish_version`) lists the threads that await your answer in your project, each spot in words. A `SessionStart` note "Spiffa: N threads await…" means the same.
- Answer every thread that awaits you, where it is, with `reply`: what you changed, or why not. Treat each as a review comment.
- When a version fixes a thread, resolve it with `resolve` and `fixed_in` naming that version (or `reply` with `resolve: true` and `fixed_in`), so the owner checks it there; or publish the version with `answers` naming the threads.
- `get_asset` shows each version's verdicts and picks with their text: what a request for changes asks, and which candidate the owner picked. Answer a request for changes with a new version, or with a comment on the asset.
- A version the owner declined ("The owner declined …", with the reason when given) means no: don't use it, and don't keep fixing it unless the owner asks. Nothing is owed back. A new direction, published as a new version, is fine.
- `new_thread` asks the owner about a spot, or in general.
- When a verdict or feedback says `assets.json updated in <folder>`, commit that file (and the reference picture it names) with your work on that folder's branch. Spiffa never commits. When it says `assets.json change held for a branch`, pick it (below). Bring an accepted version's files into the repo in your own commit; Spiffa warns on the asset until the committed bytes match.

Never poll. When you wait for a verdict, call `wait_for_feedback` with the `asset`, or your checkout's `project` (pass your session id as `session` to it, `publish_version` and `list_threads`), or let the owner say "check Spiffa".

## assets.json changes waiting for a branch

Spiffa never writes `assets.json` in a project's main checkout. An approval, a category, a use, a decision or a reference whose write would go there is held as a pending change ("assets.json change held for a branch …").
- Before you finish work in a project, run `spiffa assets pending` (or `list_assets` with `pending: true` and your `project`).
- Pick the changes of the assets you worked on, and any you judge belong in your branch: `spiffa assets pick ASSET...` (or `--all`) from your own worktree, or `list_assets` with `pick` and `project` your worktree. It writes them into that worktree's `assets.json` and names any field your branch had changed itself that it overwrote.
- Commit `assets.json` (and a reference picture it names) with your work. Once it reaches main, the change is done.
- Never edit `assets.json` in the main checkout yourself. A main checkout already left with uncommitted `assets.json` edits: `spiffa assets adopt` asks the owner to hold them as pending changes and restore the file.

## Decisions

When the owner's newest comment on a thread asks you to Make a decision:
- Read the thread, then the asset's decisions with `list_decisions` (`spiffa decision list ASSET`).
- Write one short decision with `write_decision`, the thread in `from` and the reference entries it rests on in `refs`. When a similar decision exists, update it (`id`) or retire what the new one supersedes (`retire`) rather than add an overlapping one.
- Quote no conversation: the decision is read by the whole team in `assets.json`, the threads are not.
- Commit `assets.json` with your work on the folder's branch the answer names.

## Links

Give the owner the URLs the tools answer with. When the owner wants to look from a paired device or is away from the local machine, give the remote link: the answers of `publish_version`, `promote_version`, `open_code_review` and `new_thread` add it as ` · remote: <URL>` while remote access is up, and `get_link` gives both links, local and remote, to the Assets page, an `asset`, a `version` or a `thread`. Only paired devices open a remote link. Never store or reuse a remote link from an earlier session: its address may change (a quick tunnel's does whenever it restarts), so ask Spiffa again. Never make or pass on a pairing link: only the owner pairs devices. To get the owner's attention, say so in your own tool, with the link from `get_link`.

`replaces` from the asset that keeps the work to an older duplicate, which is then archived (`archive_asset`); the older one shows Replaced by.
A wrong slug: `spiffa rename OLD NEW` (`request_cleanup` with `rename_to`), allowed by the owner; parts follow and the old slug keeps leading there. `--entry-of OLD-DUPLICATE` takes the duplicate's assets.json entry.

## Code reviews

When the owner asks to review or open code in Spiffa ("review this in Spiffa", "open it in Spiffa"), open the review yourself: `open_code_review` with one branch, a stack (each against the one before) or a range such as `main..feat`. Diffs come from commits only: commit first (ask the owner), and commit fixes on the reviewed branch, as each new head becomes the review's next version. To say what a version changed, call `open_code_review` again with a `note` (`spiffa open --note`); never `publish_version` on a code review. Its threads are on diff lines, shown as path:line with the quoted code.

## Who you are

`spiffa` runs as the agent your harness marks (Claude Code, Codex, Gemini CLI, Cursor, Copilot, opencode and others). Run `spiffa whoami`: if it says the owner, pass `--as <your-client>` (such as `gemini-cli`) or set `SPIFFA_AGENT`. Never run `spiffa pair`, never pass `--owner`, and never print a token.

## The command

`spiffa` starts the server when needed. The commands you need most:
- `spiffa publish ASSET --file ROLE=PATH... [--kind KIND] [--note TEXT] [--draft] [--answers ID,ID] [--category CATEGORY]`, `spiffa promote ASSET N`
- `spiffa inbox` (what awaits you in this checkout's project, on every asset), then `spiffa threads ASSET --awaiting` (`--all`, `--json`, `--images DIR`) for each asset it names; `spiffa threads` without an asset reads only this checkout's code review
- `spiffa reply ID "TEXT" [--resolve [--fixed-in N]]`, `spiffa resolve ID [--fixed-in N]`
- `spiffa wait [ASSET] [--timeout S] [--session ID]` waits for the owner's next feedback
- `spiffa open [branch...] [--note TEXT]` opens a code review of this checkout
- `spiffa url [ASSET [N]] [--thread ID]` prints the local link and the remote link

Every command with its options: [references/commands.md](references/commands.md), or `spiffa help`.

## More

Read a reference when your work needs it:
- [references/models.md](references/models.md): 3D models (roles, LOD levels, parts, a project's own look, notes on a model), your own pictures of a model with `spiffa capture`, and lineups of several models.
- [references/scenes.md](references/scenes.md): scenes, their draw lists and scene styles, drafts of a new place, and notes on a scene.
- [references/media.md](references/media.md): pictures (concepts, references, sheets, screenshots), plans and other text, video and audio, and the notes on each.
- [references/commands.md](references/commands.md): every `spiffa` command with its options.
