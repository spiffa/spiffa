# Spiffa page on HeroUI: UI spec

The review page is a plain React single-page app on [HeroUI v3](https://heroui.com) (`@heroui/react` + `@heroui/styles` 3.2.x) and Tailwind CSS v4. There is no app framework and no framework server: the `spiffa` binary serves `public/index.html` and the built files in `public/dist`, which `make page` copies into `web/dist` for it to embed. The HTTP API and the CLI are described in [docs/http-api.md](../../docs/http-api.md) and [docs/commands.md](../../docs/commands.md); this file covers the page.

## 1. Build and setup

| Piece | How |
| --- | --- |
| Styles | `src/app.css` is the Tailwind input: `@import "tailwindcss" source("../src");` then `@import "@heroui/styles";` (the order HeroUI's quick start asks for), the font and code-size tokens, and Spiffa's diff rules. `source("../src")` limits Tailwind's class scan to the page's source, so the docs, README and CLI add no classes and a clean build reproduces `public/dist`. |
| CSS build | `npm run build:css`: Tailwind's own CLI (`@tailwindcss/cli`) compiles `src/app.css` to `public/dist/tailwind.css`. |
| JS build | `npm run build:js`: esbuild bundles `src/main.jsx` (which imports that CSS and the two font packages) into `public/dist/app.js` and `public/dist/app.css`, with the font files beside them. |
| `npm run build` | removes `public/dist`, then runs both. `npm run dev` watches both. |
| Provider | none: HeroUI v3 needs no provider. `main.jsx` mounts `<Toast.Provider />` once, then `<App />`. |
| Fonts | Inter (`@fontsource-variable/inter`) for text, Geist Mono (`@fontsource-variable/geist-mono`) for code, set as `--font-sans` / `--font-mono` in `@theme`. |
| Icons | `@gravity-ui/icons`, the set HeroUI's own examples use. Decorative icons get `aria-hidden`; icon-only buttons get an `aria-label`. |
| `public/index.html` | loads only `/dist/app.css` and `/dist/app.js`, plus the inline theme script (section 2). |

Rules for every file in `src/`:

- **Tokens only.** Every colour, radius, shadow and font comes from HeroUI's theme through Tailwind utilities (`bg-background`, `bg-surface`, `bg-surface-secondary`, `bg-default`, `text-muted`, `text-accent`, `text-success`, `bg-danger-soft`, `border-separator`, `rounded-3xl`, …) or its CSS variables (`var(--accent)`). The syntax colours are the one exception to HeroUI's tokens and come from Tailwind's palette variables (section 5). No hex, `rgb()` or `oklch()` in Spiffa's code, and nothing branches on the theme in JS: the variables switch.
- **HeroUI components for everything HeroUI has**: Button, Link, Chip, Card, Surface, Typography, Tabs, ListBox, Table, Checkbox, TextArea, TextField/Input, Form, Popover, Dropdown, Tooltip, AlertDialog, Alert, Toast, Drawer, Disclosure, Avatar, Kbd, ProgressBar, ScrollShadow, Skeleton, Spinner, ToggleButtonGroup, EmptyState. The diff table is the only element Spiffa draws itself (HeroUI has no diff component).
- **Typography** for page titles (`Typography.Heading level={1}` at HeroUI's h2 size, `text-3xl`), section headings (`level={2}` at the h5 size, `text-lg`), descriptions (`Typography.Paragraph`) and inline commands (`Typography.Code`). Sizes are overridden with a Tailwind class rather than `render`, which React Aria warns about in a development build when the element differs from the type.
- Whole class names only (`bg-success-soft`, never `bg-${x}-soft`), because Tailwind scans `src/` for them.
- HeroUI props: `onPress`, `isDisabled`, `isSelected`, `isOpen`/`onOpenChange`; `TextArea` and `Input` take native `value` / `onChange(event)`.

## 2. Light and dark

- Dark is the default. The header carries a `ToggleButtonGroup` (Dark / Light / System, icon buttons with tooltips), driven by HeroUI's `useTheme("dark")`, which stores the choice in `localStorage["heroui-theme"]`, resolves System with `prefers-color-scheme` and follows OS changes.
- No flash: an inline script in `public/index.html`, before the stylesheet, reads the same key and puts the class and `data-theme` on `<html>` before the first paint. The hook later applies the same value.
- The choice is per origin, so a test server on another port starts dark.

## 3. Layout

The heroui.com docs shell, with the EDS research's hierarchy (one content column, no box in a box):

- **Routes** (`App.jsx`), the addresses the server serves the page at: a project's (section 39) `/p/<handle>/` its asset list (section 10), `/p/<handle>/a/<slug>` an asset of it and `/p/<handle>/a/<slug>/v/<n>` version n of it, `/p/<handle>/requests` its Requests view (section 23) and `/p/<handle>/settings` its settings (section 41); `/projects` the project list (section 40); `/` the project used last on this device, else the project list (section 39); `/p/-/a/<slug>[/v/<n>]` an asset in no project (its one address; `/a/<slug>` is the old address, which the server leads there), `/devices` the owner's paired devices and agents' tokens, `/pair` pairing a device, `/requests` the machine's requests (section 23). An asset's address reads from its end: a slug may hold `/` but never a part `v` followed by a number, so a trailing `/v/<n>` is always the version. A thread is `#t-<the thread id's first 8 characters>` on its version's address. `api.js` `assetUrl(slug, n)` makes the address in the current project, `/p/-/a/…` outside one, as the server's `api.AssetURL`. The server leads an old `/a/<slug>` to its asset's address: in its project, or `/p/-/a/<slug>` for one in no project that alone has the slug, or, when several have the slug (an asset in no project counts), to the one asset of it created before the projects migration, which the old address named, else to `/projects?slug=<slug>`; `/p/-/a/<slug>` is the asset in no project of a slug (`-`, `project.js` `NO_PROJECT`, a handle no project takes): there `addressHandle()` is `-`, so its API calls carry `project=-` and `assetUrl` keeps its addresses there, while `currentHandle()` is null (no switcher, no project remembered, every event heard); a slug no asset in no project has leads (302) from `/p/-/a/` to the one project's asset that has it, or to `/projects?slug=` when several do; another asset a link names opens, and is compared, in its own project (`project.js` `otherAsset`, the link's `fromHandle`/`toHandle`, `Linked.jsx` `linkedApi`), an asset in another project than the page's is named `<handle>:<slug>` (`-:` for none; `links.js` `linkedOf` gives each link's other end so, `project.js` `assetName` shows it as "char-06 (garden)"), in Compare's `?vs=<handle>:<slug>@<n>`, panel sources and a lineup's members of such a lineup, and the API reads it as that project's asset; Linked shows a row's project when it differs from the page's; an old `?vs=<slug>@<n>` is the linked asset of that slug when exactly one link has it (`linkHandles`/`otherProject`), else the page's project's; the `/assets` list asks for its assets with `project=-`; a new asset made from `/assets` opens at its project's address; an old slug of a renamed asset is answered with a 308 to its slug now (the query kept); the asset page also replaces an old slug in its address when the API answers another (`replaceState`).
- **Header** (`Chrome.jsx`): sticky, 56 px (`--spiffa-topbar-h`), the canvas colour, no border. "Spiffa" at the left (a link to `/`, on the side panel's text edge at 1024 px and up), in a project the project switcher (section 39), the compare chip while comparing once the compare Alert has scrolled away, and at the right, locally only, a ghost icon link to **Devices** (`Smartphone`, tooltip "Devices"; while remote access is on, up or down, an 8 px dot at its corner in the success colour of text on a soft ground, and its name and tooltip "Devices: remote access is on", read again every 30 s and as the page comes back on screen; shown when `GET /api/health` answers `local`, which remote health never does), then the theme switch. Below 1024 px a ghost icon button opens the side panel drawer. `html` keeps `scrollbar-gutter: stable`, so the header controls do not move when a short tab drops the scrollbar.
- **Banners** (a newer version, live updates off; `Banners` in `Chrome.jsx`): a sticky stack at the top of the content column, under the header, so the side panel never moves. Their height goes to `--spiffa-banners-h`; file headers stick at `--spiffa-sticky-h` (header plus banners).
- **Side panel** (`SidePanel.jsx`, 264 px, on the canvas, 13 px `text-nav` labels as the docs navigation): "← Assets" (a link drawn with `buttonVariants`), the asset's name (a 14 px `h2` with muted arrows, `TitleChain` from the asset list, breaking only after an arrow), and under it in muted 12 px its kind and where it comes from (a code review's checkout folder, else its project folder, else its slug). Then, for a code review, **Pull requests** (a `ListBox` of the version's items; every row has a leading 16 px muted pull request icon; the current one is a `bg-default` pill; the item's head commit in mono; an accent Chip with the item's open thread count) and **Files** (a `ProgressBar` "n of m viewed", then a `ListBox` grouped by directory with `ListBox.Section` + `Header`, a coloured status icon per file, the name wrapping rather than truncating so names that differ only at the end stay apart, `+a −d` or a green check when viewed); for any other kind, **Files** and **Linked** (section 14). Every text and icon starts on one edge (32 px at 1440): the `ListBox`es take `-mx-1` to cancel their padding, so only the grey pill reaches 8 px past it, as in heroui.com's docs navigation. It shows on every tab and scrolls on its own. The file the diff is at is marked while Files changed is open.
- **Drawer** below 1024 px: the same side panel in a left `Drawer`, controlled through `Drawer.Backdrop isOpen/onOpenChange`; picking a PR, a file or a linked asset closes it.
- **Content column**: the page header, the compare indicator, then `Tabs`. Every block in it shares the column's right edge, the page header's actions included; comment text keeps its own `max-w-[90ch]`.

## 4. The asset page: header and tabs

The asset page (`/a/<slug>[/v/<n>]`, `Asset.jsx`, its heading in `AssetHeading.jsx` and its loading and failed states in `AssetStates.jsx`) reads the asset (`GET /api/assets/<slug>`, which also records a code review's moved heads), the version on screen (`GET …/-/versions/<n>`) and the asset's threads of every version (`GET …/-/threads`). Without `/v/<n>` it shows the newest version that is not a draft (else the newest draft) as it was when the page loaded: a version published later shows the accent banner "v4 is the newest version" ("feat moved to a4f3016." for a code review, else "Published by Claude Code just now.") with a primary **Show v4**, never a jump under the reader. An asset that had no version when the page loaded shows its first version as it comes, in place of "No version yet". A thread link (`#t-<id8>`) opens Conversation (and a code review's item of the thread) and scrolls the thread into view once the version on screen is drawn, and for a code review once its item's diff is drawn too, since line threads take the diff's order then; it waits for that, and for the thread to be drawn, for up to 10 seconds. The address keeps the link, so a reload brings the thread into view again.

- **Kicker**: muted "\<Kind> · \<place>": the kind (Code, Text, Image, 3D model, Scene, Video, Audio), then a code review's repository (the folder above its git common dir, so a review opened in a worktree names the repository, not the worktree's folder) or the project's folder name; a stack of more than one branch adds "Pull request 2 of 4".
- **Title**: the asset's name, 30 px semibold (`Typography.Heading level={1}`, `text-3xl`, `TitleChain`).
- **Actions** on the title's line, at its right, wrapping under it on a narrow screen (never a sideways scroll): the **version picker** (`VersionPicker.jsx`, a HeroUI `Select`, a 176 px trigger as tall as the small buttons beside it, reading "v13", plus a "Draft" chip for a draft; its popover, 384 px, newest first, one row per version: "v13" then muted " · 2 hours ago · Claude Code · In review", an accent "latest" Chip on the newest version that is not a draft, the chosen row's check; a **Drafts** `Switch` above the list shows draft versions, off unless the version on screen is one, and only there when the asset has drafts). A version that holds your unsent drafts, a general or line comment begun on it, has a small accent dot after its row's words ("v1 has your unsent comments" to screen readers), and the trigger shows the same dot after "v13" while another version holds one, so a comment begun on v1 remotely is not out of sight on v2 locally. Picking a version goes to `/a/<slug>/v/<n>` without a reload, keeping a code review's item and dropping a comparison. While the version is on its way the header, the side panel's frame (← Assets, the name and place), the drawer, the kicker, the title and the picker stay, and only what is the version's waits for it in skeletons (section 8), so nothing flashes and open composers keep their state. Then **Compare** (secondary; section 9) and, on a version that is not a draft, the verdicts' split button, **Approve** with an arrow to **Request changes** and **Decline** (section 13), and last, apart, the asset's quiet **Archive** (section 13). While the version is on its way, Compare and the verdicts' split button are drawn disabled as the asset's list of versions tells (none on a draft), so the actions row keeps its size and the content under it does not move.
- **Pairs**: a `dl` of label/value pairs: **Version** ("v3", a muted label when the agent gave one, a "Draft" Chip), **Author** (a 20 px avatar as in threads, and the name; "Spiffa" for a code version Spiffa recorded, with the same `Avatar` showing the letter "S"), **Source** (a code review: the item's branch and commit as small secondary mono `Chip`s with an icon, then muted "on \<base>"; any other kind: the values the agent sent (`source`, such as branch, commit, build, tool) joined by " · ", a commit cut to 7 characters, an empty value left out, so no "· ·" shows; a muted "—" when it sent none), **Status** (the asset list's soft Chip, section 10), **Files** (a code review: `+added −deleted n files` in success / danger / muted text, the drawn diff's, so in a comparison they match the tabs' counts, "—" until it is drawn; any other kind: "n files · 1.2 MB", with " · 1 missing" when some of its files are missing (section 21), and "1 file missing" when all of them are; the size is of the files Spiffa stores, so a text in git, whose file's bytes live in git, reads "1 file").
- **Note**: the agent's change note (a code version's: the subjects of its new commits) as a `Typography.Paragraph` (`text-sm`, lines kept, `max-w-[90ch]`). A note longer than 6 lines (as drawn, wrapped lines too) is cut after its sixth line (`max-h-36`, no ellipsis), with a small ghost **Show more** under it, which then reads **Show less**, so a long note never pushes the tabs below the fold.
- **Phone** (below 640 px): the pairs and the note fold into a collapsed `Disclosure` "Details" right under the title and actions, so the tabs and the viewer start above the fold. Landscape and wider screens show them open, as above.
- `Tabs` (primary, segmented), each with a plain muted count; a count still loading holds its place with an invisible "—", so the tab keeps its width. A code review: **Conversation**, **Commits**, **Files changed** (sections 5 and 7). Any other kind: **Conversation** and **Review** (section 14). The track hugs its tabs (`w-auto`, `self-start`) and scrolls inside the column on a narrow screen (`max-w-full`). The chosen tab is kept in `sessionStorage`; one this kind does not have opens Files changed or Review.
- **Live** (section 11): `useLive({asset})`; every event on the asset reloads the asset, the version and the threads (events within 150 ms of each other once), so statuses, verdicts, picks and agents' replies show without a reload. The page polls nothing of its own.

## 5. Files changed

- One borderless `Card` per file (`bg-surface`, 24 px radius), 16 px apart. Its header sticks under the page header and banners, on a `bg-background` backing, so rows scrolling under its rounded corners never show: a ghost chevron to collapse (tooltip), the path in mono (directory muted, name in the foreground, renames as `old → new`), a soft status `Chip` only when the file is not just modified, `+a −d` (a zero muted), and a **Viewed** `Checkbox` at the right. Checking Viewed collapses the card. A collapsed card opens when a composer in it opens, or opens again after a reload (a line, reply or edit draft in a Viewed file), so no draft is hidden; one the owner collapses with a composer open keeps the composer and its draft, and expanding it shows them.
- Body messages ("Binary file not shown.", "Large diffs are not rendered by default." with a secondary **Load diff** button, "Too big to show here: 40,000 lines added, 12 deleted." for a file the server sent without its patch) are centred muted text inside the card, no extra box.
- A Markdown file's card can show the file rendered, with passage notes (section 31).
- Loading: a `Spinner` line and three skeleton cards, each a header bar and five quiet 12 px line bars of varying width. Failure: a danger `Alert` with **Try again**. No changes: the shared state card.

### The diff table (Spiffa's own)

A fixed-layout table in Geist Mono 13/20 (the `--text-code` token) that wraps long lines, so it never grows wider than its card (U4). Colours are all tokens (`src/app.css`):

| Row | Look |
| --- | --- |
| context | the card's `bg-surface` |
| added / deleted | `bg-success-soft` / `bg-danger-soft`, line numbers one step stronger (`*-soft-hover`), the `+`/`−` marker in `text-success` / `text-danger`. In dark, deleted rows use `bg-danger/12` and `/16`, the added rows' strength, so a long deletion is not a heavy band. |
| hunk header | `bg-surface-secondary`, 12 px muted |
| selected (composer open, jump target) | `bg-accent-soft` with a 2 px `var(--accent)` bar on the left |
| focused | HeroUI's focus ring (`outline-focus`) |

Syntax colours keep status colours for meaning: `--code-keyword` / `--code-string` / `--code-name` / `--code-punct` in `app.css` are Tailwind's pink, sky, violet and zinc (700/700/700/600 in light, 300/300/300/400 in dark), the pink/blue/violet of heroui.com's code blocks. Keywords and literals are pink, strings and numbers sky, names, types and attributes violet, punctuation and operators zinc, comments `--muted` italic, unclassed code the foreground. Light keywords stay above 4.5:1 on the added and deleted tints.

Interaction (unchanged from the EDS page): ↑/↓ move between lines, Enter or Space opens a composer on the focused line, clicking a line number opens one, and one accent 24 px "+" circle (`Button` primary, icon-only, out of the tab order) follows the hovered or focused line, inside the 28 px marker column. Files over 400 changed lines wait behind **Load diff**; rows are drawn only once a card comes within two screens. A file's rows are drawn in chunks of 500, each its own table with the same columns: a chunk draws its rows when it comes near (the first at once, the one holding a jump target at once), off-screen chunks skip layout through `content-visibility`, a thread or composer opening redraws only its own chunk, and ↑/↓ cross from one chunk's table to the next (U10).

## 6. Threads and the composer

- In a file card a thread is a `Surface variant="secondary"` block (16 px radius); in Conversation it is a `Card`.
- Each comment is one meta line: a small `Avatar` by the author's kind (you, the owner: HeroUI's solid default with a person icon, whose fill takes `bg-surface` on the inset block, where the default grey would vanish; an agent, such as Claude Code or Codex: soft accent with a robot icon), the author's name, then muted "7 minutes ago" (and "· edited" once its text changed). The text sits under the name. Attached pictures follow it, each fitted in a 16 px-radius box at most 320 px high that links to the file; any other attachment is a link with its name and size (section 18, "Attach"). A ghost "…" button shows on hover or focus (always on touch) and opens a `Dropdown` with Edit and a danger Delete.
- Above the comments in Conversation, the thread's facts as small Chips: "On v1" (default) for a thread written on another version than the one on screen, "Fixed in v13" (success) for one resolved in a version.
- Under the comments: a tertiary **Reply** and a ghost **Resolve conversation** / **Reopen conversation**, and at the row's right, while the thread waits for an agent's answer (`awaitingAgent`), a muted "Waiting for agent" with a clock icon. A resolved thread collapses to one `Disclosure` row ("Resolved", "Fixed in v13" when it says so, "You: first line", plus the muted mono `file:line` in Conversation) and its body is drawn only while open. A resolved thread that holds an open reply or edit composer is drawn open: an agent's live resolve under the owner's typing keeps the composer on screen, with its text, its caret and the focus, and a reply draft on a resolved thread opens it after a reload. Collapsing it by hand keeps the composer and its draft, and expanding shows them. Resolving or reopening keeps keyboard focus on the thread: its row after a resolve, Resolve after a reopen.
- Composer: a `TextArea` (secondary inside a Card, primary on the canvas and in an inset block), a muted hint with `Kbd` keys ("⌘ Enter to comment · Esc to cancel"; the Esc part only when there is something to cancel), a tertiary Cancel and the primary action, which shows HeroUI's spinner while saving. Cmd/Ctrl+Enter saves, Esc cancels. Only a composer the user just opened takes focus (with the caret after its text, so Edit appends); one drawn again by an item switch or a new diff stays still. A failed save keeps the text and shows a danger `toast` for 10 s ("The Spiffa server isn't reachable. Your text is kept.") with a **Try again** action that sends the text as it is then. The field stays editable while a comment is on its way: a sent comment clears the field and its draft (and closes a reply, line or edit composer), on the owner's other devices too, only while the text is still what was sent, so text typed during the send stays, as the draft, in a composer that stays open. A composer that opens before its draft has come from the server takes the draft when it comes, unless the owner has typed in it since.
- **Once only**: every new thread and reply carries a `clientId` (a random UUID) made at its first send; **Try again** sends the same one with the same text, so a request whose answer was lost on the way (remote access) makes one comment, not two. A text changed after a send that got no answer goes with a new `clientId`: it is a comment of its own, so the change is never dropped for the comment the first send may have made. The send that got no answer is kept outside the composer, by its draft key, so a composer drawn again (another version or tab) sends it again the same way; a composer that goes takes its **Try again** toast with it. A send that fails after its composer went still shows its toast: its **Try again** sends through the composer of the same draft key when one is drawn again, else the draft's text as stored, with the same `clientId` while that text is the one that went and a new one once it changed. The next comment gets a new one.
- Drafts are kept on the server, in memory first (section 12), and the set of open composers lives in `Asset.jsx` above the tabs, so live updates, tab switches, item and version switches and entering or leaving a comparison never lose them. After a reload, every line, reply and edit composer with a draft on the asset opens again, unfocused, so no draft is hidden (U11). A failed read of the drafts is tried again every 4 seconds, and while it fails the page header ends with a quiet `text-warning` line "Your drafts aren't loaded — retrying".

## 7. Conversation and Commits

- **Conversation**, for every kind: the asset's threads of every version (a code review's: the item's), under 18 px semibold headings, one thread Card each: **Verdicts and picks** of the version on screen first (one row each, oldest first: the avatar, "You approved v3", "You requested changes on v3" or "You picked variant:b (b.png)", the muted time, and the summary or comment under it), then **General comments**, then a code review's **Line comments** or another kind's **Notes** (a thread on a spot, which its viewer will show; until then its first line is the file's role and the spot's kind, such as "render:front · image"). A line thread's first lines are its location (an accent link that jumps to the line without touching the hash, or plain text), "old line"/"new line", an `Outdated` warning Chip or "Not in this comparison", and the quoted code in a `bg-surface-secondary` block. The general composer closes the column under its own "Add a comment" heading; its comment is a thread with no spot (a code review's: on the item). No threads: the shared state card.
- **Commits** (code): the item's commits at the version (the diff's `commits`), or a comparison's: a HeroUI `Table` (message first as the row header, the short sha as a mono Chip). Empty state through `EmptyState`.

