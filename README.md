<h1>
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/img/logo-dark.svg">
    <img src="docs/img/logo-light.svg" alt="Spiffa" height="72">
  </picture>
</h1>

**Review what your AI agents make, right on the spot.**

Spiffa is a self-hosted review tool for the work your AI agents produce: 3D models, images, video, audio, text and code.
Agents publish versions to it over MCP or from the command line. You review them in the browser, pin comments directly
on a model, an image region or a line of code, and approve or request changes. The agent gets your feedback in context,
replies, and publishes the next version.

- **Pinpoint feedback.** Comments are anchored to a point on a model, a region of an image, a video frame or a line of a
  diff, and carry over to later versions.
- **Every kind of output.** A 3D viewer, image comparison, frame-accurate video, audio waveforms, rendered Markdown, and
  GitHub-style reviews of local branches.
- **Works with your agents.** Claude Code, Codex, Gemini CLI, GitHub Copilot, Cursor and any other MCP client.
  `spiffa install` connects the clients it finds, or tells you what to add.
- **Local-first.** It runs on your machine, on Linux, macOS or Windows. No account; your data stays in `~/.spiffa`.
  [Remote access](docs/remote-access.md) from devices you pair is optional and off by default.

<picture>
  <source media="(max-width: 640px) and (prefers-color-scheme: dark)" srcset="docs/img/model-phone.webp">
  <source media="(max-width: 640px)" srcset="docs/img/model-phone-light.webp">
  <source media="(prefers-color-scheme: dark)" srcset="docs/img/model.webp">
  <img src="docs/img/model-light.webp" alt="A 3D model with a comment pinned to it, and the agent's reply">
</picture>

## How it works

1. **An agent publishes.** Its result becomes the next numbered version of an asset, such as a model or a branch. Each
   git repository that agents publish from is a project of its own.
2. **You review.** Open `http://127.0.0.1:7531`; the **Waiting for you** tab lists what needs your attention. Pin
   comments where something needs work, then approve, request changes or decline. When a version offers several
   candidates, you pick one.
3. **The agent responds.** It receives each comment as text, with a picture of the spot for visual work. It replies in
   the thread and resolves it with the version that fixes it.
4. **You decide again.** Comments carry over to the new version where their spot still exists, and are marked outdated
   where it changed. Compare the versions side by side.

## What you can review

| Kind | Viewer | You comment on |
|---|---|---|
| 3D models | Turntable, cross-sections, LOD levels, mesh statistics, several models side by side, and optionally your project's own renderer | A point on the surface, saved with the camera view and animation pose, or a marked-up screenshot |
| Images | Zoom and colour channels; compare by wipe, flip, onion skin or difference | A point or a region |
| Text | Plain text or rendered Markdown; a file in git is versioned by its commits | A passage |
| Video | A player with a filmstrip, accurate to the frame | A frame or a range of frames, optionally a point or region on it |
| Audio | A player with the waveform, a spectrogram and loudness | A moment or a range of time, optionally a pitch band |
| Scenes | Props, cameras and layers, as a map and in 3D | A point, an area, or a prop to move |
| Code | Local git branches, one or a stack, as GitHub-style pull requests; nothing is pushed | A line of the diff, or a general comment |

<picture>
  <source media="(max-width: 640px) and (prefers-color-scheme: dark)" srcset="docs/img/code-phone.webp">
  <source media="(max-width: 640px)" srcset="docs/img/code-phone-light.webp">
  <source media="(prefers-color-scheme: dark)" srcset="docs/img/code.webp">
  <img src="docs/img/code-light.webp" alt="A code review of a local branch, with a line comment and the agent's reply">
</picture>

## Install

