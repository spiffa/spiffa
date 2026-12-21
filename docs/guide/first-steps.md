# First steps

From an agent's first result to your first verdict. Spiffa has to run on your machine and know your agent; both are done by
`spiffa install` ([Install](../install.md), [Connect your agent](../agents.md)).

<!-- clip: hero -->

## Ask your agent

The usual way: ask your agent to publish its next result to Spiffa for your review. The skill that install added tells it
how. Then open `http://127.0.0.1:7531` and look under *Waiting for you*.

## Try it by hand

In a checkout of a git repository (the repository becomes a project):
```
spiffa publish hero-01 --kind model --file model=hero.glb --note "first blockout"   # version 1 of the asset hero-01
spiffa open feat/run                                     # the branch feat/run as a pull request
```
A picture does as well as a model: `--kind image --file image=hero.png`.

## Review

Open `http://127.0.0.1:7531`. *Waiting for you* lists what needs you. Open the asset, then:

1. **Pin a note.** Press **Pin** above the model and click the spot. On a picture you click a point or drag a box, and in a
   text you select the words. Write what you want changed, and send.
2. **Decide.** **Approve** is at the top of the page. **Request changes** and **Decline** are in the menu beside it.

<picture>
  <source media="(max-width: 640px) and (prefers-color-scheme: dark)" srcset="../img/model-phone.webp">
  <source media="(max-width: 640px)" srcset="../img/model-phone-light.webp">
  <source media="(prefers-color-scheme: dark)" srcset="../img/model.webp">
  <img src="../img/model-light.webp" alt="A 3D model with a note pinned on it, and the agent's answer">
</picture>

Each note is also in **Conversation**, with a picture of its spot, the agent's answer and the version that fixed it:

<picture>
  <source media="(max-width: 640px) and (prefers-color-scheme: dark)" srcset="../img/conversation-phone.webp">
  <source media="(max-width: 640px)" srcset="../img/conversation-phone-light.webp">
  <source media="(prefers-color-scheme: dark)" srcset="../img/conversation.webp">
  <img src="../img/conversation-light.webp" alt="A note on a region of a picture, fixed in the next version">
</picture>

## What the agent does next

It reads your notes, publishes the next version and answers, in its own session. By hand it would be:
```
spiffa threads hero-01                                               # your notes in words, each with its thread id
spiffa publish hero-01 --file model=hero.glb --note "shorter arms"   # version 2
spiffa reply 1a2b3c4d "shortened the arms" --resolve --fixed-in 2    # 1a2b3c4d: an id that threads printed
```
If it does not start by itself, tell it: "check Spiffa".

The new version is under *Waiting for you* again. Your notes are on it too where their spot still holds, and **Compare**
shows the two versions side by side.

## A code review

`spiffa open` shows a local branch as a pull request, with nothing pushed. Comment on a line of the diff, and the agent
answers there:

<!-- clip: code -->

<picture>
  <source media="(max-width: 640px) and (prefers-color-scheme: dark)" srcset="../img/code-phone.webp">
  <source media="(max-width: 640px)" srcset="../img/code-phone-light.webp">
  <source media="(prefers-color-scheme: dark)" srcset="../img/code.webp">
  <img src="../img/code-light.webp" alt="A code review of a local branch, with a line comment and the agent's answer">
</picture>