## 8. Dialogs, alerts, toasts and states

| Case | Component |
| --- | --- |
| Delete a comment or thread | `DeleteDialog` in `Thread.jsx`: an `AlertDialog` (danger icon, "Delete this thread?", the reply count, tertiary Cancel, danger Delete). Esc closes it. Focus goes to the thread's Reply button, or the asset's title when the thread went. |
| A newer version | accent `Alert` in the banners stack (section 4): "v4 is the newest version" / "feat moved to a4f3016." and a primary **Show v4** |
| Live updates off (2+ failed connects) | warning `Alert` with a `Spinner` indicator, "Retrying every 4 seconds." (`LiveAlert`, section 11) |
| Failed write (save, edit, reply, delete, resolve, reopen, verdict, pick, revoke) | danger `toast`, 10 s; a failed save has **Try again** |
| Empty / not found / failed | `StateCard` in `ui.jsx`: a `Card` with a 40 px icon circle, a title, a line of text and an optional action. An unknown asset is "Asset not found" / "There is no asset \<slug>." and an unknown version "Version not found" / "\<name> has no v9.", each with a link back to all assets, or to the asset (U6); any other failure is "Couldn't load the asset" with **Try again**. An asset without a version shows its header and "No version yet" in place of the tabs, until its first version comes. |
| Error text | `api.js` turns server messages into sentence case with a full stop and a network failure into "The Spiffa server isn't reachable."; errors carry their HTTP `status`. An error answer that is not JSON (a proxy's page, say) gives its text only when it is short `text/plain` (one line, at most 200 characters), else "HTTP \<status>.", so no HTML page lands in a toast or a card. |
| Not paired | a 401 or 403 from any API call or poll answer (the device was revoked or is unknown, as when it was revoked while its socket was closed) goes to `/pair`, as the socket's close 1008 does; the pairing screen's own requests excepted, which show their refusal there (section 15). |
| First load | the page layout in `Skeleton`s, each block where the loaded one lands with a one-line asset name: ← Assets, name, place, the panel's first label and 44 px two-line rows; the kicker, title, label/value pairs and tabs |
| Another version loading | the page stays (header, side panel frame, drawer, kicker, title, picker, banners); the side panel's first label and rows, the label/value pairs (on a phone the Details line) and the tabs are `Skeleton`s, the content column `aria-busy` with a hidden "Loading v1" status |

## 9. Compare

### A code review: changes since an earlier version or commit

The use case: see only what changed on a branch since the user last reviewed it, by version or commit id, without GitHub.

**Server.** A code review records each item's head as a new version whenever a read of the asset finds a branch moved (`GET /api/assets/<slug>`), and `GET …/-/commits` lists every version with the head it saw of each item, newest first. `GET /api/assets/<slug>/-/versions/<n>/diff?item=N&from=X[&to=Y]` compares from `X` to version n's head (or to `Y`): a commit id, a ref, or `vK`, the head version K recorded for the item. It answers `{sha /* to, short */, from /* full */, diff, commits /* git log from..to */, ancestor /* from is in to's history */}`; revision syntax such as `main~2` and an unknown commit are a 400 "no commit X in this repository", an unknown `vK` a 400 "no version vK of \<slug>", a version whose commits git collected a 404. Without `from` it is the version's own diff with its commits ([docs/http-api.md, *Routes*](../../docs/http-api.md#routes)).

**Page.**

- The **Compare** button (or, while comparing, the Alert's **Change**) opens a `Popover`, 352 px (`w-88`): a heading, one line of help, a `Form` with a `TextField` (Label "Commit", mono `Input`, `FieldError`), Cancel and Compare, and a `ListBox` section "Earlier versions" (the versions before the one on screen, newest first, each head once even when the branch came back to it, without the version on screen's own head: "v2", the short sha in mono and "Seen 2 days ago", the current comparison marked). Picking a version compares from `vK` at once. A bad id shows the server's message under the field and changes nothing else; closing the popover clears the field and its error. A comparison still loading is dropped when the popover closes or another diff is asked for (another PR, another version, a new diff), so it never lands on the wrong PR (U9). After the Compare button starts a comparison, focus moves to the Alert's **Change**, which replaces it.
- URL: `/a/<slug>/v/<n>?from=<vK or full sha>[&to=<sha>]#<item>`. Reload, Back and Forward keep both; file links never touch the hash; switching PR or version drops `from`.
- Indicator: an accent `Alert` above the tabs, "Changes since v2" (or "since 3f2a9c1"), "3f2a9c1 → a4f3016 · 2 commits · head seen 3 hours ago" (plus "includes changes from the new base" after a rebase), with **Change** and **Show full PR** (which moves focus to the asset's title); on a narrow screen the buttons wrap under the text. Once the Alert scrolls under the header, the header shows a small accent Chip "Since v2", so the mode stays visible deep in a long diff without repeating it beside the Alert. A comparison that fails (a bad `from` in a typed URL) turns the same Alert danger, with the same buttons; the tabs show "Nothing to show for this comparison." and Conversation lists line threads as "Not in this comparison".
- Files changed and the side panel's file list show the comparison's diff, with the same cards, Viewed, Load diff and lazy rendering. Its highlighting and collapsed states are cached apart from the PR view's. Viewed is keyed by the file's blob pair, so it does not carry over to a different diff of the same file.
- Commits shows `from..to`. When `from` is not an ancestor of `to` (the branch was rebased), a warning `Alert` says so above the table.
- **Comments.** The comparison's new side is the head's file, so new-side lines (added and context) take comments exactly as in the PR view: same line numbers, same draft keys, the drawn diff's sha, at most 500 characters of code. A thread written in either view shows in both, wherever its stored code still matches (U1). Deleted lines belong to the `from` commit: their line numbers do nothing, their row label ends with ", can't be commented in this comparison", and the "+" shows disabled with a tooltip giving the reason. A comparison ending before the head (`to` given) takes no comments at all.
- The moved banner offers the new diff up to the new head while comparing; a comparison with an explicit `to` is pinned and has none.

**CLI.** `spiffa compare <commit> [--to <commit>] [--item N] [--review SLUG] [--repo DIR] [--no-browser]` checks the commit through the diff endpoint, prints and opens the comparison's address. `spiffa versions` (also `heads`) lists each version's heads, newest first.

### Any other kind: two versions side by side

- **Compare** opens a `Popover` (320 px) with a `ListBox`: "Versions" (this asset's others, newest first, as the version picker words them; drafts only while the picker shows drafts) and "Linked" (each linked asset, at the version its link names, else its newest). Picking one compares at once. The row compared now has an accent "Comparing" Chip, a link to an asset's newest version too: the page reads that asset to know its newest. Picking a linked asset's newest shows the Alert at once, with a `Spinner` for its indicator and "Finding char-06/head's newest version." (the header chip has the spinner too), until that read answers; only the last pick applies, so an earlier pick's late answer never replaces a later one, nor adds to the history (U9).
- URL: `?vs=<n>` for another version of this asset, `?vs=<slug>@<n>` for a version of another asset. Reload, Back and Forward keep it; picking a version in the picker drops it.
- Indicator: an accent `Alert` above the tabs, "Comparing with v1" (or "with char-06/head v3"), whose words name the compare mode the Review tab's viewer shows, as its Compare control names it (`viewer/compare.js` `compareWords`, read from the address's `cmp` as the viewer writes it): "Review shows the two side by side; comments stay on the version on screen.", or "… in Wipe mode; …", "… in A/B flip mode; …", "… in Difference mode; …" and so on for a picture, a model, a scene and a video, with **Change** (the same popover) and **Stop comparing**; a `vs` that names no version turns it danger with the server's message. The header chip while it is scrolled away reads "With v1".
- The Review tab shows the two versions side by side at 1024 px and up (the other on the left, the one on screen on the right, each under a muted label "v1 · 2 days ago"), one above the other below. Comments stay on the version on screen.

## 10. Assets

The asset list (`/p/<handle>/`, `Assets.jsx`): everything agents published for review in the project (section 39), and what waits for the owner. One content column (`.list-column`, centred on a whole pixel, since a half-pixel offset shows seams between the table's white cells), the banners stack on top (section 11):

- **Title line**: "Assets" (`Typography.Heading level={1}`, `text-3xl`, its column at least 240 px wide) with a `SearchField` at its right on the same line (search icon, clear button, `aria-label` "Search assets", 256 px; below 640 px under the description, full width). The search and the filters after it (sections 37 and 38) are one group, which stays on the title's line while it fits and otherwise takes a line of its own under the description, so the title never squeezes. Under the title the muted description "What agents published for review, the newest version first." Before the search, a `Link` drawn with `buttonVariants({ variant: "secondary", size: "sm" })`: "Requests · n", n the requests waiting for the owner that the project's Requests view shows (the project's and the machine's, `GET /api/requests`), "Requests" while it loads; it goes to `/p/<handle>/requests` (section 23). After it, a `Link` drawn the same way, "Settings", to `/p/<handle>/settings` (section 41).
- **Search**: the field's text is `?q=` (`replaceState`, so Back leaves the list rather than undoing letters). The server searches (`GET /api/assets?q=`), 250 ms after the last key, so names, slugs, descriptions, version notes and comments all match; an answer to an older query is dropped.
- **Tabs** (primary, the track hugging its tabs and scrolling inside the column on a narrow screen, `max-w-full`, `self-start`): Waiting for you, All, Code, Text, 2D, 3D, Scenes, Video, Audio, each with a plain muted count of its rows, as the asset page's tabs. Waiting for you keeps the assets with something for the owner to do, by the server's `awaitingOwner` (the latest version without a verdict, an open thread an agent wrote on last); the kind tabs keep `code`, `text`, `image`, `model`, `scene`, `video` and `audio`. The chosen tab is `?tab=` (`replaceState`). Without one, the list opens on Waiting for you when it is not empty, else All, decided once when the first answer comes, so a live update never moves the reader to another tab. The tabs come with the category filter and groups of section 37 and the status filter of section 38.
- **Table** in the tab's panel, `table-fixed` with single-line narrow columns so the name truncates, `min-w-[880px]` inside its scroll container:

| Column | Content |
| --- | --- |
| Asset (row header) | the kind's icon (16 px, muted, named by its kind for screen readers): code `CodePullRequest`, text `FileText`, 2D `Picture`, 3D `Cube`, scene `Cubes3`, video `Filmstrip`, audio `MusicNote`; the name, a real link to `/a/<slug>`; under it in muted 12 px a code review's checkout folder, else the project folder (the project's git common dir without its `.git`), else the slug |
| Latest | "v13 · 2 hours ago · Claude Code": the number in the foreground, the time and the author muted ("Spiffa" for a code review's version, which Spiffa records); "No version yet" muted |
| Status | a soft `Chip`: In review accent, Approved success, Changes requested warning, Declined danger, Superseded default; empty without a version |
| Open threads | an accent `Chip` with the count when above zero, else a muted 0; under it "n waiting for agent" in muted 12 px while threads or verdicts await an agent (`awaiting`) |
| Updated | the latest version's time (else the asset's), muted and relative, the exact time in its `title` |

- **Parts**: an asset whose slug continues another listed asset's (`char-06/head` under `char-06`) comes right after that asset, its Asset cell indented 28 px a level, so its icon sits under the parent's name. A part whose asset is not in the tab or the search stands as a row of its own. A part shows its asset's category.
- The whole row opens the asset (`onRowAction`); the name's link is there for keyboards and middle clicks.
- Loading: three skeleton rows. An empty tab or search shows the shared `StateCard` in place of the table: "No assets yet" ("Run spiffa open in a repository, or tell your agent “let's review this in Spiffa”."), "Nothing waiting for you" ("A version waiting for your verdict, or a thread an agent answered, shows up here."), "No \<kind> yet" for a kind tab, and "No assets match “q”" ("Try other words or another tab.") for a search. A failure, of the first load or of any later search or live reload: the danger `StateCard` "Couldn't load the assets" with the server's message and **Try again**, in place of the tabs and the table, so rows from an earlier answer never stand under a query that failed; the next answer that gets through brings them back.
- **Archived**: the status filter's Archived (section 38), the one way to the archived assets (`GET /api/assets?archived=1`, with the search's `q`), shows them in place of the tables, in All and the kind tabs. Each row shows the kind's icon, the name (`TitleChain`), the place (muted 12 px), "Archived \<relative time>" (muted) and a secondary sm **Bring back** (`POST /api/assets/<slug>/-/unarchive`), these two under the name on a narrow screen. Bring back waits while it is on its way (`pending()`) and then reloads the list. A failed Bring back is a danger toast "Couldn't bring \<name> back" with the server's message.
- Live (section 11): every event reloads the list, events within 150 ms of each other once, so counts, statuses and new assets show without a reload. "Requests · n" reloads with the list, whatever the search; a failed count keeps the last one shown. The archived assets reload with the list, under the same search. Every row's id is its slug, so a new asset on top, or a row moving up with a new version, keeps each row its own (React Aria keys a row without an id by its place).

## 11. Live updates

`useLive(scope, onEvent)` in `live.js` keeps a screen current; it answers `{state}`, one of `live`, `polling`, `down` or `failing`. A `null` scope follows nothing, as for an asset that is not there.

- **Socket**: a WebSocket to `/api/ws`. `useLive` follows every asset even when `scope.asset` names one, and passes on only what `forAsset` keeps: the asset's own events, resyncs, and assets.json's (`assets.changed`, `assets.written`), which may name no asset or another (section 24). Each frame is an event `{id, type, asset, version, thread, comment, at, actor}`, passed to `onEvent` once, in order: an event at or below the last id seen is dropped. A socket opened after an event resumes from it (`after=<the last id seen>`), so a reconnect misses nothing.
- **Resync**: a stream that starts without an id to resume from (the first socket, or none seen yet) starts at the newest event, so `onEvent` also gets `{type: "resync"}` as it starts: an event may have come between the screen's load and the stream, and the screen loads again.
- **Closes**: 1013 (the client fell behind) connects again at once with `after`; 1008 (this device was revoked) goes to `/pair`; any other close, 1001 (the server stopping) among them, connects again after 1, 2, 4, then every 8 seconds. A socket that closes without having opened is a failed connect; one that opens resets the count.
- **Polling**: after 2 failed connects it asks `GET /api/events?after=<last id>` every 4 seconds, at once again while an answer is full (500 events), starting from `newest=1` when it has seen none (a resync), and keeps trying the socket on the same backoff, so live comes back by itself: a socket that opens stops the polling.
- **Not paired**: a socket's handshake that a revoked or unknown device makes gets an HTTP 401, which the browser reports as close 1006, a failed connect; the poll that follows gets a 401 too, and any 401 or 403 from the API goes to `/pair` (section 8).
- **State**: `live` while a socket is open or reconnecting before 2 failures, `polling` while polls answer, `down` while they get no answer, or a gateway's that the server is out of its reach (502, 503, 504, or Cloudflare's 530), and `failing` while the server answers them with another error. Off `live`, the banners stack shows `LiveAlert` (`Chrome.jsx`): the warning `Alert` with a `Spinner` indicator, "Live updates are paused" while polling, "Can't reach the Spiffa server" while down, or "The Spiffa server answered with an error" while failing, each "Retrying every 4 seconds."
- **One poll loop**: each start of polling has its own number; a loop stopped while its request was on its way (a socket opened) finds its number gone when the answer comes and stops there, so it never runs on beside a loop started later. `startLive` is the same without React, which `page/tests/live.test.mjs` drives.

## 12. Server drafts

- What the owner types is a draft on the server (`/api/drafts`), so a comment begun remotely is there locally. `api.drafts` in `api.js` keeps every draft in memory first, outside React, so a failed save never loses text (U11).
- `api.drafts.put(key, {body, asset, version, anchor})` changes memory at once and saves 500 ms after the last change (`PUT /api/drafts/<key>`), in the project the address was in at the put, whatever project it is in when the save goes; `api.drafts.remove(key)` deletes it (`DELETE`), in memory and on the server at once, so a page left right after Cancel leaves no draft to come back. A key has one request on its way at a time (leaving the page aside, below), so saves land in order: a change made meanwhile is sent after it.
- The composer (`Thread.jsx`) puts its text on every change, on the spot its `where` names (`{asset, version, anchor}`), shows the text memory holds for its key and keeps none of its own, so a draft that reaches memory after it opened (`api.drafts.get` answering late, or after a failed read) is its text, unless the owner has typed in it since, and every composer drawn for a key shows the same. It removes the draft once the composer is cancelled, or the comment sent. `api.drafts.subscribe` hears every change of memory (a put, a removal, a read that brought drafts), and of a draft's saved state.
- **Sent** (`api.drafts.sent(key, text, files)`): once its comment is made, the draft goes while it is still the text and files that were sent, from memory and at once from the server, so neither its composer nor a page opened a moment later offers it for a second send. A read of the drafts that went out before the removal does not bring the draft back.
- **On another device** (or in another tab) that shows the draft: a comment goes with its draft as the server has it (`api.drafts.onServer(key)`, `{key, updated}`), which the server removes in the write that makes the comment. So once the comment's live event makes a page refresh, `api.drafts.follow(asset)` reads the asset's drafts and lets go of those the server has no more, also one that held only the beginning of what was sent, and `Asset.jsx` closes their composers; `api.drafts.get` lets go of them too. Only a draft that memory holds as the server last saved it goes: text typed here since stays. A removal names when the draft it knew was saved (`updated`, which each save and read answers), so it never takes one another device saved later. A draft cancelled elsewhere goes at the asset's next live event. A note's draft (a pin, a passage…) is not followed: its key names its `clientId`, so it makes one thread wherever it is sent from.
- A failed save keeps the text and is tried again every 4 seconds; the composer's hint line ends with "Not saved — retrying" in `text-warning` until a save gets through. A save the server refuses for good (a 4xx other than 408 and 429) is not tried again with the same text: the hint line ends with "Not saved: <the server's message>" in `text-danger` until the text changes, which is sent again. Never a toast or a dialog.
- Leaving the page (`pagehide`), or hiding it (`visibilitychange` to hidden: a phone's app switch, where Safari often skips `pagehide`), sends at once, with `keepalive`, every draft whose save waits or is on its way, since the browser drops a request on its way that is not `keepalive`. A draft whose newest text already went out with `keepalive` is not sent twice. A page that stays sends the newest text once more after the requests on their way are back, so it lands last.
- `api.drafts.get(asset)` reads the asset's drafts from the server into memory, where a draft changed or removed on this page wins, and answers them all; a draft whose key names its asset otherwise than as `<handle>:<slug>` now (`general:` and `new:` keys of an asset renamed since, or of a project whose handle changed, or saved with the slug alone by a page before keys named the project) moves to the key of that name (the slug and handle the server answers, also when the page asked by an old slug, whose drafts memory then keeps under the name now), so its composer finds it, saved in the project the read was sent in whatever project the address is in when it answers; a draft the server or memory already holds under that key is never written over; `api.drafts.peek(key)` reads memory; `api.drafts.versions(asset)` answers the asset's versions that hold a general or line comment's draft with text ("1 3"), which the version picker marks (section 4).
- Keys are the owner's across every asset and project, so each names its spot: `new:<slug>/<n>:<anchor>` (a code line: `new:<slug>/<n>:<item>:<side>:<line>:<path>`; a pin, a span, an area, a Screenshot or an Adjust: `new:<slug>/<n>:<kind>:<clientId>`, made and read only by `notes/keys.js`, whose cases the server's `noteDraftKey` and `noteClientID` are tested against too), `general:<slug>/<n>`, `reply:<thread id>`, `edit:<comment id>`, `decide:<thread id>`. Each composer passes its `where`: the asset, the version and the spot.
- A key on an asset's version (`general:` and `new:`) names the asset as the page does: by its slug alone on its own project's pages, as `<handle>:<slug>` for another project's (a compare panel's). Memory and the server keep it under its stored key (`notes/keys.js` `storedDraftKey`), which always names the project: `general:<handle>:<slug>/<n>`, `new:<handle>:<slug>/<n>…`, with `-` for an asset in no project, so two projects' assets of the same slug never share a draft, in memory, on the server or after a reload. `api.drafts.put`, `remove`, `peek`, `saved` and `problem` take a key as the address's project names it, and `api.drafts.keys()` and `get` answer keys so (`draftKeyAt`): a page of garden and one of harbor each read `general:lamp/1` as their own lamp's draft. `get(asset)` and `versions(asset)` find an asset's drafts by its name in its project (`<handle>:<slug>`), the `reply:`, `edit:` and `decide:` ones too, by the asset they were put or read on. The server's `noteDraftKey` names the asset so too, so a note's Send removes the draft of its own project's asset alone.
- A note's Send (a pin, a Screenshot, an Adjust) goes to the asset and version its key names, with the clientId it names, and the server removes the sender's draft under that key in the write that makes the thread, or that finds the one its clientId made. So a page that leaves right after Send, before its own `DELETE` lands (a `keepalive` request the browser may drop), leaves no draft behind, and nothing opens again on that version. The page's delete stays as the fallback; a draft already gone is no error. A save of a note's draft whose clientId already names a thread the owner made is not kept, and takes away a draft still under its key: so a save that lands after the thread's write (Send's `unanswered` mark, 500 ms after Send, on a Send slower than that, whose answer was lost, or sent as the page goes) never brings the draft back, whatever order the two requests land in. A Send whose answer was lost keeps the note as it was sent while the page stays; after a reload it opens again as it was sent only when its Send never reached the server, and is otherwise its thread.

## 13. Verdicts and picks

`Verdict.jsx`, on the title's line of a version that is not a draft (the server refuses verdicts on drafts). Three verdicts, Approve, Request changes and Decline, each a value of `POST …/versions/<n>/verdict`, share **one split button**: a HeroUI `ButtonGroup` (`aria-label` "Verdict") of a main part and an arrow, an icon-only `ChevronDown` with `aria-label` "More decisions" and the group's `Separator`, which opens a `Dropdown` (menu "More decisions", `bottom end`) of the other verdicts. The version's latest verdict (its `verdicts`' last, which its `status` follows; a later one replaces it) is the group's state, so the owner sees at a glance whether the version on screen is approved. Both parts are sm and drawn alike:

