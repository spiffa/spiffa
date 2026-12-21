# Projects and spiffa.json

How a project tells Spiffa how to work with it, and how the owner allows each change: for agents, teammates and people
who set up a project with Spiffa. The overview of Spiffa is in the [README](../README.md).

A project tells Spiffa how to work with it in `spiffa.json` at the root of its repository, committed like any other
file. Agents and teammates change it in the repository; the owner allows each change in Spiffa, and nobody edits a
project's settings in Spiffa itself.

```json
{
  "name": "atlas",
  "assets": "art/assets.json",
  "useRules": [{ "match": "concept-*", "use": "reference" }],
  "roots": ["~/atlas-renders", "../atlas-tools/out"],
  "sceneStyles": { "town": "tools/spiffa/scene-style.json" },
  "profiles": {
    "atlas": { "title": "As in the game", "form": "folder", "path": "../atlas-render",
               "entry": "index.html", "build": ["npm", "run", "build"], "args": {} }
  },
  "guide": "tools/spiffa/GUIDE.md"
}
```

## The fields

Every field is optional; a project with no file has every default. A field Spiffa does not know, or a value it could not
use, is an error that names it.

- `name`: the project's handle in addresses, a lowercase letter, then up to 39 lowercase letters, digits and `-`.
  Default: the main checkout's folder name, lowercased. A handle another project has gets `-2`, `-3` and so on, and a
  project's old handle still leads to it.
- `assets`: where `assets.json` is in each checkout, a path inside it. Default: `assets.json`.
- `useRules`: `[{match, use}]`, the first rule whose glob (`char-*`) matches a new entry's name giving its use, `game`,
  `marketing`, `store` or `reference`. Default: none, so `game`.
- `roots`: folders the project's agents may publish files from, besides its checkouts. Default: none.
- `sceneStyles`: `{name: file}`, the project's scene styles ([*Scene styles*](scene-styles.md)), each a file Spiffa
  reads as one; a scene names its style when it is published, and one style is used for every scene that names none.
  Default: none, the built-in look.
- `profiles`: `{id: profile}`, render profiles with the fields of a registered one: `title`, `form` (`file` or
  `folder`), `path`, `entry`, `out`, `build` (the command, as a list), `args`, `timeoutSec` (1 to 1800), `names`, `ui`
  (an object, or a JSON file inside the profile's folder), `kinds` and `defaultFor`. Default: none.
- `guide`: a text file of what the project's agents must know. Default: none.

## Paths

A relative path is joined to the main checkout, `~/` is the user's home folder, and an absolute path stays as it is.

## What Spiffa reads

Spiffa reads `spiffa.json` as committed at the HEAD of the project's main checkout (`git show HEAD:spiffa.json`), never
an edit not committed, and Spiffa never writes it. The guide and each scene style are read as committed at the HEAD of
the repository each is in, which may be another repository. A named file in no repository, not committed at HEAD, or
over 1 MiB, and a scene style that is no scene style, are errors. Spiffa reads the file again when a call names the
project and the HEAD of its main checkout, or of a repository it read from, moved since the last read; it checks at most
once every 2 seconds, and callers at the same moment share one read. `spiffa project check` reads it at once.

## Approval

The file's text, the guide's and each scene style's are fingerprinted together (SHA-256). When the fingerprint is not
the approved one, Spiffa files one request, "\<handle>: settings changed" (kind `settings`, from Spiffa), with the
approved snapshot and the new one, and what the new one widens: each new root, and each profile that is new, whose
command changed or whose folder moved. A newer change replaces the pending request; the same change read again files
nothing. A HEAD back on the approved settings, or on settings denied before, withdraws the pending settings request,
which asks for settings HEAD no longer has (a `request.withdrawn` event); allowing it then is a 404.

- **Allow** makes the new snapshot the project's settings: its assets path, use rules, handle (from `name`), scene styles
  and render profiles ([*Render profiles*](profiles.md)) change at once. The snapshot is kept in Spiffa's database, so
  later edits of the files change nothing until they are allowed.
  When the approved settings changed since the request was filed, Allow is a 409 and the request stays pending, to deny.
- **Deny** keeps the approved settings, and that exact fingerprint is not asked about again; a further change is.
- **A deleted file** is a change like any other: allowed, the project goes back to the defaults.
- **A file that cannot be read** (bad JSON, an unknown field, a missing guide), or a main checkout that is gone, files
  nothing: the approved settings stay, and the project's `settingsError` says why, until a commit fixes it, in the
  main checkout or in any other repository the read reached, such as a guide's.
- **Approved settings Spiffa cannot use** (read under rules since tightened, or a `~/` root with no home folder) fail
  no call: the project is listed, its checkouts are read from, and its `settingsError` says why; a root Spiffa cannot
  resolve is left out of its folders, and a change of its `spiffa.json` files nothing while it cannot be compared.

## Publishing folders

An agent publishes files by path (a version's files, a comment's attachments, a text in git, a recorded build) only from
its project's allowed folders, in this order: the project's checkouts, its main checkout and its worktrees as `git
worktree list` gives them (a folder in no git repository has none, so it allows nothing of its own); the `roots` of its
approved `spiffa.json` (a root a pending request adds is not one yet); and `SPIFFA_ROOTS`, the machine's list, every
project's, empty by default. A file is judged by its name and, through its symlinks, by where it leads, so a link out of
these folders, or a `..` out of one, is refused. A folder with two names is one folder by both: one behind a link, such
as a home folder on another disk or a Mac's `/tmp`, and one named in another case where the disk takes that for the same. A call in no project has `SPIFFA_ROOTS` alone, and a profile's builds
are read from its project's folders and the profile's own folder. A folder on the network (on Windows a path such as
`\\server\share`, `\\wsl.localhost\…` too, or a device path such as `\\?\…`), that Spiffa does not know as a project's or
in one of these folders, is not opened when a request names it as its project: a 403 that says that the owner runs
`spiffa project add` on it once, in a terminal (an agent may not), or names it in `SPIFFA_ROOTS` in `spiffa.env` ([*Machine
settings*](operations.md#machine-settings)). A file there that a
call names is refused by its name too. So is a guide or a scene style that a `spiffa.json` names there, unless the
project is on that share itself, and a root there is opened only once the owner has allowed it. A file outside them is a 403: `<path> is outside the
allowed folders; this project publishes from its checkouts, the roots its spiffa.json gives (<roots, or none>) and
SPIFFA_ROOTS (<folders, or none>)`, followed by why an approved root is left out, if one is; in no project, `<path> is
outside the allowed folders; a call in no project publishes from SPIFFA_ROOTS (<folders, or none>)`.

## `spiffa project check [FOLDER]`

`spiffa project check [FOLDER]` reads the `spiffa.json` of the project of FOLDER (default: this checkout) at once and
prints one line: `<handle>: settings as allowed`, `<handle>: settings changed: request <id> waits for the owner`, or
`<handle>: spiffa.json: <error>`. It exits 0 for each; a folder of no project exits 1.

