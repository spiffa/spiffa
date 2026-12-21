# Working on Spiffa

For every coding agent that changes this repository, and for people too. [CONTRIBUTING.md](CONTRIBUTING.md) has the build,
the checks and what a change needs; [docs/development.md](docs/development.md) has the layout. This file is the rules an
agent breaks most easily.

- **Keep off the installed Spiffa.** Give every test and dev run a `SPIFFA_HOME` and a `SPIFFA_PORT` of its own: the one list
  of these variables, and why, is
  [*Dev and test runs keep off the installed server*](docs/development.md#dev-and-test-runs-keep-off-the-installed-server).
- **Keep off your own client's config.** `spiffa connect` and `spiffa install` write into the agent clients they find. Try
  them only with `HOME` in a scratch folder, and with `CLAUDE_CONFIG_DIR`, `CODEX_HOME` and `COPILOT_HOME` unset.
- **`make check` passes** before a change is done. The smoke tests run one at a time.
- **Spiffa names no project, game, machine or person** but its author, where an author or contact belongs. Examples use
  `/path/to/spiffa` and `~/…`.
- **A change to a command, an MCP tool or the HTTP API changes its doc**: `docs/commands.md`, `docs/mcp.md` or
  `docs/http-api.md`.
- **A fact about an agent client** (a path, a command, a limit) lives in `internal/agents`. Change it there, then write
  `docs/agents.md` from it: `go test ./internal/install -run TestAgentsDocIsTheTable -update`. Check it against the client
  itself: [*Keeping the agent clients right*](docs/development.md#keeping-the-agent-clients-right).
- **No GitHub workflows** beyond the release workflow that a maintainer starts by hand. Never push a tag.
- **A release** is prepared with the skill [`.agents/skills/spiffa-release`](.agents/skills/spiffa-release/SKILL.md).