| State | Main part | Colour (both parts) | The main part does | The menu offers |
| --- | --- | --- | --- | --- |
| no verdict yet | `Check` **Approve** | primary (`--accent`) | approves in one click | Request changes, Decline |
| approved | `Check` **Approved** | success soft (`.verdict-approved`) | shows who approved and when | Request changes, Decline |
| changes requested | `CircleExclamation` **Changes requested** | warning soft (`.verdict-changes`) | shows the request, with the form for another | Approve, Decline |
| declined | `CircleXmark` **Declined** | danger soft (`.verdict-declined`) | shows the reason | Approve, Request changes |

The `.verdict-*` classes in `app.css` set HeroUI's soft status tokens (`--success-soft`, `--warning-soft`, `--danger-soft` and their hover and foreground), as the Status Chip's. Each menu item has its verdict's icon in `text-muted` before its words. No control in the group or its menu says "Review", which is the page's tab.

- **Approve** (the main part with no verdict yet, or the menu's item) gives `POST …/versions/<n>/verdict {value: "approved"}` at once, with HeroUI's spinner on the main part while it is on its way. On a version with candidates (a round's seeds: files whose role is `variant:a` to `variant:d`, in that order; another variant, such as `variant:nohat`, is shown, not picked), it opens a `Popover` (320 px) instead: "Which one do you approve?", a `RadioGroup` of the candidates (the letter after `variant:` in capitals, the file name under it; the last pick chosen), Cancel and **Approve**, which picks the candidate (`/pick`) and then approves.
- **Request changes** (the menu's item) opens a `Popover` (352 px): the heading "Request changes", a `TextArea` "Summary" (required; ⌘ Enter sends), Cancel and **Request changes** (primary, disabled while the summary is empty). The summary is the verdict's body, which the agent reads.
- **Decline** (the menu's item): "no, don't use this, and don't iterate on it". It opens a `Popover` (352 px): the heading "Decline v3", muted "No, don't use it, and don't keep working on it.", a `TextArea` "Reason (optional)" (⌘ Enter sends), Cancel and **Decline** (danger), which sends `{value: "declined", body: <the reason>}`. The agent's wait for feedback gives it ("The owner declined \<asset> v3: \<URL>" and the reason); it awaits no agent's answer, so the asset waits for no one after it, and it writes nothing to `assets.json`. The agents' skill says not to keep fixing a declined version unless the owner asks; a new direction as a new version is fine.
- **The main part of a given verdict** sends nothing; it opens what was given:
  - **Approved**: a `Popover` (320 px), "v3 is approved", "\<reviewer> approved it 2 hours ago" (the full date and time in the time's `title`), the candidate picked on a version with candidates ("…, picking B (b.png)."), and muted "A request for changes or a decline replaces the approval." The server keeps no way to take an approval back but a later verdict: a request for changes makes the version's status Changes requested, and the asset's approved version the newest still approved.
  - **Changes requested**: Request changes' popover, showing "\<reviewer> requested changes 2 hours ago:" and the summary (in a `bg-surface-secondary` block, at most 128 px high, scrolling) above the Summary field, which sends another request.
  - **Declined**: Decline's `Popover` (320 px), "v3 is declined", "\<reviewer> declined it 2 hours ago:" and the reason (in the same block as a summary; "." and no block without one), and muted "An approval or a request for changes replaces the decline." Conversation's history reads "You declined v3", the reason under it.
- Every popover hangs from the whole group (`triggerRef`, `bottom end`), whether the main part or a menu item opened it. One `Popover` per kind, held open or closed by the group in both states, so a verdict that lands while one is open changes what it shows (Approved's closes) rather than leaving an overlay behind.
- **Keyboard and screen readers**: the group is a `group` named "Verdict"; Tab reaches the main part, then the arrow. Enter, Space or ↓ on the arrow opens the menu on its first item, the arrow keys move through the items, Enter chooses one, and Escape closes the menu with focus back on the arrow. A popover opened from the menu takes focus (its field, where it has one).
- A failed verdict keeps the summary or the reason and shows a danger toast with the server's message. Nothing else changes on the spot: the group's state, the Status Chip and Conversation's history follow by the live update.
- While the version loads, the group is drawn disabled in its no-verdict state (`VerdictLoading`), so the actions row keeps its size.
- **Another version approved**: when the asset's approved version (`approved`, the newest version approved that is not withdrawn) is not the one on screen, a quiet hint just before the group, a success `Check` and a `Link` "v25 is approved" in `text-sm`, goes to it in place, as the version picker does (a modified click opens it as a link does). Approve stays available for the version on screen. A draft, which has no split button, shows the hint alone.
- No hard-coded colours: theme tokens only, so both themes hold, and the row wraps at 390 px as the rest of the actions do; the group never breaks inside, and nothing scrolls sideways.
- **Archive** (`ArchiveControl` in `Verdict.jsx`), for the whole asset, on any version, a draft or a withdrawn one too: after the split button, 16 px apart from it (on a phone, below 640 px, on a line of its own), a ghost sm button with the `Archive` icon, quieter than the verdicts so it is not hit by accident. It opens an `AlertDialog` (400 px), "Archive \<name>?" / "It leaves the asset lists; its versions and threads stay.", with Cancel (tertiary) and **Archive** (primary, `pending()` while it is on its way), which sends `POST /api/assets/<slug>/-/archive`, immediate for the owner. A failure is a danger toast "Couldn't archive \<name>" with the server's message. The dialog stays mounted in both states.
  - **Archived**: an archived asset's page, which still opens by its link, shows in Archive's place a default `Chip` "Archived" and a secondary **Bring back** (`POST …/-/unarchive`, `pending()` while it is on its way; a failure a danger toast "Couldn't bring \<name> back"), the asset list's status filter's Archived (sections 10 and 38) the other way back. The state follows by the live update (`asset.archived`, `asset.unarchived`).
- **Once only**, as comments (section 6): every verdict and pick carries a `clientId` (a random UUID) made at its first send (`api.js` `postOnce`). Sending the same again to the same version, after a send that got no answer, reuses it, so a verdict or a pick whose answer was lost on the way makes one, not two. A changed summary or pick, or one sent after an answer came, gets a new one.

**Pick** (`FilesPanel.jsx`, side panel): when the version has candidates, under its Files a "Pick" section: a `RadioGroup` (as above, the last pick chosen, and under it muted "You picked B 2 hours ago"), a small `TextArea` "Comment (optional)" and a secondary **Pick**, which sends `POST …/versions/<n>/pick {file, body}`. A pick is not a verdict: "B, but the ear is too low" is a pick and a request for changes.

## 14. The Review tab and the side panel for other kinds

Until each medium's own viewer lands, **Review** (`views/Basic.jsx`) shows the version's files one under another, each a borderless `Card` (`id="file-<id>"`):

- A header line: the role as a small secondary mono `Chip`, the file name (truncating, the full name in its `title`), its size muted, and at the right a ghost icon link **Download** (`ArrowDownToLine`, `/api/blobs/<hash>?name=<name>`, a download).
- The body, by what the file is (`api.js` `mediaOf`, from its MIME type, which the side panel's icons and comment attachments use too): an image fitted to the column (`object-contain`, at most 70 % of the screen high) on `bg-surface-secondary`; a `<video controls>` or `<audio controls>` element; text (`text/*`, JSON) as preformatted mono text in a `bg-surface-secondary` block, read from the blob (over 512 KB: "Too large to show here." and Download); anything else, such as a model or a scene, the muted line "No preview here yet: download the file to look at it."
- Under the files, the same "Add a comment" composer as Conversation's: what the owner writes here is a general thread on the version.

A 3D model's **Review** is the 3D viewer (section 18) in place of this list. A scene's **Review** is the scene viewer (section 19). An image's **Review** is the 2D viewer (section 29), and a text's the text viewer (section 30). A video's **Review** is the video viewer (section 33), and an audio's the audio viewer (section 34).

The side panel of these kinds:

- **Files** (`FilesPanel.jsx`): a `ListBox` of the version's files in their order, each with a 16 px muted icon by what it is (`mediaOf`: `Picture`, `Filmstrip`, `MusicNote`, `FileText`, `Cube`, else `File`), the role as the label, so files of one name (two LOD files both named `near.glb`) read apart by it, and "name · size" muted under it (`fileLine`: the bytes Spiffa stores, so a text in git's file, whose bytes live in git, and a missing file show the name alone). Picking one opens Review and shows that file there, each pick after another too: a picture, a text, a video or a sound file in the 2D, text, video or audio viewer (`?file=<role>:<name>`, sections 29, 30, 33 and 34), whatever the asset's kind; a model's model file (`model`, `lod:*`, a candidate or any other GLB) in the 3D viewer, leaving a file opened with `?file=` and its comparison: a file that is one of the version's levels (section 18, LOD levels) shows as that level, as the LOD select chooses it, on every panel, and any other model file shows alone on panel A (`role=<role>`, with Auto and As in the game off); anything else scrolls its card into view in Basic's list. Each pick is an address of its own, so Back shows the file before. A picture, a text, a video or a sound file of an asset of another kind (a model's `texture:*`, a scene's `reference`) also has **Open** at the row's right, an accent `text-nav` link that opens it the same way. Then **Pick** when there are candidates (section 13).
- **Linked** (`Linked.jsx`): the asset's links, grouped by type under a `text-nav` header, worded from this asset's side ("Part of", "Parts", "Made from", "Used to make", "Implements", "Implemented by", "Plans", "Planned by", "Replaces", "Replaced by", "Uses", "Used by", "References", "Referenced by", "Related"). Each row is the other asset's slug, a link to it (at the version the link names, as " v3"), the link's note muted under it, and a ghost **Compare** button that compares with it (section 9). No links: the section is left out.

## 15. Devices and pairing

**Devices** (`/devices`, `Devices.jsx`, locally only: the remote listener answers 404 and its header has no link to it). The asset list's column and title style:

- Title "Devices", the muted description "Devices that reach Spiffa remotely, and the agents' tokens."
- **Remote access** (`RemoteAccess.jsx`): one `Card` (max 672 px) says how it is, in the same place whether it is off, on or down: a globe in a 40 px circle (default, success-soft, warning-soft, the icon in its soft foreground), the title "Remote access is off", "… is on" or "… is down", and all the rest starting on the title's edge.
- **Off** (`TurnOn`, from `GET /api/remote`): "Turn it on to review from your other devices, wherever you are. You then get a code to scan with each one.", then muted, before anything happens, what it means: "Opens an address on the internet through Cloudflare, and lets in only devices you pair, which can do nearly everything you can. Cloudflare can read the traffic. You need no account there.", and only when it must "Downloads Cloudflare's program for it, cloudflared (about 41 MB)."; the primary **Turn on remote access**, and "The documentation has other ways, such as your own domain or network."
  - One press (`POST /api/remote`) does it all. The title reads "Turning on remote access", and the button's place has one `ProgressBar` with its line in a `role="status"`: "Downloading cloudflared, 17 MB of 41 MB…", then "Connecting to Cloudflare…" and "Waiting until the address answers…", read every 400 ms, under "The code to scan with your other device comes up here, usually within a minute.", and a tertiary **Cancel**, which leaves it off without a word. When it is on, the pairing link is made as **Pair a device** would: the code is on the screen with no other press.
  - A turn that failed, or was cut short as the server or the machine stopped, shows a danger `Alert` "Remote access was not turned on" with what happened and what to do in plain words ("This machine seems to be offline. Connect it to the internet and try again."), where there is a way round "The documentation has a way round.", a link to its section, and then the technical line, small and muted. No name of a setting is in it. The button reads **Try again**.
  - Where turning it off left something (`unfinished`), the `Alert` reads "Remote access was not turned off completely", with the server's words and reason; the primary **Try again** turns it off again, and **Turn on remote access** is tertiary beside it.
  - Where the settings are the owner's own (`fixed`: `SPIFFA_REMOTE` in the server's environment), "It is not turned on here: \<why>." and no button.
- **On** (`TurnedOn`), from local health's `remote`; a `Skeleton` until health answers:
  - up: "The remote address is https://\<host>", then muted what that means, by the mode: "Anyone can open this address, but only devices you pair get in. It goes through Cloudflare, which can read the traffic. After a restart of this machine it is a new one, and each device pairs again."; "It leads through your own HTTPS front door. Only devices you pair get in."; "Direct, with your certificate, valid until March 1, 2027." (the date in the browser's language), or once it ended, in `text-warning`, "Direct, but your certificate expired on March 1, 2027: browsers warn about it until you renew it."; or "Direct, with a self-signed certificate: safe on your own network only."
  - a self-signed certificate's fingerprint, under the label "Certificate fingerprint (SHA-256)": mono, selected as a whole, its lines breaking after a colon, then the muted "Each device's browser warns about this certificate once. Before you accept it there, check that the browser shows this fingerprint."
  - down: "Your devices cannot reach Spiffa: \<why>.", the server's reason, and where it can be turned off here "If it stays so, turn remote access off and on again." A health that can't be read: "Couldn't read how remote access is: \<why>".
  - **Pair a device** (primary, `QrCode`), and beside it, where it can be turned off here (`canTurnOff`: a quick tunnel of Spiffa's is there, whatever the settings say by then), the tertiary **Turn off remote access**: an `AlertDialog` asks "Turn off remote access?", "Paired devices are cut off at once. They pair again once remote access is back on, as its address is a new one then.", **Cancel** and the danger **Turn off**. Otherwise, as the settings are the owner's own, no such button, and "It is not turned off here: \<why>."
  - while other networks may reach the listener (`public`), a warning `Alert` "The remote listener answers on 0.0.0.0:7533", "Other networks may reach it; only pairing keeps them out. The documentation explains the risk."
- **A line of `spiffa.env` that does not read** (`settings` of `GET /api/remote`) shows a warning `Alert` in the card, on or off: "Spiffa cannot read a line of its settings", the file, the line and what it is to be, then "Remote access can be turned off all the same, but not on, and Spiffa does not start again until the line is mended." Off, there is no **Turn on remote access** then.
- **The pairing code** (`Pairing.jsx`), a `Card` under that one: `POST /api/pairing`, whose link shows beside its QR code (the `qrcode` package drawn on a 200 px `<canvas>`, black on white as scanners need), the link in mono with a secondary **Copy**, and "Works once, until 14:32." A link whose code can't be drawn (too long for a QR code) shows alone, its first line "Couldn't draw the QR code. Open this link on the device." A 409 (remote access is down) shows a danger `Alert` "Couldn't make a pairing link" with the server's message in its place.
  - It answers by itself, in a `role="status"`, and no code that does not work stays on the screen: once a device paired, "\<device name> is paired", "You can review on it now. The code is used up." and **Pair another device**; 3 s before it runs out, "This code no longer works", "A code works for 10 minutes, and no device used this one." and **Make a new code**, as also when "The remote address is a new one since it was made." While remote access is down the code is not shown.
- While the page is on screen it reads the devices, health and remote access again, every 1.5 s while a code is up and else every 5 s, so the list, and whether remote access is on, are never old.
- "The documentation" is an underlined link in the text colour to `/docs/remote-access` (`Docs.jsx`), in a new tab: `docs/remote-access.md` of the repository, built into the page, so it is there on every install and while the machine is offline. Its sections have the anchors GitHub gives them, and its links to its own sections work (elsewhere a relative link is plain text, section 30).
- `/devices?pair=1` (the tray's **Pair a device**, section 36) waits for the health answer. While remote access is up it makes a pairing link at once, as **Pair a device** would; while it is off or down it makes none, and the page says why, with the way to turn it on. Either way it drops `?pair=1` from the address, so a reload makes none.
- **Paired devices**: a HeroUI `Table`: Device (the label, the browser's user agent muted under it), Paired (relative), Last seen (relative, with the address muted), and at the right a small danger-soft **Revoke**, or a "Revoked" Chip (default) once it is. Revoking acts at once (`DELETE /api/devices/<id>`; the device's sockets close and its next request is refused); a failure is a danger toast.
- **Agent tokens**: the same `Table` for tokens: Agent, Made, Last used, **Revoke** or "Revoked" (`DELETE /api/tokens/<id>`). A token itself is never shown here.
- Empty tables use `EmptyState`: "No agent tokens yet.", and for devices the way to a first one, "No paired devices yet. Press Turn on remote access above, and scan the code with the device you want to review on.", or "Press Pair a device above…" while it is on.

**Pair** (`/pair`, `Pair.jsx`): the one screen an unpaired device may load. It reads the code from the link's fragment (`#<code>`) and clears the fragment from the address bar at once, so it is never kept in the history; a link opened in a tab that shows this screen already changes only the fragment, and the screen takes that code (and drops an earlier error) the same way. One centred `Card` (max 448 px): the title "Pair this device", "This device can then do nearly everything you can in Spiffa: read, comment, approve and delete files. Pair only devices that are yours.", a `TextField` "Device name" (filled with a guess from the browser, such as "iPhone" or "Android phone"; at most 100 characters) and the primary **Pair this device**, which sends `POST /api/pair {code, label}` with `X-Spiffa`. Success opens `/`. A 403 shows a danger `Alert` "This link doesn't work" with the server's message (used, out of date or wrong: make a new one on the local machine); a 429 "Too many tries" with the server's message (try again in a minute); any other failure "Couldn't pair this device". Without a code in the address: the `StateCard` "No pairing code" ("Open the pairing link from the local machine again: spiffa pair, or Devices on the local machine.").

## 16. Behaviour that must survive

| Rule | Where |
| --- | --- |
| U1 a thread stays on its line only while the first 500 chars match its stored code (also the first 500 of code an agent sent longer), else it is Outdated with its code; a thread with no code, as an agent may write one, is on its line by the line number alone | `diff.js` `isOnLine`; `Files.jsx` placement (new side only in a comparison); `Conversation.jsx` `placeOf` |
| U2 new threads send the sha of the diff on screen | `DiffTable` composer `sha` |
| U3 code sent is at most 500 chars | `diff.js` `lineCode` |
| U4 thread cards stay within the visible width on very long lines | wrapping fixed-layout table, `min-w-0` thread blocks, `overflow-wrap: anywhere` |
| U5 comment paths are real paths (old for deleted lines, new otherwise) | `diff.js` `pathOn`; `parseDiff` drops the tab git puts after a name with a space |
| U6 unknown asset or version → message + link to the list or the asset | `Asset.jsx` `StateCard` "Asset not found", "Version not found" |
| U7 a version whose commits git collected shows the server's message and its own conversation | `Files.jsx` danger `Alert` "Couldn't load the diff" with **Try again**; Conversation lists its line threads as outdated |
| U8 Viewed persists per file diff blob | `Files.jsx` `viewedKey` / `useViewed`, shared by the cards and the side panel |
| U9 fast item switching never mixes items; stale responses are ignored | `diffRequest` counter; the drawn diff must match the item and the comparison; `compareRequest` drops a comparison the popover no longer waits for; a version's answer is dropped when another version is on screen by then or a later read of it already answered (`versionRequest`) |
| U10 huge diffs stay fast | "Load diff" over 400 lines, near-observer, placeholders, 500-row chunks, `content-visibility`; the server sends a file whose patch is over 1 MiB, and the files past 16 MiB of diff, without their patches (`tooBig`, with their line counts), and the card says "Too big to show here" with the counts; API answers come gzip-compressed |
| U11 drafts are never silently discarded; they survive live updates and item switches | `api.js` `api.drafts`: memory first, then the server, retried until saved (section 12); open composers above the tabs, reopened from the asset's drafts after a reload, whose failed read is retried; failed saves keep the text |
| U12 file links never overwrite the `#item` hash; reload keeps the item | side panel `onAction` + `scrollIntoView`; `pushState` keeps the hash |
| U13 a retried comment is one comment, and a changed one is never lost | `Thread.jsx` `Composer`: one `clientId` per comment and text, the same on **Try again** and from a composer drawn again (kept by draft key outside it); a text changed since a send that got no answer gets a new one |
| Live updates show agent replies at once, every 4 s by polling when the socket fails; a newer version is offered, never forced | `live.js` `useLive` (section 11); accent Alert |
| Keyboard commenting; several threads per line; reply, edit, delete with confirmation, resolve/reopen; general comments; file tree; tabs; PR switcher; version picker; verdicts and picks; asset list; devices and pairing | sections 3 to 10, 13 to 15 |

## 17. Checking a change

Run a server on its own ports and home (`make page`, then `SPIFFA_PORT=7741 SPIFFA_HOME=<an empty folder> go run . open …` in the checkout), never the real `~/.spiffa` or 7531 and 7532, on a throwaway repository with a rename, a deletion, a non-ASCII file name, a file over 400 lines, a very long line and two stack items, and look at every screen above in both themes, at 1440 px and below 1024 px. `npm run build` must finish cleanly (`make page` fails on a warning), and the console must stay clean in a development build (`esbuild … --define:process.env.NODE_ENV='"development"'`), where React and React Aria print their warnings.

The smoke tests in `page/tests/` drive the page in headless Chromium against a seeded server of their own: `node page/tests/assets.smoke.mjs` (in the checkout) checks the asset list and its live updates, socket and polling, and rows that come in on top or move up; `node page/tests/asset.smoke.mjs` the asset page (a code review and an image with two versions and a draft: the version picker and its address, a comment, a request for changes shown live, a reply that comes live, a reply whose answer was lost sent again, the page kept while another version loads, comparing with a linked asset's newest) and pairing a device remotely, with a fake cloudflared metrics server naming the quick tunnel's host, also from a tab on the pairing screen already, and a pairing link too long for a QR code; `node page/tests/review.smoke.mjs` the asset page's finer behaviour (a composer that opened before its draft came takes it, a comment sent right after it was typed leaves its box, its draft and every other device that shows it, a draft cancelled just before its page is left is gone, text typed while a comment is on its way stays, a send that failed after its composer went is sent by Try again from its draft, a live resolve keeps the open reply, its text and the focus, a draft in a resolved thread or a Viewed file shows after a reload, the version picker's draft marks, a long note's Show more, a worktree review's repository in the kicker, Spiffa's avatar and the asset list's "Spiffa", a thread's address that waits for its version and its diff, the actions row while another version loads, and comparing with a linked asset's newest while it is read). All three write screenshots to `page/tests/out/` (1440 × 900 dark and light, 390 × 844 dark), to be looked at against this spec. `node page/tests/model.smoke.mjs` draws a model's Review tab on SwiftShader's WebGL2 (`box.glb`, and a meshopt + KTX2 GLB) and checks that the asset list loads without the 3D chunk and that a second open takes the KTX2 transcoder from the browser's cache; `node page/tests/viewer.smoke.mjs` the 3D viewer (section 18) on the same backend: its toolbar, canvas box (its foot in view with the page scrolled to the tabs, the toolbar in 2 rows and in 3) and right column, override views, Ortho by button and key, an address that a reload keeps, loading, a model that fails, the fake profile in ortho and after a lost device, an override view or a frame that fails, `spiffaViewer` and capture mode, the LOD select, Distance, As in the game with the fake profile, sections with caps and on clay, the turntable, the toolbar's LOD, As in the game, Section and Turntable on 2 panels, Section and the Turntable in the More menu at 390 px, the Profile select with As reviewed, Settings from the fake profile's schema and a presentation config, Settings on 2 panels of one build, Profile parting 2 panels of one look at 390 px, the profile popover (on WebGPU too), Use as this asset's default, a failed build with its log, no build and Build, and a build being made, a round's candidates as panels A–D with Pick (kept when a panel's source changes while the look is still read), a variant that is no candidate, a model beside one candidate drawing its model and the LOD the view names (in capture mode too), a linked image's picture as panel B, each panel's own profile and two builds of one profile side by side, a second look on a phone asking first, an asset's own look in panels added and beside a Compare from Conversation, the address's settings kept while a look has no build, a panel's LOD on another version, a failed panel's header in reach, Stats with the change since the version before, the UV layout, and, with the server restarted with the gltf lane off and then on, stats being made, which fill in with the asset's live update (a model without a light copy, with its stats' own poll held), and light copies being made, done and failed remotely, on a page of 390 px paired remotely (as `asset.smoke.mjs` pairs one), and the original locally, with screenshots of each state; `node page/tests/host.smoke.mjs` the viewer as a host of any content (`viewer/content.js`), with a plane that is no model (`tests/fixtures/plane-content.js`) mounted alone in `tests/harness-pages/host.html`: its load's progress, a map's pan, height and no turn, the pins where the panel projects their points, a moved pin's ring and tooltip, the content's overlay in the pin layer, the camera's height in the address, and a gizmo on an object of the content; `node page/tests/imported.smoke.mjs` missing files, withdrawn versions, imported notes (sections 21 and 22) and the import requests kept as history (section 23) on a home the seeder wrote before the server started (`internal/store/storetest/seed`, the harness's `startServer` with `seed`), with screenshots; `node page/tests/scene.smoke.mjs` the scene viewer (section 19) on a seeded scene (`tests/fixtures/scene.mjs`): Map first, the readout, the unmapped props' line, a kit that does not load named in its own line, the named cameras and a pan off them, the layers, the seed strip, the draw list's gzip twin, a comparison, the phone, capture mode, a draw list not found at the import with its note in Conversation, and that no profile draws a scene, with screenshots; `node page/tests/scene-notes.smoke.mjs` scene notes (section 20) on the same seeded scene: a pin in Map with its path place, nearest prop and preview, a span, an area closed with Enter, an arrow kept on the ground through a pan and drawn over the note's picture in its composer and its Conversation card, Adjust on a prop moving its pixels before Send, a Screenshot with a pin on the path, a pin in a compare panel, the notes after a reload and Go to view, and a later version whose path moved and whose prop is gone (a moved pin, an outdated Adjust that never shows on the canvas, Notes on too), with screenshots; `node page/tests/build.check.mjs` checks the build itself: three only in that one lazily loaded chunk, the transcoder in `dist/basis-r<three's REVISION>/`. They share `page/tests/harness.mjs` (the build, the server, the seeded code review and models, the SwiftShader browser) and take playwright-core from `derive/` (`make derive`; `PLAYWRIGHT_CORE` names another) and its headless shell (`SPIFFA_CHROMIUM` names another browser). `node --test page/tests/*.test.mjs`, part of `make check`, tests the drafts' memory and saves and the live updates' socket and polling with fetch, the socket and the clock faked.

## 18. 3D viewer

A 3D model's **Review** tab is the viewer: Spiffa loads the version's files itself and draws them with plain three.js (the **Three.js** profile, Spiffa's own renderer) or with a render profile, a copy of the user's own renderer whose hooks Spiffa detects and adapts to. `render-profiles.md` holds the rules for profiles. Sections 1 to 3 hold here too: HeroUI components and tokens only, one content column.

### Place

- The model asset's **Review** tab (`Asset.jsx`'s tab `review`, which draws `views/Basic.jsx` for every other kind, section 14) draws the viewer (`views/Model.jsx`).
- The viewer block spans the content column. Its height is `calc(100dvh - var(--spiffa-sticky-h) - var(--spiffa-toolbar-h) - 6.25rem)`, at least 420 px, where `--spiffa-toolbar-h` is the toolbar's height as a `ResizeObserver` measures it (one, two or three rows as it wraps; one row's 2.75rem until measured) and 6.25rem the tabs and the gaps round the toolbar and under the canvas: with the page scrolled to the tabs, the canvas's foot is in view whatever rows the toolbar takes. On the phone (below 768 px) it is 60 dvh.
- At 1280 px and up (`xl`), while 1 or 2 panels show, a 360 px column at the canvas's right holds the list of notes (Pins), the selected thread, the composer, Stats and Adjust. Below 1280 px, and with 3 or 4 panels at any width, there is no right column: the canvas takes the content column's whole width, the selected thread and the composer open in a bottom `Drawer`, whose X stays above the thread as it scrolls, and the list of notes, Stats and Adjust follow under the canvas. So the canvas is never narrower than the column beside it: at 1024 px, beside the side panel's 264 px, a right column would leave it about 280 px wide; at 1280 px it leaves about 530 px, for at most 2 panels.
- A change of width or of the panel count moves an open thread or composer between the column and the `Drawer` with its draft (section 12).

### Toolbar

A HeroUI `Toolbar` above the canvas: one row where its controls fit, else it wraps onto a next row, Section keeping with Turntable and the controls at the right keeping together at the right of the row they reach (at 1440 px, beside the side panel, Section, Turntable and the controls at the right make a second row). Below 640 px it stays one row, which scrolls sideways inside a horizontal `ScrollShadow`, and Section, Show, Lineup, Stand, Turntable and Notes move into a **More** `Dropdown` at its end. Left to right:

- **Profile**: a `Select` of Three.js, every registered profile for the asset's kind (by its title, in the order they were registered), *As reviewed* when the version recorded a build, and under the list the owner's tertiary **Use as this asset's default**, disabled while the look chosen is the asset's own. Beside it a status `Chip`, "Building" (accent) or "Failed" (danger), while the chosen profile's build is in that state, then an info icon `Button` that opens the profile popover (below). The look drawn is the address's `profile` (`three`, `<id>`: its current build, `<id>:<build>`, `reviewed`), else the asset's own (`PUT /api/assets/{slug}/-/profile`), else the first registered profile for the asset's kind whose `default-for` globs match its slug, else Three.js; a look chosen in the `Select` starts from its own default settings.
- **Settings**: an icon `Button` (sliders) that opens the Settings popover (below).
- **View**: a `Select` of Material, Clay, Wireframe, Normals, Matcap, UV checker, Vertex colours and **Unlit** (the model's own colours with no light, an override view on Spiffa's own renderer, so it works under every look; `o=unlit`), plus **UV layout**, a `Switch` under the list for an overlay over any of them: the selected mesh's UV0 triangles in the unit square over the canvas (`var(--accent)` lines on `var(--background)` at 85 %), with a mesh `Select` at the overlay's top left when the model has more than one. With no mesh with UVs the switch is disabled, and "This model has no UVs" shows under it.
- **Ortho**: a `ToggleButton` (O).
- **Views**: a `Dropdown` of named views and the owner's bookmarks (section 27).
- **LOD**: a `Select` of the version's levels (LOD levels, below), and under the list **As in the game**, a `Switch` that places them all for the profile's `pickLod` to choose from (`lod=game`; the Select then reads "As in the game", and a level chosen turns it off); while it is on, a muted line under the canvas reads "The game draws Model at this distance (Far from 14.2 m)": the level `pickLod` chooses here, then the level its choice first changes to from the one at 1 m and where (panel A's `diagnostics().lod` `{role, farAt, next}`). Then **Distance**, a `Slider` in steps of 0.5 m that dollies the camera to that distance from the bounds' centre along the view (`d=12.5`): from 1 to 30 m, or to 1.2 times where the game's choice changes while As in the game reports it, never past 1000 m. In the toolbar, Left and Right move between the controls, so the slider takes Up and Down.
- **Section**: a `Button` that opens a `Popover`: the axis (Off, X, Y, Z: glTF's, with the tooltips "left–right", "up–down" and "front–back"), an **Offset** `Slider` across the bounds on that axis, **Flip** and **Caps** (on); `cut=x:0.120:caps`. A section cuts away the side beyond the offset, which the first view faces; where the look cannot clip it shows on clay, and a muted line says "This look ignores clipping: the section shows clay". Section is never disabled.
- **Show**: an icon `Button` (`aria-label` "Show") that opens a `Popover` with the Rig X-ray, the concept picture, the 1.8 m figure and Size (section 26).
- **Lineup**: a `Dropdown` that sets the models drawn together in the panel (section 28).
- **Stand**: a `ToggleButton` that draws the version's model as a stand of trees, with an icon `Button` beside it that opens the Stand `Popover` (section 28).
- **Turntable**, a `ToggleButton` (T): the camera orbits its target at 20° a second, until any pointer or key input on the canvas (`turn=1`).
- At the right: **Panels**, a `ToggleButtonGroup` 1–4 (1–2 on the phone); **Compare** (Off, Wipe, A/B flip, Ghost), shown with 2 panels; **Pin**, a `ToggleButton` (N), and **Notes**, a `ToggleButton` (Pins, below); **Adjust**, when the version has a `parts` file; **Screenshot** (secondary).

A control a profile cannot serve is disabled, with a `Tooltip` saying why, or, for a switch in a select's list (UV layout, As in the game), with the reason in muted text under it: **As in the game** while no panel's look has `pickLod` reads "This profile does not choose LODs". The reasons of Views, Show, Lineup and Stand are written in sections 26 to 28. A missing hook is never an error. **Ortho** is never disabled: in ortho a look's panel draws the plain render and says "Orthographic: the look's post pass is off".

### LOD levels

A version's levels are its LOD levels: an ordered list, each a whole file (`model`, `lod:*`) or a set of nodes inside one file, registered at publish or later, else detected, else its plain files (the direct LOD design, "Data model"). A level's key is role-shaped, the first `model`; its name is its `label`, else "Model", "Mid" and "Far" for `model`, `lod:mid` and `lod:far`, else the name after `lod:`. Nodes that no level names always show.

- The **LOD** `Select` lists them under a section "Levels", each as its name with its rule ("Far · from 14 m", "lod:2 · under 4 % of the view") and, for a level of nodes, the muted description "nodes in Model" (its file, named as a key is: Model, Mid, Far or the name after `lod:`). Choosing one shows it (`role=lod:far`).
- Under the list, two `Switch`es: **Auto (by distance)** (`lod=auto`), which shows the level whose rule the camera meets (a `from` in metres from the model file's bounding-sphere centre, a `size` as the model's projected height's share of the view), greyed with "These levels have no switch distances" while any level after the first lacks `from` and `size`; and **As in the game** (Toolbar, above). The two are exclusive, and a level chosen turns both off.
- With detected levels, a muted line under the list reads "Detected in Model: body / body_far" (the file, then each level's nodes), and, for the owner, a tertiary **Keep these levels** registers them as they are.
- While Auto is on, a muted line under the canvas reads "Auto draws Model at this distance (Far from 14.0 m)": the level drawn here, then the next level and where it starts.
- Beside **Distance**, for the owner, a tertiary **Start \<Name> here** ("Start Far here") while a level after the first is shown: it sets that level's `from` to the Distance shown, rounded to 0.5 m, registering detected levels first.
- The view never draws two levels at once: with levels detected or registered, the default is the first. A version with plain files only behaves exactly as before levels.

### Settings popover

**Settings** opens a `Popover` drawn from the profile's plain JSON Schema: its `settingsSchema`, else the types of its `settings`' defaults.

| Schema | Control |
| --- | --- |
| `boolean` | `Switch` |
| `number` with `minimum` and `maximum` | `Slider` with a value label; `multipleOf` is its step, else a hundredth of the range, which is the slider's alone: no value is held to it |
| `string` with `enum` | `Select`; `oneOf` with `const` and `title` gives the labels |
| nested object | a `Disclosure` group |

- A field's `title` is its label, and its `description` muted helper text under it.
- Visibility rules (such as "carDistance only while headlights is on"), extra groups and labels come from Spiffa's presentation config for the profile, which the owner sets in Spiffa and the module never sees; never from `x-` keys.
- A tertiary **Reset** puts every setting back to the profile's defaults.
- A value is checked against its field before it goes to the panel, the address's `ps` too as the look opens; only values that differ from the defaults go in `ps`. While Three.js draws in place of the look chosen (its build is being made, failed, or there is none), Three.js draws its defaults and `ps` stays as it is, for the look once it draws.
- Three.js has its own settings (the neutral light, exposure, tone mapping, a grid).
- A profile without `settings` has no popover: its Settings button is disabled, with the tooltip "This profile has no settings".

### Profile popover

The info `Button` beside the Profile `Select` opens a `Popover` about what draws the view, read as it opens:

- its heading: the profile's title, or "Three.js";
- the build's note for people: the profile, when the build was made ("built" or "recorded", local `MM-DD HH:MM`), and the module's `meta.source`, else a recording's note (`spiffa profile record --source '{"note": …}'`), else the folder's branch and commit ("mygame · built 12-08 14:02 · copy of mygame main c93bd31"). The page reports a build's `meta.source` once (`POST /api/profiles/{id}/builds/{build}/source`) when the module has one and the build's note has none;
- "Backend: WebGPU" or "Backend: WebGL2", with the presentation config's words for that backend in brackets ("Backend: WebGL2 (the PC look differs in shadow softness)");
- the detected table in words (`panel.features()`, render-profiles.md), one row per hook: "Materials: from the profile", "Sections: in the look", "Capture: Spiffa's readback", …; the section row is "Sections: drawn on clay" where the panel cannot cut the look or the clipping probe failed, and "Sections: in the look (not checked: the look's picture changes on its own)" where the look's noise left the probe unable to tell;
- in a browser that lets Spiffa read no canvas of the look (the headless shell's WebGPU), a muted last row: "This browser does not let Spiffa read the look's canvas: captures use the plain render";
- then the panel's own words, as under the canvas.

### The canvas

- Spiffa draws the canvas itself, as it draws the diff table (section 5). Its wrapper is `bg-surface-secondary rounded-3xl`, and the Three.js profile renders transparent over it. The canvas takes focus and shows HeroUI's focus outline.
- Keys: the table below.
- 3D material constants (clay, wire, ghost, section cap) are numbers in `page/src/render/kit.js`, not UI colours: like the syntax colours (section 5), they are an exception to section 1's tokens rule. Anything drawn over the canvas (pins, marks, labels, Adjust's handles, the X-ray, lineup names) uses tokens.

### Keys

Every viewer key, the scene viewer's (section 19) included, in one table, handled in one module (`viewer/viewer-keys.js`). Digits are matched by key position (`event.code`: `Digit1`–`Digit9`, `Numpad1`–`Numpad9`), so the number row works on any layout, and Shift+digit saves whatever character the layout types; letters by `event.key`, so no key needs AltGr.

| Key | Does | Where |
| --- | --- | --- |
| N | pin (New pin) | models and scenes |
| O | ortho | models |
| T | turntable | models |
| W, E, R, Esc | Move, Turn, Size, and leave Adjust | models, while Adjust is open |
| Space | A/B flip | in the A/B flip compare mode |
| M, S, A, J | Map or 3D, Span, Area, Adjust (section 19) | scenes |
| Enter, Backspace | close the area, take its last corner back (section 20) | scenes, while an area is being drawn |
| Esc | the first that applies: put the composer's mark tool away (section 18, Pins); leave Adjust while it is open (the row above); in a scene, drop the span or area begun, else go back to Look, else let the selected prop go (section 20) | models and scenes |
| K | play or pause (section 25) | while a model has clips |
| ↑, ↓ | the previous and the next clip (section 25) | only while the canvas has focus |
| ←, → | one frame back and on, 1/30 s, while paused (section 25) | only while the canvas has focus |
| 1–9 | recall that bookmark (section 27) | |
| Shift+1–9 | save the view as that bookmark (section 27) | the owner |
| 0 | the first camera | |
| X | Rig X-ray (section 26) | |
| C | concept picture (section 26) | |

The 2D viewer's keys (0, 1, T, I, N, Space) go through the same module, with their meaning there (section 29, Keys).

The video and audio viewers' keys go through the same module, with their meaning there (sections 33 and 34, Keys).

No viewer key acts while the focus is in an input, a text area, a slider, a composer, the Screenshot overlay (its fields and its drawing surface), the Adjust card or a `Modal`. Those keep their own keys, which are not viewer keys: a composer's ⌘ Enter and Esc (section 6), the Screenshot overlay's Esc (Cancel, section 18) and a `Modal`'s Esc.

### States

While the chosen profile has no build to draw, the canvas draws Three.js at once, never a blank canvas or a spinner that does not end, and an `Alert` above it names the state. A build is named by the look ("the Game look": the profile's title, with "look" after it unless it ends so) and its arguments ("copy main"), never by a game commit. A look the address names that is not registered for the asset's kind, and As reviewed on a version that recorded no build Spiffa has, draw Three.js with the reason under the canvas. While the profiles cannot be read (a dropped connection, say), the view draws Three.js with "Couldn't read the profiles: \<reason>" under the canvas, unless Three.js was chosen, and the page reads them again every 5 s, drawing the look once they come.

| State | What shows |
| --- | --- |
| Loading | a `ProgressBar` "Loading model 12.3 of 86.9 MB" on the canvas's wrapper, until the first frame |
| The profile's build is building (queued or running) | an accent `Alert` with a `Spinner` indicator: "Building the Game look (copy main)", and "The view is in Three.js until it is built."; the build is read again every 5 s until it is done, when the look draws |
| The build failed | a danger `Alert` "Couldn't build the Game look (copy main)" with the build's error, **Show log** (the build's log in a `Modal` "The build's log", monospace, its last 200 lines) and **Use Three.js** (`profile=three`) |
| No build yet | an accent `Alert` "The Game look has no build yet" with **Build** (the owner's: `POST /api/profiles/{id}/builds {}`, the default arguments); once pressed, the Alert becomes the building one. A prebuilt profile never shows **Build** |
| Device lost | a warning `Alert` "The graphics device was lost" with **Reload view** |
| The view stopped drawing (an override view Spiffa couldn't make, or a frame that failed, a GPU error included: render-profiles.md) | a danger `Alert` "Couldn't draw this view" with **Reload view**, naming the view or the frame and the reason; an override view that failed puts the **View** select and the address back at the view shown before |
| The model failed to load | the shared danger `StateCard` "Couldn't load this model" with **Try again** |
| The version's files were purged | the `StateCard` "This version's files were removed"; its threads stay |
| The panel's model file is missing | section 21's `StateCard` "This model file was \<reason>" in the panel's place; the missing file has no Stats |

### Light copy

Only with remote access (its health has no `local`, section 3), and only for a heavy file, one with a `view` entry:

- **Copy done**: the model loads from the copy, with a muted `Chip` "Light copy · textures 2048 · every triangle" and a tertiary **Load original (256.4 MB)** that gives the original's size.
- **Copy queued or running**: the `StateCard` "The light copy is being made" with a `Spinner`, "The model loads here by itself once it is made.", and **Load original (256.4 MB)** (secondary). The model loads by itself once the copy is done.
- **Copy failed**: the danger `StateCard` "Couldn't make a light copy" with the reason in muted text and **Load original (256.4 MB)** (secondary).
- The original never loads without that press. Locally the original always loads, with no chip; `copy=1` in the address loads a done copy on either listener (server pictures).

### Panels

- 1 to 4 panels in a grid (2: side by side; 3: three across; 4: 2 × 2), all on one shared camera. With 3 or 4 panels the grid takes the content column's whole width, with no right column (Place). The phone has at most 2; there the panels of one game-look build share one canvas with the look's post pass off, rather than one renderer each (`render-profiles.md`, *Panels and devices*).
- With more than one panel, each has a header, which stays over the panel's loading, failure and light-copy cards so its source can change from there: a label `Chip` A–D, a source `Select` (this asset's versions; this version's candidates, by their letter, and its other variants, by their role; then the linked models' and images' versions), and, for a model, a `Dropdown` for the panel's LOD and profile, its button reading "model · Three.js": a LOD section (the panel version's levels, LOD levels above, so panel B can show "v3 · Far" beside A's "v4 · Far"), a Profile section (Three.js, each profile's current build by its title, *As reviewed* when the version recorded a build), then a section for each profile's last 10 done builds ("Fake look builds"), each listed by its source note ("copy try-sway · built 12-08 14:02 · mygame main c93bd31", as the profile popover's note but its arguments in place of the profile) and written `<id>:<output hash>`. Panel A's profile is the toolbar's **Profile**: either one writes the address's `profile` and `p1`. Panels B–D write their own `p2`…`p4`, so two builds of one profile side by side are two modules on two renderers.
- On the phone, a second game look (a profile, not Three.js) for a panel beside another panel's asks first in an `AlertDialog` "Two looks on a phone", "Two renderers, and the paint loads twice.", with **Cancel**, which keeps the panel as it was, and **Load both**.
- A version with candidates (`variant:a`…`variant:d` only, a round's seeds) opens with a panel for each, A to D in their order (at most 4; 2 on the phone, the source `Select` switching between them), unless the address names its panels. Another variant (`variant:nohat`) is an ordinary source in the `Select`, with no panel of its own. A candidate panel of the version on screen adds **Pick** (secondary): a `Popover` "Pick B" with a comment `TextArea` and **Pick**, as the side panel's Pick (section 13). The candidate picked last shows a success `Chip` "Picked".
- A panel whose source is a version of an image (a linked concept) shows its picture fitted under the header, from `/api/blobs/<hash>`, with no LOD and profile `Dropdown`, no 3D controls and no words; Ghost is off beside it, with "Panel B shows a picture: Ghost draws a model" in its tooltip.
- On a model, Compare (section 9) opens a model's version as panel B, beside the version on screen in panel A, and an image's version as panel B showing its picture (`p2=char-06~2~image~three`); any other kind's (a text, a video) shows beside the viewer at `vs`, as section 9 has it.
- The toolbar's **Profile** and **Settings** are panel A's: the look they choose draws in panel A, with its Alerts (building, failed, no build) and its popover. Another panel draws its source's look: with panel A's settings while it draws panel A's build, else with that look's own settings. A panel added shows the version on screen in panel A's look, and draws as panel A does. On the phone the panels share one canvas by the looks they draw, panel A's the one Profile chose, so another look for panel A parts them. **LOD** sets every panel's level, Auto applies to every panel, and As in the game places the levels for every panel whose look has `pickLod`; its line under the canvas is panel A's. **Distance** and the **Turntable** move the one camera, and **Section** cuts every panel.

### Compare modes

With 2 panels:

- **Wipe**: B over A, split by a 2 px `var(--accent)` divider with a 24 px round handle, dragged, or moved with ← and → from the keyboard.
- **A/B flip**: one panel at a time, switched with Space or the button; an accent `Chip` "A" or "B" shows which.
- **Ghost**: B as an accent-hued wireframe over A (its colour is the kit's ghost constant).

### Pins

- A pin is a 24 px numbered circle over the canvas: open `bg-accent text-accent-foreground`; resolved `bg-default text-muted`; outdated with a `border-warning` ring; selected with a focus ring. A pin behind the surface shows at 40 % opacity.
- A moved pin (its spot moved in a later version), in every viewer: the open pin's colours with a 2 px dashed `border-accent` ring 3 px outside the circle, drawn at the new place, and a `Tooltip` "Moved with the scene since v\<n>".
- A pin shows on the panels that show the version and level it was made on: a pin note's version and its view's level (`view.level`), a Screenshot pin's panel's (its `level`). A pin with no level, or whose level the version no longer has, shows on every level of its file. So each candidate panel shows only the notes made on its file. A panel in **As in the game** or **Auto** shows each level it places, whichever is drawn at the moment, so a pin made there (which names the level drawn) stays on it. While no panel shows that version and file, the note's placement on the version on screen (Current, Moved or Outdated) carries it there, onto the panels that show the same file of it. It never shows on a panel of another version, file or asset.
- A Screenshot thread's pins on the model read "4.1", "4.2": the thread's number, a dot, the pin's number. Each shows as a pin note's does, by its own panel's version and file; a click on one opens its thread.
- Resolved and outdated pins show only while the **Notes** toggle is on.
- **Posed pins**: a pin written at another clip or time than the one on screen (section 25) draws at 50 % opacity where its surface point is at the current pose, with a `Tooltip` "Written at wave 1.24 s". An Outdated pin, or one whose surface point cannot be found (its node or triangle is gone), draws at its stored point, as any pin does.
- Clicking a pin opens its thread in the right column (in the bottom `Drawer` where there is none, Place), with **Go to this note's view**: the camera and the view settings go back to the note's, the clip and the time too, and the panel it shows on draws the note's file at its level (its source in the address, and for panel A the toolbar's LOD too). Settings the build on screen does not know are dropped, and a `toast` names them. A pose the version lacks shows the rest pose, with a `toast` "This version has no clip wave: showing the rest pose".
- The list of notes, a `Card` "Notes" with a single-selection `ListBox`, has a row for each note whose pin shows (so the **Notes** toggle shows its resolved and outdated ones too): the pin's number in the pin's colours, the first line of its first comment, "author · time" as the row's description, and a success `Chip` "Resolved" or the warning `Chip` "Outdated". The selected thread's row is selected; choosing a row opens its thread as a click on its pin does. With notes on more than one panel, each panel is a section titled "Panel B · parts v1", a note listed once, under the first panel it shows on. With no pin shown there is no list.

### New pin

- In Pin mode (the toggle, or N), a click on the model stops the camera where it is (the turntable and its easing), takes the picture of that moment and opens the composer (section 6) in the right column: the title "New note on head_L" (with a clip on, the pose after it: "New note on hand_L · wave 1.24 s"), the picture as a small preview, and a tool `ToggleButtonGroup` (Arrow, Rectangle, Ellipse, Text, Freehand) for marks drawn over the live canvas. N with the pointer over the canvas pins where the pointer is; with the pointer elsewhere it turns Pin mode on or off. A pin turns Pin mode off.
- While the note is written its pin shows on the model with the next number, selected.
- While a tool is on, the camera does not move. Where the composer is in the bottom `Drawer`, choosing a tool closes the Drawer and the tools show over the canvas's foot with **Done**, which brings it back; the Drawer holding a composer closes only with Cancel or Send.
- Marks show only while the camera is at the note's view; elsewhere a muted line "Marks show at the note's view" with **Go to this note's view**.
- A click that misses the model shows a `toast` "Click on the model to pin a note".
- A Send whose answer did not come back may have made the thread, and Send again finds it (the draft's `clientId`): so from the moment Send goes until it is answered, the note keeps what it was sent with (the text read-only, the tools disabled), and a muted line under the text says "Its Send got no answer: send it again as it is, or cancel it." A refusal from the server lets it change again. After a reload the composer opens again so only when the Send never reached the server; once the server has made the thread it holds no draft of the note (section 12), so the note shows as its thread.

### Screenshot

- **Screenshot** stops the camera where it is (the turntable too, as any input on the canvas does) and opens a full-viewport overlay (`Modal`, `bg-background`) at once: the captured image fitted (a `Skeleton` while it is taken), a tool `ToggleButtonGroup` (Pin, Freehand, Arrow, Rectangle, Ellipse, Text), **Undo**, **Clear** and **Cancel**.
- The image is every panel shown (a compare mode's as it shows: Wipe both, A/B flip the one shown, Ghost panel A) side by side on the `--background` colour, each at least 700 px wide and the image at least 1400 px wide; with more than one panel each has its label burned in at its top left as its header's `Chip` ("A · v12", "B · char-06 v3").
- A press with Pin numbers a pin there, hit on the panel under it (off the model it has no hit). **Undo** takes back the last mark, pin or shape, in the order they were made; **Clear** takes them all; **Cancel** (Esc) closes the overlay and drops the Screenshot.
- The numbered pins are listed beside the picture (below it on the phone), each with a `TextField`; then a note `TextArea` and **Send** (primary), enabled when there is a note, a pin or a mark.
- Marks are drawn in `var(--accent)` with a `var(--accent-foreground)` outline; Send burns them into the image as the overlay shows them. The thread is on the page's version; its text is the note, else the pins' texts, "1. …" a line, else "Screenshot with 2 pins" or "Screenshot with marks".
- Until it is sent the Screenshot is a server draft with its clean image, so a reload opens the overlay again with every mark, at its view. A Send whose answer did not come back keeps it as it was sent, as a new pin's composer does (New pin).

### Adjust

- A `Card` in the right column: a part `Select`; a `ToggleButtonGroup` Move / Turn / Size; **Mirror**, a `Switch`, on; **Turn in steps** (45 / 15 / 5 / 1) with −/+ buttons for Twist, Swing and Out–in; a `dl` readout ("Forward 1.2 cm · Up 0.0 cm · Left −0.4 cm"; "X 0.0° Y 12.0° Z 0.0°" in Blender's axes; "Size 1.00"); **Reset part**, **Reset all** and **Hide handles**; a note `TextArea` and **Send**.
- The part's handles are drawn over the canvas, never in the look's scene, so Adjust works in every profile and override view: in Move an arrow along each of the part's axes, in Turn a ring about it, in Size a line with a square at its end, each in a token's colour (`danger`, `success`, `accent` for the side, main and forward axes). A part's axes are its parts file's `axes`: `pca`, its points' principal axes, the longest its main axis pointing from the pivot toward its middle; `body`, up, the character's left and its front. Twist turns about the main axis, Swing about the side axis (the one nearer side to side), Out–in about the forward axis, + turning either side's part out.
- **Mirror** gives the part's partner (its `mirror`) the mirrored change, across the body's middle plane; a parts file without `mirrorX` has it off and disabled.
- Adjust works on this asset's versions: on panel A, the version on screen, then on the panel last pressed on, whose version Send names (the Card says "Panel B · v1" while more than one panel shows); the handles show on the panel the pointer is over, for its version. On a panel of another asset the Card says "Adjust works on this asset's versions".
- Until it is sent, a version's changes are a server draft made at the first change, so a reload opens Adjust again with them. Send makes a thread on that version whose text is the note, else "shoe_R 0.0/1.0/0.0 cm · mirror on"; a Send whose answer did not come back keeps the changes as they were sent, as a new pin's composer does (New pin), and **Reset all** then drops them.
- A version whose `parts` file names nodes the model lacks shows **Adjust** disabled, with the reason in its tooltip.
- While Size (section 26) draws the model at another size than published, **Adjust** is disabled with "Adjust works at the published size".

### Stats

- A `Disclosure` "Stats" in the right column: a `dl` of Triangles, Vertices, Primitives, Meshes, Textures and GPU size, each as "5,719 (−312 since v12)". A change is in the foreground, a value that did not change is muted ("1,024 (no change since v12)"), and no colour judges a change. A first version's values stand alone.
- With levels, the `Disclosure` is "Stats · Far", for the level shown, and its values are that level's (Triangles, Vertices, Materials, Textures, GPU size: the meshes it shows, with nodes no level names). The change is "since v3 Far", against the newest earlier version with a level of that key; when the version before has none, its line reads "No Far in v3".
- Under it, the model file's lines against the version's budget (its `source.budget`), each where the budget has it: "Triangles 5,719 of 6,000" and "Size 182 cm along Y, target 180 cm" (the model's bounds along the budget's axis, glTF's). No colour judges them.
- Under those "Changed meshes: hand_L, cap", and "Added meshes" and "Removed meshes" lines, each mesh by its node path's last segment.
- While the stats are pending: "Stats are being made" with a `Spinner`. Stats that failed: "Couldn't make the stats: \<reason>", muted.

### Conversation for model threads

A model thread in Conversation (section 7) shows, under its location line:

- its picture (the pin's preview or the Screenshot), at most 320 px wide, `rounded-2xl`, with a pin note's marks drawn over its preview;
- the anchor in words, as the server gives them (`Thread.words`: "surface: head_L at (0.020, -0.110, 1.610) Blender, camera front-3/4 left");
- an `Outdated` warning `Chip` when the surface it is on changed;
- a **Go to view** link.

### Attach

- The new-thread and reply composers (`Thread.jsx`'s `Composer`; the edit composer has none) have an icon `Button` (a paperclip, `aria-label` "Attach files") that opens the file picker; on the phone it offers the camera too.
- Chosen files show under the text as removable `Chip`s with their name and size, each with a `ProgressBar` while it uploads. Each file uploads as section 35 (Uploads) says; a file over the server's `uploadMax` is refused with section 35's toast. Only the files the owner attached (role `attachment`) show as `Chip`s: a picture of another role kept in the same draft, such as a pin's preview, shows none, stays in the draft and goes with the send.
- In a comment, an image attachment shows as a picture at most 320 px high (`max-h-80 rounded-2xl`, as in section 6), any other file as a link with its name and size ("notes.txt · 1 KB", the name from the attachment's `meta.name`; one without a name keeps the older "Attachment · 1 KB").

### Thumbnails

In the Assets table's Asset cell only (section 10), for the kinds image, model, scene and video: a 40 × 40 `rounded-lg bg-surface-secondary` picture (`object-contain`) in place of the kind icon. An asset without a thumbnail keeps the kind icon.

### Capture mode

`?capture=1&size=WxH` on `/a/<slug>/v/<n>` is the one capture mode, used by the `spiffaViewer` automation, server pictures and the scene viewer's maps: the canvas alone at that size, with no chrome. The SVG layers that are on (the Rig X-ray, section 26; a lineup's names, section 28) are part of the picture; pins and marks never are.

Each panel's element carries its state as `data-spiffa-state` there too, where the chrome that shows it is hidden. The
automation contract, `window.spiffaViewer`, the address's keys and the panel states, is `docs/automation.md`.

## 19. Scene viewer

A scene's **Review** tab (`views/Scene.jsx`) is the scene viewer: section 18's viewer drawing the version's draw lists (the files with role `scene`, `scene:<key>`, or `variant:<name>` with a JSON MIME type; their format is [docs/scene-styles.md, *A scene's draw list*](../../docs/scene-styles.md#a-scenes-draw-list)). A scene is placed props on a terrain; it may have a path, a line it is laid out along, and works fully without one. Section 18 holds wherever this section says nothing else.

### Place

Section 18's viewer block (Place): its height, its 360 px right column (from 1280 px, while 1 or 2 panels show) and the bottom `Drawer` where there is none.

### The look

A scene draws with Spiffa's own plain three.js renderer (section 18's **Three.js** default, with the scene's own lights), whatever profiles are registered. So there is no Profile `Select` and no profile popover.

### Toolbar

Section 18's toolbar row, which scrolls sideways inside a horizontal `ScrollShadow` on a narrow screen. Of section 18's controls it keeps **Settings** (the Three.js default's), **Panels** (1–2), **Compare**, **Notes** and **Screenshot**. The model-only controls (View, Ortho, LOD, Distance, Section, Show, Lineup, Stand, Turntable, UV layout, the parts' Adjust, the animation bar) are absent, and so is the Profile `Select`. After Settings, left to right:

- a `ToggleButtonGroup` "Map" | "3D" (Map is the default; key M);
- "Cameras": the host's **Views** `Dropdown` (section 27) with the scene's label, listing the scene's cameras (the content's `cameras`) in place of the model's named views, then its Bookmarks. The cameras and their words are the data's (the scene style's `cameras`, [docs/scene-styles.md, *Cameras*](../../docs/scene-styles.md#cameras); `cameras.js`): Spiffa names only its own two, "Map" (top-down over the whole terrain) and "Overview" (framing everything), first, which the data may define again; the data's others follow in its order. A camera the draw list has nothing for (a place it names is not in the file) is disabled, with the description "Not in this scene file";
- a "Layers" `Dropdown` with checkbox items, one per layer the data defines that has anything to show in the draw list (the scene style's `layers`; `overlays.js`), by its label, in the data's order; while the data defines none, Spiffa's one layer, "All", every overlay and layer list of the draw list. A layer the address names that the data does not define is listed too, by its id, checked, with the description "This layer is not in this scene's data", so it can be turned off. The menu is hidden when there are none;
- a tools `ToggleButtonGroup` of icon buttons, each with a `Tooltip`: Look (Esc), Pin (N), Span (S), which is enabled on a scene with a path (else its tooltip says "This scene has no path to note a stretch of"), Area (A) and Adjust (J), which is enabled while a prop is selected in Look (section 20).

Panels, Compare, Notes and Screenshot stay at the right, as in section 18.

### Seed strip

Under the toolbar, a horizontal `ScrollShadow` with one ghost `Button` per draw list of the version. It is text only: "Seed 7" (`scene:7`), "Seed 7 · reversed" (`scene:7-rev`), "Variant B" (`variant:b`) or "Scene" (`scene`); thumbnails appear only in the Assets table (section 18, Thumbnails). The chosen one is the `bg-default` pill. The strip is hidden when the version has one draw list.

### The canvas

- **Map** is top-down orthographic, with +z up the screen. Two red arrows on the path, near its start and (smaller) near its end, point the way it runs. A left drag pans, the wheel or a pinch zooms, and it never rotates.
- **3D** orbits with a left drag and pans with a right drag. Neither the camera nor its target ever goes below the horizon or under the terrain.
- The 3D content's colours are scene data, not UI colours: the file's own terrain colours, the plain shapes' colours of the scene's style (`style.js`, [docs/scene-styles.md, *Shapes, nodes, turns and tilts*](../../docs/scene-styles.md#shapes-nodes-turns-and-tilts)), and the lights, the water and the magenta box as named constants in `three-scene.js`. Like section 18's kit constants, they are an exception to section 1's tokens rule.

### Readout

- Under the canvas, one muted 13 px Geist Mono line (`font-mono text-code text-muted`) for the pointer or the selected pin: on a scene with a path "54.2 m along the path · left · 2.1 m off its edge · 0.4 m above it · ground · near shed-3 (shed) 4.2 m", on one without "(12.3, 0.4, -18.0) · ground · near shed-3 (shed) 4.2 m" (the nearest prop only within 50 m), or "—" off the terrain.
- Unmapped props: a muted line, shown only when there are any. One prop: "1 prop has no model in the kit: bucket. It shows as a magenta box." Several: "2 props have no model in the kit: bucket, shed. They show as magenta boxes."
- A kit that did not load (an error answer, a corrupt file, a loader failure): a warning line (`text-sm text-warning`) for each such kit, above the unmapped line, which leaves its props out: "Couldn't load the kit test-kit.glb: 500 Internal Server Error. 2 of its props show as magenta boxes: barn, crate." (one prop: "1 of its props shows as a magenta box: barn."). The console has a warning with the error itself. A kit file the version lacks is not a failed load: its props stay in the unmapped line.

### Layers and overlays

Drawn in the pin layer's SVG (section 18, Pins), each path's `data-role` its layer's id: an overlay's polylines and rings, and the rings round a layer's props, `stroke-warning` 2 px; a field's items' outlines `stroke-muted` 1 px; labels 12 px `fill-foreground` with a 3 px `stroke-background` halo.

### States

| State | What shows |
| --- | --- |
| No draw list | the `StateCard` "No scene file in this version" |
| The draw list is missing (section 21) | the `StateCard` "This scene file was not found when it was imported" / "Its notes are kept: see Conversation." |
| Loading | a canvas-sized `Skeleton` with a `Spinner` |
| Device lost | section 18's warning `Alert` with **Reload view** |

### Compare

Section 18's panels and compare modes, with at most 2 panels (versions or draw lists of this asset) and one camera.

### URL

- The model viewer's keys (`viewer/url.js`): `role` (the draw list's role), `ps`, `panels`, `cmp`, `p1`, `p2`, and `cam` with an optional 8th field, the orthographic height: `cam=px,py,pz,tx,ty,tz,fov,height` (7 fields are still read).
- The host's `preset=<id>` (section 27: the camera chosen in Cameras, by the id its data gives it, dropped when the camera moves). An orthographic camera of the data shows in Map, any other in 3D: the address opens Spiffa's map in Map and any other id in 3D, and once the draw list is in, the camera's own mode. An id the data does not define is dropped, with a `toast` "\<id>: this camera is not in this scene's data".
- The scene's own keys: `mode=map|3d` (absent means map), `tool=pin|span|area|adjust` (absent means Look) and `layers=<id>,<id>` (the data's layer ids; absent means the layers the data has on by default, `-` none).

## 20. Scene notes

The tools of section 19's toolbar make notes on the scene. Pin, Span, Area and Adjust open section 18's composer, in the right column or in the bottom `Drawer` where there is none (section 18, Place).

- **Pin**: a click or a tap drops a numbered accent pin and opens the composer. Its title is "New note at 54.2 m along the path · left" (on a scene without a path "New note on ground near shed-3 (shed)", or on a prop "New note on shed-3 (shed)"), and its first line is the spot's readout (section 19).
- **Span** (on a scene with a path): the first click near the path (within 15 m of its edge; elsewhere a `toast` "Start a span near the path") starts it and the second ends it; between them the band follows the pointer. It is drawn as a 6 px `stroke-accent` band along the path's edge on the first click's side, its numbered pin at its middle. The composer opens at the end, titled "New note along the path 20.0–60.0 m · left", with a `Switch` "Both sides" in its header.
- **Area**: each click adds a corner. Enter, or a click on the first corner, closes it (at least 3 corners); Backspace removes the last corner and Esc cancels. It is drawn as a `stroke-accent` outline with `fill-accent/12`, its numbered pin at its middle; the composer is titled "New note on an area of 4 corners", its first line the size, "100 m²".
- A pin, a span or an area made, the tool goes back to Look, as Pin mode ends with a pin (section 18). In Look a click selects the prop under it, its footprint dashed in `stroke-accent`; a click elsewhere, or Esc, lets it go.
- **Shapes**: section 18's notes-layer tools (Arrow, Rectangle, Ellipse, Text, Freehand) attach to the note being written. In Map they are stored in world XZ metres and stay on the ground when the camera moves. In 3D they are stored in canvas pixels at the note's camera and show only at that camera, as on models.
- **Adjust**: select a prop in Look and press Adjust. Section 18's gizmo appears (move on the ground, turn about up: its arrows and its ring together), with an inline `Form` of three `NumberField`s, "Along the path (m)", "Toward the path (m)" (on a scene without a path "Toward +z (m)" and "Toward +x (m)") and "Turn (°)", and a tertiary **Reset**, under the composer's title "New note on p1 (bench)". The composer sends it. The gizmo is SVG in the overlay and moves Spiffa's own scene.
- **Screenshot**: section 18's overlay. Its pins hit the scene (ground, path, props, water), and each pin's row beside the picture starts with its readout.

### Existing notes

- Numbered pins, spans and areas, in the same layer. Resolved ones show only while **Notes** is on (section 18, Pins); outdated ones never show on the canvas (below).
- A scene thread's card in Conversation shows `thread.words` as its location line (its camera by the id the anchor keeps), section 18's picture (the preview or the Screenshot) and **Go to view**, which sets the mode, the camera and the draw list from the anchor: a camera the data defines by its id as the `preset`; one it does not define shows at the note's own camera, with a `toast` "\<id>: this camera is not in this scene's data". A bookmark at such a camera reads "3 · \<id> (this camera is not in this scene's data)".
- A moved note shows the moved marker (section 18, Pins) and, in its card, a default `Chip` "Moved". An outdated one appears only in Conversation, with section 18's `Outdated` chip and its old words.

## 21. Missing files and withdrawn versions

A **missing** file is one a version lists without its bytes: its `missing` field holds the reason. A reason is a lower-case phrase that reads after "This file was", because the viewers' title joins the two (below): "not found when it was imported", "overwritten by a later build", "removed from review at the owner's request" or "not proven to be the approved file". The import gave a file it could not attach the first of these unless its rule named another, so a scene file it could not find or prove exact is "not found when it was imported", never a short form such as "not found at import". A **withdrawn** version is kept with its verdicts but no longer offered.

- **Files panel** (section 14): a missing file's row shows its role and name muted, with no size, a soft warning `Chip` size sm "Missing" at its right, and under the name the reason with a capital first letter ("Not found when it was imported", "Removed from review at the owner's request", "Not proven to be the approved file") in muted 12 px on one line, a long one cut with an ellipsis and whole in the line's `Tooltip`. The reason is a second line of the row's `Description`, which the option names in its `aria-describedby`, so a screen reader hears the name, then "Missing: \<reason>".
- **Heading** (section 4): the Files pair counts a missing file: "3 files · 12.4 MB · 1 missing", and "1 file missing" when every file is missing, never "1 file · 0 B".
- **Viewers**: every viewer shows a missing file as section 19's `StateCard`, with its reason. The title joins "This scene file was" and the reason ("This scene file was not found when it was imported"; "This model file was" in the 3D viewer, "This file was" in section 14's list), and the line is "Its notes are kept: see Conversation." In section 14's list its icon, title and line are the body of the file's card, whose header has no size and no **Download**.
- **Withdrawn versions**: the version picker's list (section 4) leaves out every withdrawn version but the one on screen, which its trigger reads, so it never offers one. A withdrawn version opened by its link gets a default `Chip` "Withdrawn" on the kicker line (`AssetHeading.jsx`, which draws a draft's "Draft" chip too), after "\<Kind> · \<place>", and a default `Alert` under the pairs (on the phone, under the Details line): "This version was withdrawn." / "It is kept as the evidence of its verdicts."

## 22. Imported notes

Imported notes are threads like any other, marked as imported, and their asset is listed like any other, by its own state.

- A default `Chip` "Imported" on an imported thread's first meta line (section 6).
- The asset list (section 10) has no list of its own for them: their open threads count in the asset's **Open threads** column, and an imported version awaits no verdict, so it puts its asset under "Waiting for you" only once something new happens on the asset after the import.
- An unread imported thread, or one the owner has written in since, awaits an agent like any owner note (section 6's "Waiting for agent").

## 23. Requests

The Requests view (`/p/<handle>/requests` and `/requests`, `Requests.jsx`, under `Chrome`, built on `requests.js`): what agents and Spiffa asked the owner to allow, an archive, removing a version's files, a project's first assets.json, renaming an asset, or a project's changed spiffa.json (Spiffa's own request), allowed or denied one by one or all at once in one list, locally or on a paired device alike. Import requests, from when Spiffa imported earlier review tools' data, and look requests, from when agents registered and changed looks (0.1; a project's spiffa.json gives its profiles now), are kept as history and shown as below; none is filed now. The asset list's column and title style (section 10):

- **Head**: "Requests" (`Typography.Heading level={1}`, `text-3xl`), and the muted line "What agents asked you to allow, the newest first." On `/requests`, under it the muted line "Projects have requests of their own: " with a link per listed project that has pending requests, "\<name> · n", to its Requests view.
- **Parts**: in a project, its requests (a request's `project`, its handle) under the project's name, then the machine's (`project` "") under "Local machine"; on `/requests`, the machine's alone, under "Local machine" (`shownIn`). Each part is a `section` named by its heading, a muted 14 px `h2`, and is left out when it has no rows; a tab with no row in either shows its empty state.
- **Tabs** (as section 10's): "Pending" with its `Count`, and "Decided". The chosen tab is `?tab=decided` (`replaceState`); Pending has none. One read, `GET /api/requests?status=all`, gives both lists: the pending the newest first, the decided the one decided last first.
- **Allow all and Deny all**, on Pending, at the tab line's right (under the tabs on a narrow screen): a secondary **Deny all** and a primary **Allow all**.
  - Both send every id shown (`POST /api/requests/allow` or `/deny`, `{ids}`), so a request filed since is never decided unseen. Allow all leaves out a settings request that widens anything (`allowedWithAll`: a new folder agents may publish from, or a profile new or changed), which the owner opens and allows on its own; when it left any out, its toast says so: "A settings request widens what agents may do: allow it on its own." ("n settings requests widen … allow each on its own."). A pending import request is refused ("Spiffa no longer imports: deny this request").
  - Deny all is disabled when nothing is shown, Allow all when nothing it would allow is. Neither opens a dialog.
- **Rows**: one `<ul>`, its rows separated by `border-separator`, with no cards. Each row (its `id` `r-<id8>`, `anchorOf`) has:
  - the title (`titleOf`, what allowing it does with a capital: "Archive char-06", "Remove the files of char-06 v1", "Change the settings of atlas", "Rename char-06 to char-07", and in kept history "Register the look mine", "Replace the look mine" for an add of a look registered already, "Change the look mine", "Import the review history", "Rename props/lamp to lamp, taking old-lamp's assets.json entry"), 14 px, medium; a rename row has no detail pairs;
  - for a request that replaced a pending one (`replaced`), `replacedWords` in `text-warning` 12 px: "Replaces an earlier request. Changed: Build, Module." (what differs, by the rows' labels in their order), or "Replaces an earlier request, which asked the same."; a settings request, which Spiffa files in place of a pending one only for other settings, "Replaces an earlier request for other settings.";
  - for a look (kept history), `detailsOf`'s label/value pairs, each only when given: an add's Title, its File, or Folder, Build, Arguments and Out, then Entry, Module (the stored module's build, its first 7 characters, and its file count: "1a2b3c4 · 2 files"), Default for, Kinds and Timeout; a set's Title, Export map, Argument defaults, Default for ("none" for none), Timeout and Settings layout. An add that replaces a registered look shows the look as allowing it leaves it, "none" for a row it drops, and under each value it changes "Now \<the value now>" (`nowOf`; "Was" once decided), muted, the value in mono. The labels are muted 12 px, the values `font-mono text-xs`, a build command in `Typography.Code` at the same 12 px. Then each file stored with the request with its size: while it is pending a `Link` to `/api/blobs/<hash>?name=<path>`, once decided plain text, as a decision lets go of the files;
  - for an import, `detailsOf`'s pairs, as a look's are shown: Counts, what its dry run found as a compact list, each key it found any of with its count and how many are new ("assets 221 (3 new) · versions 1,204 · files 2,022", "nothing" for none), Problems, each kind with its count ("collision 2 · build-guess 14", "none"), and, allowed, Job, the import job it started;
  - for a settings request (`settings`, api.SettingsAsk; its title "Change the settings of \<handle>", its reason "\<handle>: settings changed"), each widening (`widens`) as a `text-warning` 12 px line with a `TriangleExclamation`: "New folder agents may publish from: \<root>", or "Profile \<id>: new", "Profile \<id>: its command changed" or "Profile \<id>: its folder changed" (`wideningWords`); then a diff per changed file (`settingsFiles`): `spiffa.json`, then the guide, then each scene style by its name, then any other file either snapshot names. Each is a bordered `Disclosure` whose trigger reads the path in mono with `+a −d`; the first is open, the rest collapsed. A diff is the `diff` package's `createTwoFilesPatch` of the approved text (`before`, "" for none) and the asked one (`after`), parsed by `diff.js` and drawn as Files changed's table (section 5), without comments (`SettingsRequest.jsx`);
  - for a look of a folder Spiffa builds (`buildsLater`, kept history), the muted 12 px line "Later builds of this folder are used without asking.";
  - the reason, muted;
  - "\<agentName> · \<relative time>", muted 12 px;
  - at the right (under the text below 640 px), a secondary sm **Deny** and a primary sm **Allow**.
- **Presses**:
  - The pressed button waits (`pending()`). Success reloads the list.
  - A failure is a danger toast, "Couldn't allow \<title>" or "Couldn't deny \<title>", with the server's message.
  - Allow all's answer gives the toast "Allowed n".
  - Each entry of `failed` gets a danger toast, as a row's failure does, with its error. Allow all or Deny all failing as a whole is a danger toast "Couldn't allow the requests" or "Couldn't deny the requests", with the server's message.
- **Decided rows** show a soft `Chip`, "Allowed" (success) or "Denied" (default), in place of the buttons, and under it "by \<decidedBy> · \<relative time>", muted 12 px.
- **States**, in the tab's panel:
  - Loading (the list): two skeleton rows.
  - Empty, a `StateCard` (`Tray`): Pending "No requests", "When an agent asks for something only you may do, it shows up here."; Decided "No decided requests yet".
  - A failure, first or later: the danger `StateCard` "Couldn't load the requests" with the server's message and **Try again**, in place of the tabs, as section 10's.
- **Live** (section 11): `useLive({})`; every event reloads the list, events within 150 ms of each other once. Off live, `LiveAlert` shows in the banners stack.
- **`#r-<id8>`**, a request's address (the `url` an agent's request answers with, `api.RequestURL`: `/p/<handle>/requests#r-<id8>` for a project's, `/requests#r-<id8>` for the machine's): once the first list comes, or when a hash is typed by hand, the tab that holds the row opens, and the row is brought into view (`reveal`) and gets `bg-default` for 2 s, on its box, which reaches 12 px past the column's edges, between the separators; its text keeps to them. A row that is gone shows nothing.

## 24. assets.json and decisions

What the project's `assets.json` ([*Its assets.json*](../../docs/operations.md#its-assetsjson)) says of an asset, its decision log, and the owner's acts that write the file, on the asset page and the list (`Entry.jsx`, built on `entry.js`). Spiffa never commits: what it writes shows as not committed yet until someone does. Generic words only, as everywhere.

- **The side panel's assets.json section**, under Linked (section 14), on every kind but a code review, also on an asset with no version. It is there when the asset has an entry in the main folder's file (`entry`), another checkout holds a copy that differs (`elsewhere`), or the main file has a problem (`fileProblem`); else it is left out. Its `text-nav` header is "assets.json". Under it:
  - with an entry, a `dl` of the heading's label/value pairs (`AssetHeading.jsx` `Meta`), `entryLines`'s Use, Status and Version: **Use** a small `Select` (`aria-label` "Use") of game, marketing, store and reference, which sets the use (`PUT /api/assets/<slug>/-/entry {use}`; a refusal is the danger toast "Couldn't change the use" with the server's message; the server writes the checkout of the asset's latest version, and when that is not the main folder the Select still shows main's use, so the success toast "Use set to \<use> on \<branch>" (its folder when no `elsewhere` copy names its branch) says "This panel shows the main folder's assets.json, which keeps \<use> until \<branch> is merged.", `writtenElsewhere`); Status as written ("accepted", "wip"); Version "v8", "none" for 0. Then the entry's folder, muted 12 px, truncated with the whole path in its `title`, and while the entry differs from the one at the checkout's HEAD the warning soft `Chip` "Not committed yet";
  - each `elsewhere` copy as a muted 12 px line, `elsewhereWords`, the server's `EntryCopyWords`: "on feat/x: accepted v8, not merged, not committed yet" (a detached checkout named by its folder); a checkout whose file cannot be read (its `error`, such as one left with conflict markers mid-rebase) in `text-danger`, "on feat/x: assets.json cannot be read: line 1: …";
  - each `fileWarnings` line ("\<path> is not v\<N>'s \<role>") in `text-warning`, 12 px;
  - the `fileProblem` in `text-danger`, 12 px, as an alert (`role="alert"`).
- **Decisions**, the next section, for a whole asset of a project (`keepsDecisions`), read from `GET /api/assets/<slug>/-/decisions` (the file the asset's acts write, which may be a worktree's) with the asset and on each live reload; no decisions, no section. Its header is "Decisions". A read-only list, the oldest first; each row:
  - the text, 14 px;
  - "by \<agent> · \<relative time>" (the update's time once updated), muted 12 px;
  - its references, each a `Link` to the reference asset bound to that entry id (`entryId` in the project's asset list), its first 8 characters muted while none is known; and the threads it came from, each a `Link` "Thread \<id8>" to `#t-<id8>` (section 4's thread address);
  - at the right a ghost sm **Delete** (`aria-label` "Delete the decision \<text>"), which opens the danger `AlertDialog` "Delete this decision?", "It is removed from assets.json.", with **Cancel** and the danger **Delete decision** (`pending()`), sending `DELETE /api/assets/<slug>/-/decisions/<id>`. A failure is the danger toast "Couldn't delete the decision" with the server's message.
  - No edit and no reply: agents write decisions, merging or updating overlapping ones; the owner only deletes.
- **Make a decision**, on an open thread (not on a resolved one), a tertiary sm button (`Flag`) beside Reply. It opens the thread's Composer (section 6) in place of the buttons, under the draft key `decide:<thread id>` (reopened after a reload, as a reply's is), with the verb **Ask**, the label "Make a decision", the placeholder "Add a line for the agent (optional)", no Attach, and an empty text allowed. Ask sends `POST /api/threads/<id>/decide {body, clientId}`; the server words an empty one. The thread then waits for an agent ("Waiting for agent", section 6).
- **Chips on comments**, on the meta line after the time: a comment whose data has `decide` (the owner's ask) the accent soft `Chip` "Decision asked"; one whose data has `decision` (an agent's answer) the success soft `Chip` "Decision".
- **Pictures as references**: under each picture of a thread, an attachment or a Screenshot under its comment's text, and a model's or a scene's note picture under it (section 18), a ghost icon button "Picture actions" (`Ellipsis`) opens a `Dropdown` with **Mark as reference** (`POST /api/threads/<id>/references {hash}`), or, once marked (the thread's `references`), **Unmark reference** (`DELETE /api/threads/<id>/references/<hash>`); a marked picture has the accent soft `Chip` "Reference" before it. A refusal is a danger toast, "Couldn't mark the picture as a reference" or "Couldn't unmark the reference", with the server's message. The reference asset then shows under Linked's References.
- **A change waiting for a branch.** Spiffa never writes the main checkout ([docs/data.md, *Pending changes*](../../docs/data.md#pending-changes)): an act whose write would go there is held, and the panel's entry shows main's file as Spiffa sees it, the change laid on it. While the asset has one (`pending`), the assets.json section (there for it even with no entry) ends with one muted 12 px line, `pendingNote`, "assets.json: 1 change waiting for a branch", or once an agent picked it, "assets.json: 1 change picked into \<branch>, waiting for its merge" (its folder when the checkout has no branch). It is a `Tooltip.Trigger` (`data-pending-note`), its `Tooltip` what changed (the server's `changes`, "status accepted, version 5") and "\<why> · \<relative time>" muted. No button, no tab, no count: agents pick it (`spiffa assets pick`), and the line goes once main has it.
- **Approve** (section 13) writes the approval to the project's file; its answer's `assetsFile` (`approveNote`) is a toast when the write failed, the danger "Approved, but assets.json was not updated" with its `error`, or when it went to another checkout's file since the version's own has none (its `target`), the success "Approved; assets.json updated in another checkout" with its `message`, which names both. A write where it was meant to go, nothing to write, or a write held for a branch (`held`, the panel's line says it) has none.
- **Versions**: a version the entry maps to one of its own (`entryVersion`) has the success soft `Chip` "v\<N> in assets.json" (`entryVersionChip`), in the heading's Version pair and on its row of the version picker.
- **The asset list** (section 10): an asset's title is its entry's name (`entryName`) when it has one, else its name; the list shows its category (section 37); an asset of a project whose main folder's file lacks it (`notInFile`) has the soft default `Chip` "Not in assets.json" beside its status.
- **Live** (section 11): `assets.changed` and `assets.written` (and the asset's own `assets.held`, `assets.picked` and `assets.done`) reload the list and the asset page, as other events do; the asset page hears them even when they name no asset or another.

## 25. Animation

A 3D model's clips, played by Spiffa's own clock under every look (Spiffa owns the clock, the clips and the rest pose; a look with `poseModel` adds its rules after Spiffa poses the model). Section 18 holds wherever this section says nothing else.

### The bar

A bar under the canvas, shown when any panel's model has clips. One row on a desktop, left to right:

- the clip `Select`: "Rest pose" (the pose the file loaded in, Spiffa's, not the bind pose), then each clip with its length, "wave · 2.00 s";
- icon `Button`s previous, play-pause and next (`aria-label`s "Previous clip", "Play" or "Pause", "Next clip");
- a scrub `Slider` (0–1000 across the clip) with the time after it, "1.24 / 2.00 s", in 13 px Geist Mono (`font-mono text-code`);
- speed, a `ToggleButtonGroup` 0.25× / 0.5× / 1×;
- **Loop**, a `Switch`, on;
- **Shapes**, a `Select` ("The look's rules", "Manual"), shown only when the look has `poseModel`.

On the phone (below 768 px) the bar takes two rows, and speed becomes a `Select`.

### Shapes

- **Manual** opens a `Disclosure` "Shapes" under the bar with one `Slider` (0–1, step 0.05) per morph name. A name longer than its label's column is cut short with an ellipsis before the value ("WarningFin…"), the whole name in a `Tooltip` on the label. A look without `poseModel` (Spiffa's Three.js among them) has only manual shapes: the `Disclosure` shows without the Select when the model has morphs.
- Under **The look's rules**, a `Disclosure` "Other shapes" has a `Slider` per morph the rules leave alone (those outside the look's `ruledMorphs`), shown when some are left. A look that names no ruled shapes lists every shape, with the muted line "This look does not say which shapes its rules drive: those follow the rules".

### One clock

- One clip, time and speed drive every animated panel. A panel whose model lacks the clip stays at rest, with the muted line "No clip wave" in its header. When no panel's model has it (the address's `clip=wave`), one panel too, the clip `Select` shows "No clip wave" as its choice (an item after the clips, gone once another is chosen), the time reads "0.00 / 0.00 s", and scrub and play are disabled.
- A panel on a recorded legacy build stays at Spiffa's rest pose, with the muted line "This recorded build keeps its own pose: switch to Three.js to play clips" in its header. When every panel is one, the bar's controls are disabled, with that sentence as their `Tooltip`.
- Keys (section 18, Keys): K plays and pauses; ↑ and ↓ go to the previous and the next clip, and ← and → step 1/30 s while paused, these four only while the canvas has focus.
- The address keeps the pose: `clip=<name>` (absent: the rest pose), `t=<seconds>`, `play=1`, `speed=0.25|0.5` (absent: 1×), `loop=0` (absent: on), `shapes=manual` (absent: the look's rules where the look has them) and `mo` (the sliders' weights).

## 26. Rig X-ray and concept picture

### Show

**Show** (section 18, Toolbar) opens a `Popover`:

- `Switch` "Rig X-ray" (X);
- `Switch` "Concept picture" (C), with a `Slider` "Opacity" (0–1, step 0.05, default 0.5) under it;
- `Switch` "1.8 m figure": a clay figure 1.8 m tall, standing on the ground 0.4 m right of the model (of a lineup, of its last member), drawn into the 3D view as the concept picture is;
- `Select` "Size": As published, Fit to a 1.668 m figure (`fit=figure`), 1 m high (`fit=unit`): the model scaled to that height, centred on its x and z, its lowest point on the ground; pins stay on the same spot of it.

A switch that cannot serve is disabled, with its reason in a `Tooltip` (section 18's rule), and its key does nothing:

| Case | Disabled | Reason |
| --- | --- | --- |
| The model has no skeleton | Rig X-ray | "This model has no rig" |
| A pixels-only look, a recorded legacy build included | Concept picture, 1.8 m figure | "This look hands back finished pictures: switch to Three.js" |
| No linked concept picture | Concept picture | "No linked concept picture (link one with made_from)" |
| No figure found against the concept picture's corner colour | Concept picture | "Couldn't find the figure in the concept picture" |
| A lineup (section 28) | Concept picture | "Concept pictures show on one model" |
| A lineup (section 28) | Size | "One model at a time" |

The address keeps them: `xray=1`, `concept=<opacity>`, `figure=1` and `fit`.

### Rig X-ray

- Drawn in the pin layer's SVG (section 18, Pins), over every look and override view: each bone a 2 px line, each joint a 5 px dot; the left side `stroke-danger`, the right `stroke-accent`, the centre `stroke-warning`.
- Hovering within 8 px of a joint shows its name as a 12 px `fill-foreground` label with a 3 px `stroke-background` halo (section 19's label style).
- It follows the animation (section 25).

### Concept picture

- Drawn into the 3D view, not the SVG: a layer in the look's own render call, so captures carry it. The front picture shows while the camera is in front of the model, the back picture otherwise.
- The pictures are the `made_from` image asset's newest version that is not a draft: the first file whose name holds "front" is the front, the first holding "back" the back; a version with no front shows its first picture as the front, and no back. Each is scaled and placed so its figure's box (the pixels unlike its four corners' colour) meets the model's bounds, on panel A.
- C turns it on at the default opacity, 0.5, and off.
- It has no chrome of its own.

## 27. Views and bookmarks

### Views

The **Views** `Dropdown` (section 18, Toolbar; a scene's keeps the label "Cameras", section 19) lists:

- "Around": Front, 3/4, Side, Back, Top, Below, Sun left;
- "Body": Throat, Left armpit, Right armpit, Left hand, Right hand, Feet;
- "Bookmarks": each of 1–9 that is set, named from what it holds (its named view, else "Camera", then its override view and its pose), "3 · Throat, clay";
- then the owner's item **Save this view as a bookmark**: it saves to the next free number, with a `toast` "Saved as bookmark 3"; when all nine are set, a `Modal` asks which to replace.

Rules:

- A view the model cannot give is disabled, with its reason ("This look has no sun").
- A body view drawn from the figure's proportions, where no bone matches, stays enabled with the item description "No neck bone found: shown from the figure's proportions".
- Below has the item description "Turns the ground off" when the look draws a ground.
- Choosing a view sets the host's `preset`; moving the camera drops it (section 19's rule). Recalling bookmark 3 sets `preset=3`, and an address with `preset=3` and no camera opens at bookmark 3, its camera and its view.

### Bookmarks

- Bookmarks belong to the asset, on the server, so local and remote access share them. The owner sets them; agents see them read-only.
- Keys (section 18, Keys): 1–9 recall a bookmark, Shift+1–9 save the view as that one, 0 goes back to the first camera.

## 28. Lineups and stands

### Lineups

- A lineup asset's **Review** tab draws its members in one panel. Each member has a floating name 0.15 m above its bounds: the member's `label`, else its asset and version, "chair-03 v12". The names are in the SVG layer, with section 19's label style and halo.
- A lineup's first view (and key 0) is from the front, 10° above the centre of the row's bounds, as near as keeps every corner of those bounds within 88 % of the view's half width and half height as the camera projects them: the row fills about 85–88 % of the canvas's width or height, whichever binds first, at any aspect.
- Names that would overlap (a long row on a narrow panel, as at 390 px) are staggered: from the left, each takes the lowest of three rows, each 15 px above the one before, where it overlaps no name already there (6 px apart), centred over its member, or moved in from the panel's side as far as keeps it whole (4 px in). A name that fits in no row is left out, so every name drawn can be read; the member keeps its place, and its name shows again when the camera comes nearer.
- A pin on a member is a note on that member's version, with `page` naming the lineup and the member's index in `view.member`; its marker shows once, on that member, so equal members (Four sides) stay apart. A Screenshot on a lineup keeps the members in its panel's `line`, and a Screenshot pin on a member names it (`member`) and is on that member's version and file.
- The **Lineup** `Dropdown` (section 18, Toolbar), on any model version:
  - "With what it replaces", only when the asset has a `replaces` link;
  - "Four sides", disabled with the item description "No model file in this version" for a version with no model file, with "One model at a time" on a lineup's own version (one that holds a `lineup` file), and with "A lineup never lists a draft" on a draft;
  - "Add a model…": a `Modal` with an asset `ComboBox` of model assets and a version `Select` of the chosen asset's versions that are neither drafts nor withdrawn, its newest chosen; an asset with none has the `Select` disabled with the description "No version to line up: a lineup lists no draft and no withdrawn version";
  - "Clear lineup".
- A lineup never lists a draft: promoting a draft renumbers it. The server refuses a lineup file with a draft member, and the menu offers none: on a draft version a row starts without it, and "With what it replaces", with no row to add to, is disabled with "A lineup never lists a draft". A lineup stored before with a draft member opens; a member whose draft a promote renumbered is left out in its place, named "char-03 v3 · couldn't be read".
- **As in the game** (`lod=game`), **Auto** (`lod=auto`) and **Distance** apply to every member.
- Stats, Adjust and Pick are disabled on a lineup, with "One model at a time"; Concept too, with its own reason "Concept pictures show on one model" (section 26).
- Remotely, a member whose light copy is not ready is left out, keeping its place in the row, and its name reads "chair-03 v12 · light copy being made" until it is.
- The address keeps a lineup made from the menu as `line`.

### Stands

- **Stand** (section 18, Toolbar) draws the version's model as a stand of trees, the version's levels (section 18, LOD levels) as its levels, nearest first. Its `Popover`:
  - `NumberField` "Trees" (10–400, default 160);
  - one `NumberField` per level after the first: "\<Name> from (m)", such as "Mid from (m)" and "Far from (m)" (default the level's `from` when it is registered, else 36 and 70 by the level's key whatever levels there are: a version with `lod:far` alone starts Far at 70; another LOD role after the first level at 36 + 34 × its place, each at least 1 m past the one before);
  - `NumberField` "Seed" (default 7);
  - `Switch` "Wind", on;
  - a tertiary **Reset**.

  The icon `Button` beside Stand opens it while the stand is on. Below 640 px, where Stand is in the **More** `Dropdown`, its item opens the `Popover`, which then starts with a `Switch` "Stand"; while Stand is disabled, its reason (the table below) is under that `Switch` in muted 14 px text, as no pointer hovers on a phone.
- Under the canvas, one muted 13 px Geist Mono line (`font-mono text-code text-muted`): "160 trees · in view 42 × 5,120 + 88 × 1,240 = 324k triangles · shadow 96k".
- The address keeps it as `stand`.

Stand is disabled, with its reason in a `Tooltip`, which opens on keyboard focus and when the mouse rests on it for 300 ms, whatever input came before:

| Case | Reason |
| --- | --- |
| Spiffa's Three.js | "Spiffa's Three.js draws no stand: choose a look that draws one" |
| A look without `createStand` | "This build of <the look's title> draws no stand: build a newer one" |
| A version with no model file | "No model file in this version" |
| A lineup | "One model at a time" |

When the stand reports no wind (`StandInfo.wind` false), the "Wind" `Switch` is disabled with the look's own `windNote`, shown as it comes.

## 29. 2D viewer

An image's **Review** tab (`views/Image.jsx`) is the 2D viewer: Spiffa draws the version's pictures itself, deep-zoomed from the server's zoom tiles (OpenSeadragon). Sections 1 to 3 hold, and section 18 wherever this section says nothing else.

### Place

- The image asset's **Review** tab, and any asset's picture file opened with `?file=<role>:<name>`: on another kind a muted link above the viewer goes back to that kind's own Review ("← Back to the model", "← Back to the scene").
- Section 18's viewer block (Place): its height, its 360 px right column (from 1280 px, while 1 or 2 panels show: the selected thread, the composer, the readout) and the bottom `Drawer` where there is none; on the phone (below 768 px) 60 dvh.

### Toolbar

Section 18's `Toolbar` and its wrapping, at every width: below 640 px too it wraps rather than scrolling sideways, so every control is in view on the phone, with Channels, Tile 3 × 3, Read colour and Notes in a **More** `Dropdown` at its end, Compare a `Select` of its modes (a mode that cannot serve disabled, its reason under it), and the controls at the right wrapping at the right of their rows. Left to right:

- **File**: a `Select` of the version's pictures (roles `image`, `variant:*`, `texture:*`, `render:*`, `reference`), shown when there is more than one;
- **Fit**, an icon `Button` (0), and **1:1** (1);
- the zoom in muted Geist Mono, "37 %";
- **Channels**: a `Select` of RGB, Red, Green, Blue and Alpha;
- **Tile 3 × 3**, a `ToggleButton` (T);
- **Read colour**, a `ToggleButton` (I);
- at the right: **Panels**, a `ToggleButtonGroup` 1–2, up to 4 for candidates (1–2 on the phone); **Compare** (Side by side, Wipe, A/B flip, Onion skin, Difference), shown with 2 panels; while Onion skin, a `Slider` "B 50 %"; **Pin**, a `ToggleButton` (N); **Notes**, a `ToggleButton`; **Screenshot** (secondary).

A control that cannot serve is disabled, with its reason in a `Tooltip` (section 18's rule): "Difference needs two pictures of the same shape".

The address keeps them: `file`, `vr` (the view), `ch`, `tile`, `cmp` (`off` for Side by side, `wipe`, `flip`, `onion`, `diff`), `wipe` and `onion`; `docs/automation.md` lists them.

### Keys

Through section 18's key module (`viewer/viewer-keys.js`) and its focus rules: 0 Fit, 1 1:1, T Tile 3 × 3, I Read colour, N Pin, Space A/B flip. Digits 2–9 do nothing here (in 3D they are bookmarks).

### The canvas

- Spiffa draws it (OpenSeadragon), as section 18's canvas; its wrapper is `bg-surface-secondary rounded-3xl`.
- Transparent pixels show over a 16 px checker of `var(--surface-secondary)` and `var(--default)`.
- OpenSeadragon's own buttons, navigator and keys are off.

### States

| State | What shows |
| --- | --- |
| A small picture | it loads at once |
| Zoom tiles queued or running | the picture's thumbnail fitted, with a `Chip` "Making zoom tiles" and a `Spinner`; locally a tertiary **Load original (19.0 MB)**. Before the thumbnail is made, the `Chip` and Load original alone in the canvas's middle. The thumbnail, then the zoom tiles, show by themselves once they are made |
| Zoom tiles failed | the `StateCard` "Couldn't make zoom tiles" with the reason in muted text, **Retry** (the owner's) and locally **Load original (19.0 MB)** |
| A picture without zoom tiles over 2048 px on its long side or over 4 MB, remotely | the `StateCard` "This picture is too large to load here", "It has no zoom tiles, and at 19.0 MB it loads only locally."; nothing loads |
| A type the browser cannot draw, without zoom tiles | the `StateCard` "This picture can't be shown here", "The browser can't draw \<mime> pictures, and it has no zoom tiles."; nothing loads |
| A phone photo its EXIF orientation turns (`meta.orientation` above 1) | upright, as everywhere in Spiffa: the server always makes its zoom tiles, whatever its size, and they, its thumbnail, its size (`meta.pixels`), its notes' spots, the readout's pixels and Screenshots are of the picture turned as its EXIF says. While the tiles are made, its thumbnail; **Load original** is never offered, as browsers turn a picture drawn whole by its type (a JPEG, not a WebP) |
| The picture file is missing | section 21's `StateCard` "This file was \<reason>" |
| The version's files were purged | the `StateCard` "This version's files were removed"; its threads stay |

Remotely the original never loads.

### Readout

A `Card` in the right column (under the canvas on the phone) while Read colour is on, for the point under the pointer or the last one tapped:

- "x 1203 · y 880" in Geist Mono (`font-mono text-code`);
- a 24 px `rounded-md` swatch of the colour;
- "R 82 · G 99 · B 57 · A 255" and "#526339";
- a 16-bit picture shows 0–65535 values and a muted `Chip` "16-bit"; a grey picture (1 channel) shows "Grey 77" with a muted `Chip` "Grey", and with alpha (2 channels) "Grey 77 · A 255"; a palette picture reads as RGB or RGBA (sharp expands the palette);
- while the exact value is read, a `Spinner` "Reading the exact value"; a value still not ready after 2 minutes, a muted "Couldn't read the value yet" with **Retry**.

### Compare

- With more than one panel, each has a header: a label `Chip` A–D and a source `Select` (this asset's versions; the linked assets' versions, `made_from` first, as "Concept · concept-char-06 v1"; this version's other pictures). A candidate panel of the version on screen has section 18's **Pick**, from 640 px on its source Select's row (the Select gives way). After a pick, the side panel's Pick (section 13) shows it chosen.
- **Side by side**: the panels next to each other on one shared view.
- **Wipe**: section 18's divider (2 px `var(--accent)`, a 24 px round handle, ← and →).
- **A/B flip**: Space or the button, with an accent `Chip` "A" or "B".
- **Onion skin**: B over A at the slider's opacity.
- **Difference**: B over A in difference blending.
- A panel B of another size is drawn at A's width from the top left, with a muted line "B is 848 × 1264, shown at A's width (683 px)".
- **Tile 3 × 3**: nine copies of the picture, with a muted `Chip` "Tiled 3 × 3"; pins show on the centre copy.

### Notes

- Pins are section 18's (24 px numbered circles; resolved, outdated, moved and selected; Screenshot pins "4.1"), each at its point of the picture. A rectangle note draws its outline in `var(--accent)`.
- In Pin mode (or N) a click opens the composer in the right column (the bottom `Drawer` where there is none) titled "New note at 1203, 880", with section 18's tools (Arrow, Rectangle, Ellipse, Text, Freehand), which draw on the picture: the marks stay on it through zoom and pan. A rectangle drawn with no pin makes a rectangle note, "New note on 1100, 800 – 1300, 960".
- **Screenshot**: section 18's overlay. Its picture is the server's exact pixels of the view, at least 1400 px wide: each panel's, composed by the compare mode, with the channel applied. While the server cuts it, "Preparing the picture" with a `Spinner`.

### Conversation for picture threads

A picture thread in Conversation (section 7) shows, under its location line:

- the crop around its spot, at most 320 px wide, `rounded-2xl`, the pin or rectangle drawn over it;
- the anchor in words, as the server gives them ("concept_front.png at 1203,880");
- section 18's `Outdated` warning `Chip`;
- **Go to note**: the file, the view and the channel go back to the note's.

## 30. Text viewer

A text asset's **Review** tab (`views/Text.jsx`), and any asset's text file opened with `?file=<role>:<name>` (with section 29's link back). Markdown is drawn rendered; anything else as plain text. Sections 1 to 3 hold.

### Above the text

- A muted line saying where the text came from: for a text from git, "From git · main · 3f2a9c1 · docs/plans/x.md". When the file has left the branch, a warning `Alert` in its place: "No longer on main at docs/plans/x.md" / "Spiffa keeps the versions it saw."
- A File `Select` when the version has more than one text file.
- The **Notes** `ToggleButton`.

### The text

- One column at most 72 ch wide.
- Headings in HeroUI's type scale; code blocks in Geist Mono 13 px (`font-mono text-code`) on `bg-surface-secondary rounded-2xl`, with no highlighting; tables styled as a HeroUI `Table`.
- Raw HTML shows as text, and its passages take notes like any text. An image shows as a muted "[image: alt]" and is never fetched.
- Links: an external one opens in a new tab with `rel="noreferrer"`; a relative one is plain text with its path in a `Tooltip`.
- Plain text: Geist Mono, `whitespace-pre-wrap`.
- Over 2 MB: the `StateCard` "Too large to show here" with **Download**.

### Passages

- Selecting text inside it shows a small floating primary **Comment** `Button` (sm) under the selection's end; on the phone it sits in a bar fixed to the bottom edge, above the browser's own menu.
- **Comment**, or N, opens the composer (the right column; on the phone the bottom `Drawer`) with the passage as a muted blockquote (3 lines, then "…"). N with nothing selected shows a `toast` "Select a passage to comment on it". A passage longer than 2,000 characters (the server's limit for a passage's quote) opens no composer and shows a `toast` "Select a shorter passage: a note's passage holds up to 2,000 characters".
- Text has no Screenshot and no drawn shapes: a passage is its note's spot.
- Open notes are highlighted (`::highlight(spiffa-note)`, `var(--accent)` at 20 %, the selected one at 35 %), with a numbered 20 px marker at the right edge of the passage's first line. Resolved notes show only while **Notes** is on. A moved note shows as an open one, its marker with section 18's dashed ring. Outdated notes show only in Conversation, and a muted line under the text, "2 notes no longer match this version", links there.

### Conversation for text threads

The passage as a muted blockquote, then the words. A moved note adds a default `Chip` "Moved" and "Was: “…”"; an outdated one the warning `Chip` "Outdated" and its old passage.

### Compare

Section 9's Compare popover (`?vs=`) shows, in place of two columns of text:

- a summary line: "4 blocks changed · 120 words added · 35 removed";
- each changed block side by side, the other version on the left (on the phone one above the other, the other version first);
- added words highlighted (`::highlight(spiffa-ins)`, `var(--success)` at 25 %), removed words too (`::highlight(spiffa-del)`, `var(--danger)` at 25 %, struck through); a block added or removed whole is in those colours;
- a run of more than 3 unchanged blocks collapsed into a ghost `Button` "Show 12 unchanged blocks";
- a block whose word comparison ran out of time shows whole as removed and added.

## 31. Markdown rendered in a code review

- In Files changed (section 5), a `.md` or `.markdown` file's card header has a ghost **View rendered** / **View diff** toggle.
- Rendered shows section 30's Compare of the file's two sides, with passage notes on the new side. A deleted file shows its old side rendered, with no notes.
- The address keeps it: `?rendered=<path>`.

## 32. Adding files

- **Drop**: dragging files over the Assets list or an asset page shows an overlay, `rounded-3xl` with a 2 px dashed `border-accent` on a backdrop of `bg-background/85` with `backdrop-blur-sm`, so the list or the page under it never shows through the words, and at its centre a `bg-overlay` box (`rounded-2xl`, `shadow-overlay`) reading, in `text-foreground`, "Drop to add a new asset" or "Drop to publish v4". Theme tokens only, so it reads the same in both themes. Code and git text assets show no overlay.
- **Add files**: a tertiary `Button` in the Assets header and in the asset page's Files panel opens the file picker (on the phone the camera and files), for where dropping is not possible.
- **The dialog**, a `Modal`:
  - from the Assets list: **Name** (`TextField`, from the first file's name), **Kind** (`Select`, guessed from the files), **Slug** (`TextField`, from the name, checked live against the slug pattern), **Project** (`Select` of the listed assets' projects by their folder name, `folderOf`, the newest asset's first; required, so that project's agents see the owner's notes), each file as a row with its role `Select` and its size, **Note** (`TextArea`) and **Create**;
  - on an asset page: the files with their roles, **Keep the other files of v3** (`Switch`, on), **Note** and **Publish v4**.
- Uploading: a `ProgressBar` per file.
- Each file's row uploads as section 35 says; a file over `uploadMax` is refused in its row with section 35's words.

## 33. Video viewer

A video's **Review** tab (`views/Video.jsx`) is the video viewer: Spiffa plays the version's video from its playable copy (one H.264 proxy for every listener) and steps it frame by frame. Frames count from 0 on the review timeline, the proxy's constant rate; a time is its frame's start, "00:05.000" (`[h:]mm:ss.mmm`). Sections 1 to 3 hold, and section 18 wherever this section says nothing else.

### Place

- The video asset's **Review** tab, and any asset's video file opened with `?file=<role>:<name>`, with section 29's muted link back on other kinds.
- The frame area is `bg-surface-secondary rounded-3xl`, the video letterboxed in it: section 18's viewer block (Place) less the transport row and the 88 px timeline, at least 280 px high; on the phone (below 768 px) the full width and at most 60 dvh. Under it come the transport row and the timeline.
- Section 18's right column (360 px, from 1280 px) holds Stats, the selected thread and the composer; below 1280 px they open in the bottom `Drawer`.

### Transport

The viewer's `Toolbar` (section 18's) under the frame: one row where its controls fit, else wrapping as section 29's does, times in `font-mono tabular-nums`. Left to right:

- **File**: a `Select` of the version's video files (a 9:16 and a 16:9 cut), leading the row when there is more than one;
- **Play**/**Pause**, then **Step back** and **Step forward** icon `Button`s;
- the time "00:05.000" with "f 120" muted, then "/ 00:30.000";
- while J or L run at a speed other than 1×, a speed `Chip` ("2×", "−1×");
- **In** and **Out**, with the range "00:05.000–00:07.458" once one is set, and **Loop**, a `ToggleButton`;
- at the right: **Guides**, a `Dropdown` of checkboxes (Title safe, Action safe, 9:16 crop, and an item per name in the file's `meta.uiZones`; a file with none has one disabled item "UI zones" with the `Tooltip` "This video names no UI zones"); **Compare**, section 18's `CompareControl`, shown with `?vs=` (Side by side, Wipe, A/B flip, Difference); **Pin**, a `ToggleButton` (N); **Notes**, a `ToggleButton`; **Screenshot** (secondary).

Below 640 px, Guides, Compare and Notes move into a **More** `Dropdown` at the row's end.

The address keeps them: `file`, `f`, `in`, `out`, `loop`, `cmp`, `wipe` and `g`; `docs/automation.md` lists them.

### Keys

Through section 18's key module (`viewer/viewer-keys.js`) and its focus rules:

| Key | Does | Where |
| --- | --- | --- |
| Space, K | play or pause | in the A/B flip compare mode Space flips, as in every viewer |
| L | play; L again goes 2×, then 4× | |
| J | step back one frame per frame-time; J again doubles that | |
| ←, → | one frame back and on | only while the frame area has focus |
| Shift+←, Shift+→ | 10 frames back and on | only while the frame area has focus |
| Home, End | the first and the last frame | |
| I, O | set In and Out | |
| Shift+X | clear In and Out | |
| Shift+L | loop on or off | |
| N | drop a pin (Pin, below) | |
| Esc | put the tool away | |

Digits do nothing here. Keys are ignored where section 18 says no viewer key acts.

### Touch

The same viewer on the phone and the tablet:

- Outside Pin mode, a tap on the frame plays or pauses, and a vertical swipe scrolls the page (`touch-action: pan-y` on the frame).
- In Pin mode (the **Pin** button), a tap is a point and a one-finger drag a rectangle, as a click and a drag are with a mouse; the frame takes every touch (`touch-action: none`), and a playing video pauses first.
- On the filmstrip and the waveform, a tap seeks and a one-finger drag scrubs as a mouse's does (Timeline, below): the picture follows the finger, the nearest tile shows 160 px wide above it with its time, and lifting the finger shows the exact frame.
- The frame is always fitted: no two-finger zoom on it, and the browser's own pinch-zoom stays available outside Pin mode.
- Stepping is by the step buttons, touch targets of at least 44 px; no swipe steps.

### Timeline

- A 48 px filmstrip of the server's 64 tiles, the playhead a 2 px `var(--accent)` line. Hovering shows the nearest tile 160 px wide with its time.
- **Scrubbing**: a press on the filmstrip or the waveform seeks there, and a drag scrubs. While the pointer is down the picture follows it the whole time: the frame under the pointer is shown as soon as it decodes, one decode at a time with only the newest frame waiting for it, those passed over meanwhile dropped, so a fast drag never falls behind; the playhead, the time and the frame number follow every move. Releasing shows the exact frame let go. In a comparison both panels follow, each at its own frame of the moment under the pointer, painted together. A video playing when the press comes pauses while it lasts and plays on from where it is let go (J's backward run likewise); the address is written on release.
- The In–Out range is shaded `bg-accent/15`.
- Thread markers: a numbered 20 px circle at the note's first frame, with a 4 px bar to its last. Open `bg-accent text-accent-foreground`, resolved `bg-default text-muted`, outdated with a `border-warning` ring, moved with a dashed `border-accent` ring (section 18's pins).
- Under the filmstrip, a 40 px waveform of the sound track from its peaks, in `text-muted`, or the muted line "No sound track".

### States

| State | What shows |
| --- | --- |
| The playable copy queued or running | the `StateCard` "Making a playable copy" with a `Spinner` and **Download original (812.4 MB)**; the video loads by itself once the copy is made |
| The playable copy failed | the `StateCard` "Couldn't make a playable copy" with ffmpeg's reason in muted text and **Download original** |
| The file has no video stream | the `StateCard` "This file has no video" |
| A variable frame rate source | the muted line "Variable frame rate: shown at 29.97 fps, frames renumbered" |
| An HDR source | a muted `Chip` "HDR shown as SDR" |
| A browser that cannot decode frames itself | a muted `Chip` "Frames by seeking", with the `Tooltip` "This browser can't decode frames itself; steps seek the video" |
| The video file is missing | section 21's `StateCard` "This file was \<reason>" |
| The version's files were purged | the `StateCard` "This version's files were removed"; its threads stay |

The original never loads to be shown: it is only downloaded.

### Compare

With `?vs=`, both videos on one transport (`cmp`: `off`, `wipe`, `flip`, `diff`):

- **Side by side**: the panels labelled with a `Chip` "A · v3" and "B · v4"; on the phone one above the other.
- **Wipe**: section 18's `WipeDivider`.
- **A/B flip**: Space or the `FlipChip`, which shows A or B.
- **Difference**: only while paused, |A − B| × 4 in grey, captioned "Difference ×4"; while playing it is disabled, with the `Tooltip` "Pause to see the difference".
- Videos of different frame rates are compared by time, each panel showing its own frame number.

### Guides

Drawn over the frame in an SVG:

- **Title safe** (the inner 80 %): a 1 px dashed `var(--accent)` line; **Action safe** (the inner 90 %): a solid one.
- **9:16 crop**: a centred box, the area outside it `fill: var(--background)` at 60 % opacity.
- **A UI zone**: the area outside its clear box shaded `var(--warning)` at 20 %, its name in a small `Chip`. On a 16:9 frame the zone sits inside the 9:16 crop.

### Notes

- In Pin mode (or N) a click is a point and a drag a rectangle; a playing video pauses first.
- The composer opens in the right column (or the `Drawer`) titled "New note on 00:05.000 · frame 120", or, while In–Out is set, "New note on 00:05.000–00:07.458", the note then covering the range; section 18's tools (Arrow, Rectangle, Ellipse, Text, Freehand) draw on the frame.
- Pins and marks show only while the frame shown is inside the note's range.
- **Screenshot**: section 18's overlay, unchanged in look. Its picture is the frame shown, or both panels in a comparison, at least 1400 px on its long side.

### Conversation for video threads

A video thread in Conversation (section 7) shows, under its location line:

- the frame's picture (the server's `video-frame` of its first frame), at most 320 px wide, `rounded-2xl`, with the note's pin, rectangle and marks drawn over it;
- the words;
- an `Outdated` or `Moved` `Chip`;
- **Play this range**, which opens Review at the range with the loop on.

### Attached clips

A video or sound attached to a comment plays in it: a `<video>` or `<audio>` element, `controls preload="none"`, at most 320 px, with its name and size. A clip this browser cannot play shows instead its name, its size, the muted line "This browser can't play this clip" and a **Download** `Button`, with no spinner.

### Thumbnails

The Assets table's Asset cell shows a video's thumbnail (section 18, Thumbnails). Audio keeps its kind icon.

## 34. Audio viewer

An audio's **Review** tab (`views/Audio.jsx`) is the audio viewer: a sound drawn as its waveform and spectrogram from the server's peaks and tiles, and played. Sections 1 to 3 hold, and section 18 wherever this section says nothing else.

### Place

- The audio asset's **Review** tab, and any asset's audio file opened with `?file=<role>:<name>`, with section 29's muted link back on other kinds.
- On top, the **Listening room** (below), when the version has `mix:*` files, or two or more candidate audio files (`audio`, `variant:*`, `reference`), or a comparison is on.
- Then the view: a time ruler, a 96 px waveform (72 px on the phone) and a 192 px spectrogram (128 px on the phone) with a Hz axis at its left (50, 100, 200, 500, 1k, 2k, 5k, 10k). While zoomed, a 24 px minimap shows.
- Then the transport row.
- Section 18's right column holds the Loudness card, the selected thread and the composer; below 1280 px they open in the bottom `Drawer`.

### Transport

The viewer's `Toolbar` (section 18's): one row where its controls fit, else wrapping as section 29's does, times in `font-mono tabular-nums`. Left to right:

- **Play**/**Pause** (Space);
- **−1 s** and **+1 s**;
- the time "00:12.345 / 03:02.000";
- **In** and **Out**, and **Loop**, a `ToggleButton`;
- **Zoom −** and **Zoom +** (also the wheel and a pinch);
- **Level match**, a `Switch`, on by default, its label "Level-matched", or "Raw levels" when off;
- **Spectrogram**, a `ToggleButton` (S); **Pin**, a `ToggleButton` (N); **Notes**, a `ToggleButton`; **Screenshot** (secondary).

The address keeps them: `file`, `t`, `in`, `out`, `loop`, `zoom`, `spec`, `cell` and `raw`; `docs/automation.md` lists them.

Outside Pin mode a click on the waveform moves the playhead there, and a drag moves it the whole time, the time following: a sound playing when the drag begins pauses while it lasts and plays on from where it is let go, and the address's `t` is written on release.

### Keys

Through section 18's key module (`viewer/viewer-keys.js`) and its focus rules:

| Key | Does | Where |
| --- | --- | --- |
| Space | play or pause | |
| ←, → | 1 s back and on | only while the view has focus |
| Shift+←, Shift+→ | 10 s back and on | only while the view has focus |
| I, O | set In and Out | |
| Shift+X | clear In and Out | |
| Shift+L | loop on or off | |
| S | the spectrogram on or off | |
| N | a note at the playhead, or on the In–Out range (Notes, below) | |
| 1–9 | that mix of the listening room | while it shows |
| ↑, ↓ | the previous and the next situation | while the listening room shows, only while the view has focus |
| X | the last two cells, in turn | while the listening room shows |

Digits choose a mix here (in 3D they are bookmarks). Keys are ignored where section 18 says no viewer key acts.

### Listening room

- A table whose column headers are the mixes ("today", "a", "b"; in a comparison "A · v3", "B · v4"; in a room of candidates their file names, "A"–"D" and "Reference") and whose row headers are the situations (in a room of candidates one row, "Candidates").
- Each cell is a button showing the gain applied, muted ("−3.2 dB"). The playing cell is `bg-accent text-accent-foreground`. A cell still decoding shows a `Spinner` while the current one goes on playing. An empty cell is a muted "—".
- A click on a cell gives the focus back to the view, so the keys go on working.
- A cell shorter than the playhead says nothing while the playhead runs on, so switching back carries on from there. A play stops at the end of the longest cell heard since the playhead last started from 0, however many shorter cells were picked in a row, and **Play** from that end starts again from 0.
- On the phone the table scrolls sideways in a `ScrollShadow`.

### Loudness card

- A `dl`: Integrated "−14.2 LUFS (−1.2 since v3)", Loudness range "6.1 LU", True peak "−1.0 dBTP", Duration, and "48 kHz · stereo · FLAC". A value that did not change is muted, and no colour judges a change.
- Under it, muted: "Measured by ffmpeg (EBU R128)".
- A file with no measurable loudness shows "—".

### States

| State | What shows |
| --- | --- |
| Peaks being made | a skeleton waveform and "Measuring the sound" |
| A file ffmpeg cannot read | the `StateCard` "Couldn't read this sound" with ffmpeg's reason in muted text and **Download** |
| A sound the browser cannot fetch or decode when it is played | a danger toast "Couldn't play \<name>" with the reason ("Unable to decode audio data.", "The server answered 404 Not Found."); its cell's `Spinner` clears, the sound before plays on and its cell is the playing one again |
| A spectrogram tile not made yet | a `bg-surface-secondary` block in its place |
| A large file, remotely | it plays from its copy, with the light-copy `Chip` "Light copy · FLAC 48 kHz" and **Load original (52.1 MB)** (section 18, Light copy) |
| The audio file is missing | section 21's `StateCard` "This file was \<reason>" |
| The version's files were purged | the `StateCard` "This version's files were removed"; its threads stay |

### Notes

- A drag on the waveform is a time range; a drag on the spectrogram a time range and a band; a click a moment; N a moment at the playhead, or the In–Out range while it is set.
- Notes on the waveform are regions shaded `bg-accent/12`, their number at the top left. A band note is a rectangle on the spectrogram.
- The composer is titled "New note on 00:12.000–00:14.500, 200–800 Hz".
- **Screenshot**: section 18's overlay, unchanged in look. Its picture is the view, the waveform and the spectrogram, at least 1400 px wide.

### Conversation for sound threads

A sound thread in Conversation (section 7) shows, under its location line, the picture of its range (the server's `audio-shot`: the waveform and spectrogram, the band outlined), the words, and ▶ **Play 2.5 s**, which plays the range of its file there.

Attached sounds play in comments as attached clips do (section 33).

## 35. Uploads

The owner's files go to Spiffa in resumable pieces, so a large file sent remotely survives a dropped connection, a locked screen and a reload. This covers Attach's chips (section 18, Attach) and the rows of the Add files dialog (section 32). Sizes are in the page's `bytes`; screenshots of every state below are taken in dark and light.

### Attach's chips

- **Uploading:** the chip shows a `ProgressBar` with "Uploading 62 MB of 340 MB".
- **Connection lost:** the bar stays, and a muted line reads "Waiting for the connection · 62 MB of 340 MB".
- **Failure:** danger text "Couldn't upload big.mov" with a tertiary **Try again**, which resumes from the last byte Spiffa has; so too when the retries are used up at a remote address that stays (url and direct mode).
- **Not stored:** when every byte arrived but Spiffa couldn't store the file, danger text "Spiffa didn't store big.mov" with **Try again**, which uploads the file afresh.
- **Pair again:** after a 401, or when the retries are used up on a quick tunnel, whose address may have moved, danger text "Couldn't reach Spiffa" and a muted line "Pair this device again from Spiffa on the local machine, then pick the file again", with **Try again** (it resumes if the address still answers). The file is not attached.
- **Removing a chip:** the chip's remove cancels the upload and deletes it on the server.
- **Send:** disabled while a chip uploads, with a `Tooltip` "Wait for the uploads to finish". A failed chip does not hold Send back, and is not sent.
- **Too large:** over the server's `uploadMax`, a danger `toast` "big.mov is 5.2 GB; Spiffa takes files up to 4.0 GB", and nothing is sent.
- **After a reload:** finished attachments come back from the server draft; an unfinished one is gone. Picking the same file again continues, with a muted line "Continuing from 62 MB".
- **Phone:** at 390 px the chip wraps under the composer text, and the bar takes the chip's full width.

### Add files rows

Section 32's dialog has a row per file, not chips. Each row follows the same rules:

- the row's `ProgressBar` and its lines sit under the file's name and size;
- **Try again** is in the row;
- **Create** and **Publish v4** are disabled while a row uploads, with the same `Tooltip`;
- a file over `uploadMax` is refused in its row with the toast's words.

## 36. The desktop app

The desktop app (`app/`, Windows and macOS) is a thin client of the Spiffa server on the same machine, native or in WSL.

### Window

- The window is the page itself, with no UI of its own.
- **Closing the window** hides it to the tray (the menu bar on macOS).
- **Dock (macOS):** the app's icon is in the Dock while the window shows, and not while it is hidden. Opening the app again, as from the Finder, shows the window. The app keeps the system's default app menu, so its Edit shortcuts work.

### Fallback page

The bundled page (`app/ui/index.html`), shown until Spiffa answers, is drawn from `app/ui-src/Page.jsx` with the review page's own components, theme and fonts, so it is the page's look, by the system's light or dark. Centred in the window, `max-w-xl`: Spiffa's logo (122 × 37 px, by theme), and under it a `StateCard` with the state's title as h1. Its lines are Paragraph `sm` muted, `max-w-md` and centred; the small print is `xs`; what to enter or open is Typography.Code. A button is a Button `sm` in a form that sends the window beside the page (`docs/desktop-app-build.md`).

The state is the URL's fragment, and what the app says in it comes after a `?` there, as text, with what is between backquotes as Code. *Windows only* shows with `?os=windows` in the query, *with the command* with `cli=1`, which an app that carries the `spiffa` command adds.

| Fragment | Icon | Copy |
| --- | --- | --- |
| `#starting` | Spinner | "Starting Spiffa"; "Your reviews show here as soon as it answers." |
| `#setting-up` | Spinner | "Setting up Spiffa"; "The first time, it downloads about 135 MB for thumbnails and previews."; small: *doing*, the last line of `spiffa install` |
| `#not-set-up`, with the command | PlugConnection | "Spiffa isn't set up"; "This app has all it needs. Setting it up adds the `spiffa` command, connects the agents you have and starts Spiffa."; button "Set up Spiffa"; small (Windows only), *the WSL warning*: "Already use Spiffa in WSL? Don't press this: run `spiffa install` in WSL, and this app opens that Spiffa. This button sets up a second Spiffa on Windows, with reviews of its own." |
| `#not-set-up`, without | PlugConnection | "Spiffa isn't set up"; "[Install Spiffa], then run `spiffa install` in a terminal."; small (Windows only) "If Spiffa runs in WSL, run `spiffa install` in a WSL terminal." The link goes to Spiffa's website, in the browser |
| `#stopped` | CirclePause | "Spiffa is stopped"; "It was stopped with `spiffa stop`, or WSL stopped (by `wsl --shutdown`, or when idle). Press Start to start it again.", the part on WSL on Windows only; button "Start" with CirclePlay |
| `#failed` | CircleExclamation, danger | "Spiffa did not start"; *why*, a sentence; *do*, what to do about it; button "Try again"; with *setup* and the command, a secondary button "Set up Spiffa on Windows" and *the WSL warning* under it; small, mono: *said*, the error itself |
| `#set-up-failed` | CircleExclamation, danger | "Spiffa could not be set up"; the same, and "Try again" sets it up again |
| `#down` | CircleExclamation, danger | "Spiffa isn't answering"; "It was started, but did not answer in time. This window keeps trying every 30 seconds."; button "Try again"; small "In a terminal, `spiffa doctor` says what is wrong."; small (Windows only) "If Spiffa runs in WSL, run it in a WSL terminal." |

- A launch of the app, opening its window, a link, **Start** and **Try again** start Spiffa, also one that was stopped, and a WSL that is. What is asked for while Spiffa starts is done once that start has ended, whichever way. The app's own tries, while it runs in the tray, leave a stopped Spiffa so, and never start WSL.
- *why*, *do* and *said* come from `spiffa start --app` (`docs/commands.md`). A port in use names `SPIFFA_PORT` and the `spiffa.env` to write it into.
- A download goes into the user's Downloads folder; on macOS the Finder shows it once it is there.

### Tray

- **Icon (Windows):** the app icon. With a count, a filled badge circle sits in the lower right, holding 1–9 or "9+". When Spiffa is down, or its count can't be read, the icon is a grey version.
- **Icon (macOS):** in the menu bar, the app icon's silhouette as a template image, 18 pt high, so the system draws it in the menu bar's colour. The count is the text beside it, 1–9 or "9+", and none when nothing waits. When Spiffa is down, or its count can't be read, the silhouette is at 40 % and has no text.
- **Tooltip:** the projects where something waits, with their counts, "Spiffa: demo 2 · tools 1", else "Spiffa: nothing waits"; "Spiffa · not running" or "Spiffa · can't read what's waiting". The badge's count is their sum.
- **Menu:** left click opens the menu: **Open Spiffa**, **Pair a device**, separator, **Quit**. On macOS, **Open at Login** and a separator come before **Quit**: checked while the app opens at login, which it turns on at its first start and the item turns off and on. Turned off in System Settings, it shows unchecked, and opens System Settings. **Install the spiffa Command…** comes after it: it links the command the app carries into `/usr/local/bin`, for which macOS may ask for the password, as the first start of each version does. Opened at login, the app starts in the menu bar, with no window.
- **Pair a device:** opens the window on section 15's pairing card, with a fresh link and QR already made. While Spiffa is down, the window shows the fallback page and opens the pairing card once Spiffa answers.

### Deep links

- `spiffa://p/<handle>/a/…` and `spiffa://a/…` links open in the window, at once while Spiffa is up, else once it answers.
- Any other link only brings the window forward.

## 37. Categories

An asset's category groups and filters the asset list (section 10). A category is a path of lowercase segments joined by `/`, such as `environment/trees`; a part has none of its own and shows its root's, the asset named by its slug's first segment.

- **Groups**: in each tab of the asset list, while any listed row has a `category`, the rows form groups, one per category path, sorted, "No category" last. Each group is a `Disclosure`, open at first, whose trigger reads the path with ` / ` between its segments ("environment / trees") and a `Count` of its rows; its panel is the tab's table (its header included) of its rows, with parts under their asset (section 10, Parts). A part is grouped by its root's category.
- **Filter**: beside the search, a `Select` (`aria-label` "Category", sm, 200 px; full width under 640 px) of "All categories", then every category of the lists (the archived assets' too, so the options stay the same whatever the status of section 38) and each path above one, indented a level per segment (`environment`, then `environment/props` and `environment/trees` under it). The choice is `?category=` (`replaceState`). It keeps a category and those under it (`environment` keeps `environment/trees`) in every tab, Waiting for you included, and the tabs' counts count what it keeps.
- **A category no row has any longer** stays chosen, and the tab shows the empty `StateCard` "No assets in \<path>" ("Try another category.") in place of the table.
- **No categories**: with no category on any row, neither the groups nor the `Select` show, and the list is as section 10 draws it.
- **Live** (section 11): a reload keeps which groups are open or closed (the page's state, not the address).

## 38. Status filter

The asset list's status filter (section 10), beside the category filter of section 37 and drawn as it is. The status of a row is the one its Status chip shows: its latest version's, the newest that is neither a draft nor withdrawn (the server's `status`), In review until a verdict, then Approved, Changes requested or Declined as the latest verdict says. A listed row is never Superseded, since its latest version is the newest.

- **Select**: `aria-label` "Status", sm, 200 px, full width under 640 px, always shown. Its options: "All statuses" (the default), "In review" (no verdict yet), "Approved", "Changes requested", "Declined", each worded as the chip, then "Archived". The choice is `?status=` (`in_review`, `approved`, `changes_requested`, `declined`, `archived`; `replaceState`, none for All statuses); any other value in the address is All statuses.
- **Matching**: a verdict option keeps exactly the rows whose chip says it, so a row's chip never disagrees with the filter. It works in every tab, Waiting for you included, together with the category and the search, and the tabs' counts count what it keeps. The page filters the lists it reads, as it does for categories.
- **Drafts**: drafts never count. An asset with only drafts, or with no version yet, shows "No version yet" and no chip, so it is listed under All statuses only, and no status option keeps it.
- **Archived**: the one way to the archived assets; the list has no other Archived control. It lists them (section 10, Archived: name, place, "Archived \<time>", **Bring back**) in place of the tables in All and the kind tabs, with the category and the search applied, the counts counting them, and Waiting for you empty with 0, since nothing on an archived asset waits for the owner. A Bring back takes the asset out of this list and back to the others.
- **Empty**: a status no row has shows the `StateCard` "No assets with status \<status>" ("Try another status."); with a category too, "No assets in \<path> with status \<status>" ("Try another category or status."); a search's own empty state comes first.
- **Phone** (390 px): the search, the category filter and the status filter each take the whole width, one under another.

## 39. Projects and the switcher

Every asset agents publish is in a project, a repository Spiffa knows by its handle (`api.Project`). The page shows one project at a time; `project.js` keeps which.

- **The current project** is the handle of the address, `/p/<handle>/…` (`currentHandle()`; null on `/projects`, `/requests`, `/devices`, `/pair` and `/p/-/…`). Every screen shown in a project remembers its handle as the project used last on this device (`rememberHandle`, `localStorage` key `spiffa:project`; `lastHandle()`).
- **`/`** opens the project used last on this device, in place (`replaceState`), while `GET /api/projects?listed=1` still lists it; else, with none remembered or the list failing, the project list `/projects`.
- **The API in a project**: `api()` and `postOnce` add `project=<handle>` to an `/api/` address that names no project (`inProject`), so lists and lookups are the project's (the server takes a handle where it takes a project). Blobs (`/api/blobs/…`), the same in every project, and events (`/api/events`, followed on every project) are left alone, as is an address that names its project. `assetUrl(slug, n)` makes `/p/<handle>/a/<slug>[/v/<n>]` in a project, `/p/-/a/<slug>[/v/<n>]` outside one.
- **Live** (section 11): a screen in a project drops the events on another project's assets (an event's `handle`, `ofThisProject`); events on no asset, such as a request's, and every event outside a project still come. On a decided request a screen in a project reads its project again (`followHandle`, `GET /api/projects/view`): settings the owner allowed may have given it a new handle, which its assets' events name from then on, so the screen moves to the same address under the new handle, in place of the old one.
- **Switcher** (`ProjectSwitcher.jsx`), in the header after "Spiffa", in a project only: a HeroUI `Dropdown` whose trigger, a ghost sm `Button` named "Project \<name>", reads the current project's name (the name its settings give, else its handle; truncated, at most 192 px, 288 px from 640 px) with a `ChevronDown`. Its menu lists every other listed project (`GET /api/projects?listed=1`, read as the header comes and again each time the menu opens), the one changed last first, each its name and a soft sm `Chip` with its threads awaiting the owner (`awaitingOwner`; accent above 0), then "All projects". Choosing a project is one tap: it goes to `/p/<handle>/` (`navigate`, no reload) and remembers the handle; All projects goes to `/projects`. It shows, and its menu opens, remotely and at 390 px too: `GET /api/projects` answers on the remote listener.

## 40. The project list

`/projects` (`Projects.jsx`, under `Chrome`, in the asset list's column and title style, section 10):

- **Head**: "Projects" and the muted line "Each repository whose agents publish here, the one changed last first."
- **Rows** (`GET /api/projects?listed=1`: the projects with an asset that is not archived, a pending request or approved settings), one `<ul>` with separators, each: the project's name as a 14 px medium `Link` to `/p/<handle>/`; under it, muted 12 px, its handle when the name differs, and "Changed <relativeTime(changed)>" ("No assets yet" for none); at the right (under the text below 640 px) a soft sm `Chip` "n waiting for you" (accent above 0) and, with pending requests, a 12 px `Link` "1 request" or "n requests" to its Requests view.
- **No project**, the last row, while assets in no project that are not archived exist (`GET /api/assets?noProject=1`), such as the owner's uploads and what was published with no folder, which no project lists: "No project" as a `Link` to `/assets`, under it "1 asset" or "n assets", and the `Chip` "n waiting for you" (`GET /api/assets?noProject=1&waiting=1`). `/assets` is the asset list (section 10) of those assets alone: its title "No project", the line "Assets in no project, such as your uploads and what was published with no folder, the newest version first.", its Requests link to `/requests`, and no Settings; each asset opens at `/p/-/a/<slug>`, the one in no project even when a project's asset has the slug. Not on `?slug=`.
- **`?slug=`**, where the server sends an old `/a/<slug>` that several projects have: the title reads "\<slug> is in several projects", the line "Choose the project whose asset you meant.", and the rows are only the projects that have the slug or an alias of it (`GET /api/projects?listed=1&slug=`), each linking to `/p/<handle>/a/<slug>`, then, when an asset in no project has the slug too (`GET /api/assets/<slug>?project=-`), "No project" linking to `/p/-/a/<slug>`, with the asset's name under it (a `?slug=` that is no slug asks nothing).
- **States**: two skeleton rows while loading; with no project and no No project row, the `StateCard` "No projects yet" ("Run spiffa open in a repository, or tell your agent “let's review this in Spiffa”."), or "No project has \<slug>"; a failure is the danger `StateCard` "Couldn't load the projects" with **Try again**.
- **Live** (section 11): every event reloads the rows, events within 150 ms of each other once.

## 41. A project's settings

`/p/<handle>/settings` (`ProjectSettings.jsx`, under `Chrome`, in the list column), what the project's approved `spiffa.json` gives it, read from `GET /api/projects` (the project of the handle, `api.Project`):

- **Head**: "Settings" and the muted line "What the spiffa.json you approved gives this project."
- **Settings error** (`settingsError`: why the spiffa.json at the main checkout's HEAD cannot be used): a danger `Alert` "The spiffa.json at HEAD can't be used" with the error; the approved settings stay in force below it.
- **Pending request** (`settingsRequest`): an accent `Alert` "A change of these settings waits for you" with a link "See the request" to `/p/<handle>/requests#r-<id8>`.
- **Parts**, each a `section` named by its muted 14 px `h2`:
  - **spiffa.json**: "Approved \<relative time> by \<name>" (muted 12 px), then the approved text in a mono block (`settings.file`); with none approved, "None approved: the project has the default settings."
  - **Folders agents may publish from**: the project's checkouts (`checkouts`, the main folder first) and the roots its settings give (`settings.roots`), each in mono.
  - **Scene styles** and **Profiles**: their names in mono, "None" for none.
  - **Guide**: the guide's text in a mono block, "None" for none.
- **States**: skeletons while loading; "No project \<handle>" when the list has none; a failure is the danger `StateCard` "Couldn't load the settings" with **Try again**.
