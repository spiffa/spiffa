# What Spiffa is

Spiffa is a review tool that runs on your own machine. Your AI agents publish what they make to it: 3D models, pictures,
video, sound, text, scenes and code. You look at each result in the browser, pin notes on the exact spots, and approve it
or ask for changes; the agent reads your notes, answers them and publishes the next version.

Below are the words that Spiffa and its docs use, and what Spiffa does with your work. To try it, go to
[First steps](first-steps.md).

## The words

| Word | What it means |
|---|---|
| **Owner** | You, the person who reviews. There is one, and nobody else approves ([Who calls](../http-api.md#who-calls)) |
| **Agent** | An AI program that works for you, such as Claude Code or Codex, and publishes to Spiffa ([Connect your agent](../agents.md)) |
| **Project** | A git repository your agents publish from. Each has its own list of assets ([Projects](../projects.md)) |
| **Asset** | One thing under review: a model, a picture, a text, a video, a sound, a scene or a code branch. It has a short name, such as `hero-01` ([Names](../http-api.md#names)) |
| **Version** | One published state of an asset: v1, v2 and so on. Changed work comes as the next one ([Versions](../commands.md#versions)) |
| **Draft** | A version that is not for review yet. It is never the newest one and does not wait for you ([Publish](../../skills/spiffa/SKILL.md#publish)) |
| **Candidate** | One of several takes in the same version, A to D. You pick the one to go on with ([Roles](../http-api.md#roles)) |
| **Spot** | The exact place a note is on: a point on a model, a region of a picture, a passage, a moment, a line of a diff ([Anchors](../http-api.md#anchors)) |
| **Thread** | Your note on a spot and the answers under it, until one of you resolves it ([Threads in words](../commands.md#threads-in-words)) |
| **Verdict** | What you decide on a version: *approved*, *changes requested* or *declined* |
| **Light copy** | A smaller copy of a heavy 3D model, made for the viewer. The file your agent published stays as it is ([Thumbnails and previews](../data.md#thumbnails-and-previews)) |
| **Local access** | Spiffa opened at `http://127.0.0.1:7531` on the machine it runs on, the *local machine* |
| **Remote access** | Spiffa opened from another device that you have paired ([Remote access](../remote-access.md)) |

## What stays on your machine

- **Your reviews.** Every version, note and verdict is in one folder on the local machine, `~/.spiffa` unless you choose
  another ([Where data lives](../data.md#spiffa_home-and-the-machine-settings)). Spiffa has no account and no server of
  its own anywhere.
- **Your code.** A code review reads your local branches. Nothing is pushed.
- **The way in.** Only the local machine reaches Spiffa until you turn [remote access](../remote-access.md) on, and then
  only the devices you pair. That page also says who can read the traffic on the way.

Your agents are programs of their own: what they send to the company behind them is between you and that company.

## What Spiffa is not

- **Not a cloud service.** When the local machine is off, so is Spiffa.
- **Not a chat.** You talk to your agent where you always do. In Spiffa a note belongs to a spot, and stays there.
- **Not a CI.** Spiffa runs no tests and merges nothing. It shows you the work, and keeps what you said about it.
