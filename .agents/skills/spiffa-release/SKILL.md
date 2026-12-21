---
name: spiffa-release
description: Use when preparing, checking or finishing a release of Spiffa (the version, CHANGELOG.md, the release workflow, its draft, the .dmg, the Windows installer and SHA256SUMS), or when a release run failed.
---

# Releasing Spiffa

A release holds exactly `Spiffa_<version>_x64-setup.exe` and `SHA256SUMS`, and with `macos` also
`Spiffa_<version>_universal.dmg`. For now releases are Windows-only: macOS and Linux build from source, and the signed
`.dmg` comes later. `.github/workflows/release.yml` builds them. Its inputs are `version` (the Makefile's `VERSION`, typed
again), `draft` (on unless the maintainer turns it off) and `macos` (off: no `.dmg`, and no Apple secret needed). The tests
run on macOS either way. [docs/development.md](../../../docs/development.md#releases) has
the checklist; this is the agent's part of it.

## When

The maintainer asks for a release, or for a run of the release workflow to be checked or mended.

## Rules

- Agents prepare. Only the maintainer starts the workflow, and only from main.
- Never push a tag, never run `gh workflow run`, never delete a release or a draft. Push main only on the maintainer's OK.
- Run the tests with a scratch home and spare ports, as [docs/development.md](../../../docs/development.md#dev-and-test-runs-keep-off-the-installed-server)
  says.

## Prepare

1. Go through the checklist in docs/development.md, *Releases*: the agent clients, `make cloudflared-pin`, the docs'
   lines on downloads and on macOS, and a migration's time on macOS.
2. Set `VERSION ?= <version>` in the Makefile.
3. Rename `## Unreleased` in CHANGELOG.md to `## <version>`. `make notes` prints the release's notes.

## Rehearse locally

`make check`, then `make release-check`. Where Windows' cargo is there, `app/tools/win-build.sh build` too. Then commit
`chore: Spiffa <version>`.

## Hand to the maintainer

Once main is pushed, on the maintainer's OK and without tags, he starts the run himself: on GitHub, **Actions → Release →
Run workflow**, branch `main`, version `<version>`, draft on, macos off. Or he types
`gh workflow run release.yml --ref main -f version=<version> -f draft=true -f macos=false`.

## After the draft

- Read the run's summary, and the `smoke-windows` artifact (and `smoke-macos` with `macos`): screenshots and logs.
- Download the draft's files into a scratch folder and check them:
  `go run ./tools/release verify --version <version> --dir <folder>` (add `--macos` when it has the `.dmg`).
- Then the maintainer starts the same run with draft off. It updates the draft with this run's files and publishes it;
  GitHub makes the tag `v<version>`.

## After publishing

The release page lists exactly the draft's files, and `https://github.com/spiffa/spiffa/releases/latest` leads to
it.

## When a run fails

| Failure | What to do |
|---|---|
| A test failed | Fix it on a branch, merge, and the maintainer starts the run again. The `logs-…` artifacts have what the tests said. |
| Notarisation was rejected | Read the `notarytool` output in the `app-macos` job. |
| A secret is missing | The first step of `app-macos` names it: tell the maintainer, who adds it to the environment `release`. |
| `app-macos` waits | It waits for the owner's approval of the environment `release`: Review deployments on the run's page. |
| Two drafts for one version | The maintainer deletes the extra one; agents never delete releases. |
| `publish` failed after the draft was made | The maintainer starts the same version again: the draft is updated and published. |
| A tag exists without a release | The maintainer bumps the version; nobody deletes tags. |

## Secrets and settings

Environment secrets of the environment `release` (Settings → Environments → release → Environment secrets), never
repository secrets. Only the `app-macos` job names that environment, so only a run with `macos` needs them, and that job
waits until the owner approves it; the environment takes deployments from main only.

| Secret | What |
|---|---|
| `APPLE_CERTIFICATE` | the Developer ID Application certificate with its key, the `.p12` in base64 |
| `APPLE_CERTIFICATE_PASSWORD` | the `.p12`'s password |
| `APPLE_SIGNING_IDENTITY` | `Developer ID Application: <name> (<team id>)` |
| `APPLE_API_ISSUER` | the App Store Connect API keys' issuer id |
| `APPLE_API_KEY` | the API key's id |
| `APPLE_API_PRIVATE_KEY` | the key's `.p8` in base64 |

The API key is an App Store Connect team key with the lowest role that can notarise, Developer, made for this alone.
Revoke it, and the certificate, on any doubt, and make new ones.

Settings, under Actions: only actions created by GitHub, pinned to a full commit SHA; workflow permissions read-only; no
pull requests by Actions.

## Minutes

On a public repository the runners cost nothing. On a private one a run takes about 525 of the month's included minutes
with `macos`, about 275 without: macOS counts ten times and Windows twice.