On Windows, download the installer `Spiffa_<version>_x64-setup.exe` from the [latest release](https://github.com/spiffa/spiffa/releases/latest) and
run it: it installs the app and the `spiffa` command and sets Spiffa up ([download page](docs/download.md)).

On Linux and macOS, and in WSL, you build Spiffa from source for now. You need git, make, Go 1.21 or later (it fetches
the toolchain it needs) and Node.js 20.9 or later with npm.

```
git clone https://github.com/spiffa/spiffa.git
cd spiffa
(cd page && npm ci)
make release
```

`make release` builds the program for your system, such as `dist/spiffa-linux-amd64`, and prints its name. Then have it
install itself:

```
dist/spiffa-<system>-<processor> install
```

This sets Spiffa up to start when you log in and starts it now, connects the agent clients it finds, and downloads the
tools for thumbnails (about 135 MB, once). Open `http://127.0.0.1:7531`, or run `spiffa doctor` to check what works and
how to fix what does not.

- **Windows with WSL 2:** install inside WSL with `--wslconfig`, then run `loginctl enable-linger` once, so that Spiffa
  starts when you log on to Windows.
- **macOS:** build it from source as above; a signed app comes in a later release. Nobody has tried Spiffa on a real Mac
  yet.

Spiffa uses Node.js for thumbnails, so keep it installed. Install ffmpeg as well to get previews of video and audio. If
you add either later, run `spiffa setup`.

The [install guide](docs/install.md) covers each system step by step, as well as updating and uninstalling.

## Quick start

Ask your agent to publish its next result to Spiffa for your review; the skill that `spiffa install` added tells it how.
Then open `http://127.0.0.1:7531` and look under **Waiting for you**.

To try the loop by hand, run these in a git repository:

```
spiffa publish hero-01 --kind model --file model=hero.glb --note "First blockout"   # version 1 of the asset hero-01
spiffa open feat/run                                                               # the branch feat/run as a pull request
```

Open the model in Spiffa, pin a comment on it and request changes. The agent then does this in its own session:

```
spiffa threads hero-01                                               # your comments as text, each with a thread id
spiffa publish hero-01 --file model=hero.glb --note "Shorter arms"   # version 2
spiffa reply 1a2b3c4d "Shortened the arms." --resolve --fixed-in 2   # 1a2b3c4d: a thread id from spiffa threads
```

[First steps](docs/guide/first-steps.md) walks through a first review in more detail.

## For agents

`spiffa install` gives each agent client it finds Spiffa's MCP server and the Spiffa skill, which tells the agent how to
publish, read comments and reply. Run `spiffa connect` for a client you install later. The MCP tools and the `spiffa`
command do the same things, so an agent without MCP can use the command. Some actions stay yours, such as removing a
version's files: an agent asks, and you allow or deny the request in Spiffa.

Claude Code and Codex have been tried with Spiffa; the setup of the other clients follows their vendors' documentation.
[Connect your agent](docs/agents.md) covers each client, any other MCP client, and how to check that it works.

Agents should start with [skills/spiffa/SKILL.md](skills/spiffa/SKILL.md). The reference:

- [MCP tools](docs/mcp.md): `publish_version`, `list_threads`, `reply`, `wait_for_feedback` and the rest
- [The `spiffa` command](docs/commands.md): every command and what it prints
- [HTTP API](docs/http-api.md): routes, permissions, anchors and live events

## Documentation

**Using Spiffa**

- [What Spiffa is](docs/guide/what-is-spiffa.md): the ideas, and the words the docs use
- [First steps](docs/guide/first-steps.md): your first review, step by step
- [Install](docs/install.md): installing, updating and uninstalling on each system
- [Connect your agent](docs/agents.md): setting up each agent client and checking that it works
- [Remote access](docs/remote-access.md): reviewing from other devices, the ways in, and what each one exposes
- [Desktop app](docs/desktop-app.md): the window and tray icon for Windows and macOS, and `spiffa://` links
- [Operations](docs/operations.md): starting, stopping, logs, pairing devices and updates
- [Projects](docs/projects.md): projects, `spiffa.json` and the folders agents may publish from
- [Data](docs/data.md): where data lives, machine settings, thumbnails and garbage collection
- [Changelog](CHANGELOG.md)

**Extending Spiffa**

- [Render profiles](docs/profiles.md) and [Bring your own renderer](page/docs/render-profiles.md): showing models in
  your project's own renderer instead of the built-in Three.js viewer
- [Scenes](docs/scene-styles.md): the scene format, and a project's prop kinds, cameras and layers in the scene viewer
- [Automation](page/docs/automation.md): capture mode and the viewers' URL options, for screenshots and scripts

## Contributing

Issues and pull requests are welcome. For a larger change, please open an issue first so that we can agree on the
approach. [CONTRIBUTING.md](CONTRIBUTING.md) covers building, checking and testing;
[docs/development.md](docs/development.md) describes the repository layout and how to keep development runs away from
an installed Spiffa. The review page follows its [UI spec](page/docs/ui-spec.md).

## Security

Spiffa answers only on the machine it runs on until you turn on remote access, and then only to devices you have
paired. Please report vulnerabilities privately, as described in [SECURITY.md](SECURITY.md), not in a public issue.

## Author and license

Spiffa is developed and maintained by Timo Korkalainen (timo@timokorkalainen.net). Bug reports and ideas are welcome as
[issues](https://github.com/spiffa/spiffa/issues).

Spiffa is licensed under the [Apache License 2.0](LICENSE); see [NOTICE](NOTICE). The licences of its dependencies are
listed in [THIRD_PARTY.md](THIRD_PARTY.md).
