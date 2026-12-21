# Contributing

Thank you for helping with Spiffa. Issues and pull requests are welcome; for a larger change, open an issue first so we
can agree on the shape of it.

Spiffa is maintained by Timo Korkalainen (timo@timokorkalainen.net). Use issues and pull requests for the project's
work, and email for anything that should not be public; security reports follow [SECURITY.md](SECURITY.md).

## Build

Needs Go 1.27 (the module selects the toolchain), Node.js 20.9 or later and git.
```
(cd page && npm ci)   # the page's packages, once
make derive           # the pinned thumbnail tools (derive/), when their lockfile changed
make page             # the page, built into web/dist/, which the binary embeds
make release          # the page, then the binary of this machine in dist/
```
Every make target and what it does: [docs/development.md](docs/development.md#build).

## Check

```
make check            # the leak scan, go vet for every system (vet-cross), the page and its unit tests, the derive
                      # tools, gofmt, go vet, and go test -race
node page/tests/<name>.smoke.mjs   # a smoke test: the page in headless Chromium against a server of its own
SPIFFA_SMOKE_BIN=dist/spiffa-<system>-<processor> go test -tags smoke ./internal/smoketest -v   # a built binary, tried
                      # as a new user does (docs/development.md)
cd app && cargo test -p spiffa-app-core   # the desktop app's logic
SPIFFA_REAL_CLIENTS=FOLDER:FOLDER go test ./internal/install -run TestRealClients   # the agent clients themselves, from
                      # the folders of their programs, in a home of the test's
node tools/third-party.mjs --check      # THIRD_PARTY.md matches the lockfiles (run it without --check to write it)
```
The smoke tests take the headless Chromium Playwright installs (`SPIFFA_CHROMIUM` names another) and listen on fixed
ports of their own ([docs/operations.md, *Checks*](docs/operations.md#checks)): run them one at a time. Dev and test
runs must keep off an installed Spiffa: give them their own `SPIFFA_HOME` and `SPIFFA_PORT`, and what remote access
takes when they turn it on, as the tests do ([docs/development.md](docs/development.md#dev-and-test-runs-keep-off-the-installed-server)).

`make check` begins with the leak scan (`make leaks`), which names each finding by file, line and rule. A line that must
hold an address, home or tunnel host the scan flags carries `leak-scan: allow <rule>`; maintainers set
`SPIFFA_LEAK_NAMES` to a file, outside the repository, of names that must never appear.

## Changes

- Run `make check` and the smoke tests of what you touched before you send a change.
- Keep Go formatted with `gofmt`; the check fails otherwise.
- A change to the page follows its UI spec, `page/docs/ui-spec.md`; a change to the HTTP API, an MCP tool or a command
  updates [docs/http-api.md](docs/http-api.md), [docs/mcp.md](docs/mcp.md) or [docs/commands.md](docs/commands.md)
  with it.
- A release's notes go into [CHANGELOG.md](CHANGELOG.md), newest first, under the release's version.
- Before a release, go through the agent clients, which change without a word to Spiffa:
  [*Keeping the agent clients right*](docs/development.md#keeping-the-agent-clients-right).
- A new or updated dependency needs a licence that THIRD_PARTY.md accepts; run `node tools/third-party.mjs` and commit
  its output.
- Spiffa stays generic: nothing in it names a particular project, game or machine. A project's own pieces (a render
  profile, a scene style) live with the project and reach Spiffa through its settings.

By contributing you agree that your contribution is licensed under the Apache License 2.0 (`LICENSE`).
