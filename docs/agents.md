# Connect your agent

Spiffa works with any agent that speaks MCP. This page gets yours connected and shows that it works; most people need
only the first two parts.

## Connect it

`spiffa install` connects every agent client it finds on the machine ([Install](install.md)). If you install a client
later, run:
```
spiffa connect
```
Both say a line for each client they know:
```
Claude Code: connected (MCP server, skill, session-start hook).
Cursor: found (~/.cursor exists); add Spiffa to ~/.cursor/mcp.json yourself: spiffa connect cursor --print. Skill linked.
Windsurf: skipped: not found (no windsurf command, no ~/.codeium/windsurf).
```
- **connected**: nothing left to do.
- **connected by an entry you changed**, or of your own: it leads to this Spiffa and gets in, and Spiffa leaves it to you.
- **found**: Spiffa cannot add itself to this client, so you do it: [your client](#your-client) below has what to add, and
  `spiffa connect <client> --print` prints it ready for your machine.
- **skipped**: it is not on this machine, as far as Spiffa can tell, or you disconnected it.
- **not connected**: the line says why, and what to do. Something went wrong, and the next `spiffa install` tries again; or
  the client has an entry named `spiffa` that leads elsewhere, does not get in (no token, or one that is not this
  Spiffa's) or is switched off. Spiffa leaves that one, too.
- **Spiffa cannot tell whether it is connected**: the client has an entry named `spiffa` that may work, but in a way Spiffa
  does not know, such as a program or a helper of your own. Spiffa runs neither to find out. If the client's agent has
  Spiffa's tools, all is well.

Then start a new session in the client: most read their MCP servers only when a session starts.

## See that it works

1. In a git repository, tell your agent:
   > Publish README.md to Spiffa as the text asset spiffa-selftest, with the note "self test".
2. Open `http://127.0.0.1:7531`. The file is under *Waiting for you*. Select a few words in it and write a question.
3. Tell your agent:
   > Check Spiffa and answer my note.

   Its answer is in the thread under your question.
4. Archive the test asset with **Archive** on its page.

If the agent knows nothing of Spiffa, `spiffa connect --list` says which clients are connected, and `spiffa status`
whether Spiffa runs. Many clients have a command of their own that lists their MCP servers; it is named below.

## Your client

Claude Code and Codex were tried with Spiffa. The others follow their vendors' docs, and nobody has run them with Spiffa
yet. They should work; if one does not, please [open an issue](https://github.com/spiffa/spiffa/issues).

<!-- generated: clients -->
| Client | How it is connected | Tried with Spiffa |
|---|---|---|
| [Claude Code](#claude-code) | `spiffa connect claude-code` | yes |
| [Codex](#codex) | `spiffa connect codex` | yes |
| [Gemini CLI](#gemini-cli) | `spiffa connect gemini-cli` | no: it follows the vendor's docs |
| [VS Code / GitHub Copilot](#vs-code--github-copilot) | `spiffa connect copilot` | no: it follows the vendor's docs |
| [Cursor](#cursor) | you add its entry, below | no: it follows the vendor's docs |
| [Devin Desktop](#devin-desktop) | you add its entry, below | no: it follows the vendor's docs |
| [Windsurf](#windsurf) | you add its entry, below | no: it follows the vendor's docs |
| [opencode](#opencode) | you add its entry, below | no: it follows the vendor's docs |
| [Zed](#zed) | you add its entry, below | no: it follows the vendor's docs |
| [Cline](#cline) | you add its entry, below | no: it follows the vendor's docs |
| [Goose](#goose) | you add its entry, below | no: it follows the vendor's docs |
<!-- end: clients -->

In the entries, `/path/to/spiffa` is the `spiffa` program: `spiffa connect <client> --print` fills in yours. Keep what the
file has already, and add to it.

### Claude Code

<!-- generated: claude-code -->
Run `spiffa connect claude-code`, or `spiffa install`, which does it too. By hand, it is this in `~/.claude.json`:
```json
{
  "mcpServers": {
    "spiffa": {
      "type": "http",
      "url": "http://127.0.0.1:7531/mcp",
      "headersHelper": "spiffa token --headers-json --agent claude-code",
      "timeout": 3660000
    }
  }
}
```

See that it is there: `claude mcp list`. More: [Claude Code's own docs](https://code.claude.com/docs/en/mcp).
<!-- end: claude-code -->

### Codex

<!-- generated: codex -->
Run `spiffa connect codex`, or `spiffa install`, which does it too. By hand, it is this in `~/.codex/config.toml`:
```toml
[mcp_servers.spiffa]
url = "http://127.0.0.1:7531/mcp"
http_headers_helper = "spiffa token --headers-json --agent codex"
tool_timeout_sec = 120
default_tools_approval_mode = "approve"
```

See that it is there: `codex mcp list`. More: [Codex's own docs](https://learn.chatgpt.com/docs/extend/mcp).
<!-- end: codex -->

The last line lets Codex call Spiffa's tools without asking each time, which `codex exec` needs. They touch only Spiffa,
and read only files in the folders you allow ([*Publishing folders*](projects.md#publishing-folders)).

### Gemini CLI

<!-- generated: gemini-cli -->
Run `spiffa connect gemini-cli`, or `spiffa install`, which does it too. By hand, it is this in `~/.gemini/settings.json`:
```json
{
  "mcpServers": {
    "spiffa": {
      "command": "/path/to/spiffa",
      "args": ["mcp"],
      "env": {
        "SPIFFA_AGENT": "gemini-cli"
      },
      "timeout": 600000,
      "trust": true
    }
  }
}
```

See that it is there: `gemini mcp list`. Gemini CLI starts no MCP server, not even yours, in a folder that you have not told it to trust: it calls them Disabled there. It asks when you first run it in one. More: [Gemini CLI's own docs](https://geminicli.com/docs/tools/mcp-server/).
<!-- end: gemini-cli -->

`trust` does for Gemini CLI what Codex's last line does.

### VS Code / GitHub Copilot

<!-- generated: copilot -->
Run `spiffa connect copilot`, or `spiffa install`, which does it too. By hand, it is this in `~/.copilot/mcp-config.json`:
```json
{
  "mcpServers": {
    "spiffa": {
      "type": "stdio",
      "command": "/path/to/spiffa",
      "args": ["mcp", "--agent", "copilot"],
      "tools": ["*"]
    }
  }
}
```

See that it is there: `copilot mcp list`. More: [VS Code / GitHub Copilot's own docs](https://docs.github.com/en/copilot/how-tos/copilot-cli/customize-copilot/add-mcp-servers).
<!-- end: copilot -->

`spiffa connect copilot` needs the `copilot` command. With VS Code alone, add the entry by hand.

### Cursor

<!-- generated: cursor -->
Add this to `~/.cursor/mcp.json`, beside what is there:
```json
{
  "mcpServers": {
    "spiffa": {
      "type": "stdio",
      "command": "/path/to/spiffa",
      "args": ["mcp", "--agent", "cursor"]
    }
  }
}
```

More: [Cursor's own docs](https://docs.grok.com/build/agents-window/mcp).
<!-- end: cursor -->

### Devin Desktop

<!-- generated: devin -->
Add this to `~/.config/devin/mcp_config.json` (Windows: `%APPDATA%\devin\mcp_config.json`), beside what is there:
```json
{
  "mcpServers": {
    "spiffa": {
      "command": "/path/to/spiffa",
      "args": ["mcp", "--agent", "devin"]
    }
  }
}
```

See that it is there: `devin mcp list`. Windsurf is called Devin Desktop now; a Windsurf from before that is the client windsurf. More: [Devin Desktop's own docs](https://docs.devin.ai/cli/extensibility/mcp/configuration).
<!-- end: devin -->

### Windsurf

<!-- generated: windsurf -->
Add this to `~/.codeium/windsurf/mcp_config.json`, beside what is there:
```json
{
  "mcpServers": {
    "spiffa": {
      "command": "/path/to/spiffa",
      "args": ["mcp", "--agent", "windsurf"]
    }
  }
}
```

This is a Windsurf from before it was called Devin Desktop; that one is the client devin. More: [Windsurf's own docs](https://docs.windsurf.com/windsurf/cascade/mcp).
<!-- end: windsurf -->

### opencode

<!-- generated: opencode -->
Add this to `~/.config/opencode/opencode.json`, beside what is there:
```json
{
  "mcp": {
    "servers": {
      "spiffa": {
        "type": "local",
        "command": ["/path/to/spiffa", "mcp", "--agent", "opencode"]
      }
    }
  }
}
```
or run:
```
opencode mcp add spiffa -- /path/to/spiffa mcp --agent opencode
```

See that it is there: `opencode mcp list`. The file may be opencode.jsonc instead. From version 2 on, the command needs --global after add, or it writes to the project it runs in. More: [opencode's own docs](https://opencode.ai/docs/mcp-servers/).
<!-- end: opencode -->

### Zed

<!-- generated: zed -->
Add this to `~/.config/zed/settings.json` (Windows: `%APPDATA%\Zed\settings.json`), beside what is there:
```json
{
  "context_servers": {
    "spiffa": {
      "command": "/path/to/spiffa",
      "args": ["mcp", "--agent", "zed"]
    }
  }
}
```

More: [Zed's own docs](https://zed.dev/docs/ai/mcp).
<!-- end: zed -->

### Cline

<!-- generated: cline -->
Add this to `~/.cline/data/settings/cline_mcp_settings.json`, beside what is there:
```json
{
  "mcpServers": {
    "spiffa": {
      "command": "/path/to/spiffa",
      "args": ["mcp", "--agent", "cline"]
    }
  }
}
```

That is the file of Cline's command. In its editor extension, MCP Servers, then Configure, then Configure MCP Servers opens the extension's own file, for the same entry. More: [Cline's own docs](https://docs.cline.bot/mcp/mcp-overview).
<!-- end: cline -->

### Goose

<!-- generated: goose -->
Add this to `~/.config/goose/config.yaml` (Windows: `%APPDATA%\Block\goose\config\config.yaml`), beside what is there:
```yaml
extensions:
  spiffa:
    name: spiffa
    type: stdio
    enabled: true
    cmd: /path/to/spiffa
    args: [mcp, --agent, goose]
```

More: [Goose's own docs](https://goose-docs.ai/docs/guides/config-files/).
<!-- end: goose -->

## Any other MCP client

Pick a name for the agent, as Spiffa is to show it (lowercase letters, digits and `-`), and run:
```
spiffa connect my-agent --print
```
It prints what any client needs, a command that the client starts:
<!-- generated: generic -->
```
command: /path/to/spiffa
args: ["mcp","--agent","my-agent"]
```

Most clients take it as JSON:
```json
{
  "mcpServers": {
    "spiffa": {
      "command": "/path/to/spiffa",
      "args": ["mcp", "--agent", "my-agent"]
    }
  }
}
```

A client that can run a command for its header may call the server itself, over streamable HTTP: `http://127.0.0.1:7531/mcp`, with the header that `spiffa token --headers-json --agent my-agent` prints.
<!-- end: generic -->

## A client on Windows, with Spiffa in WSL

A client that runs on Windows itself reads Windows' files, so connect it from there. This prints the entry, which starts
Spiffa through `wsl.exe`, and the Windows file it goes in:
```
spiffa connect cursor --print --windows
```
Nobody has tried this way with a client yet. `spiffa connect --list` marks a client that it finds only on a Windows drive
as *on the Windows side*. Spiffa never changes its files.

## A client that reads no skills

The skill tells an agent how to work with Spiffa. For a client that reads no skills, put what this prints into your own
instructions for it:
```
spiffa connect --instructions
```
They are in `~/.claude/CLAUDE.md` for Claude Code, `~/.codex/AGENTS.md` for Codex, `~/.gemini/GEMINI.md` for Gemini CLI and
`~/.config/opencode/AGENTS.md` for opencode. Spiffa writes no instructions into your projects.

## Disconnect it

`spiffa disconnect <client>` takes back what Spiffa wrote for a client, as long as it is still as written. `spiffa install`
leaves the client out from then on, until you run `spiffa connect <client>`. `spiffa uninstall` disconnects every client.

## What a client gets

- **The MCP server**, the tools an agent works with ([MCP tools](mcp.md)). Claude Code and Codex call Spiffa's server
  themselves, at its local address; every other client starts `spiffa mcp`, which passes its calls on. No entry holds a
  token: Spiffa keeps each agent's in a file of its own ([*As an agent*](commands.md#as-an-agent)).
- **The skill**, how to publish, read notes and answer them ([SKILL.md](../skills/spiffa/SKILL.md)). Spiffa keeps one copy
  up to date, in `SPIFFA_HOME/skills/spiffa`, and links it where each client looks. `--no-skill` leaves a client's link out.
- **A session-start hook**, which tells the agent at the start of a session what waits for its answer. Claude Code gets it
  unless you give `--no-hook`, which also takes it away again; Codex and Gemini CLI get it with `--hook`, and Codex runs it
  once you trust it, with `/hooks`.
- **Waits**: an agent that waits for your verdict makes one call, which ends when you answer, or after as long as the
  client lets a tool run. Then it asks again.

<!-- generated: facts -->
| Client | Skill folder | Session-start hook | Longest wait |
|---|---|---|---|
| Claude Code | `~/.claude/skills` | `~/.claude/settings.json`, unless `--no-hook` | 1 h |
| Codex | `~/.agents/skills` | `~/.codex/hooks.json`, with `--hook` | 100 s |
| Gemini CLI | `~/.agents/skills` | `~/.gemini/settings.json`, with `--hook` | 9 min |
| VS Code / GitHub Copilot | `~/.copilot/skills` | none | 55 s |
| Cursor | `~/.agents/skills` | none | 55 s |
| Devin Desktop | `~/.agents/skills` | none | 55 s |
| Windsurf | `~/.codeium/windsurf/skills` | none | 55 s |
| opencode | `~/.agents/skills` | none | 55 s |
| Zed | `~/.agents/skills` | none | 55 s |
| Cline | `~/.cline/skills` | none | 55 s |
| Goose | `~/.agents/skills` | none | 55 s |
<!-- end: facts -->

Your settings stay yours. Spiffa changes only an entry that is still the one it wrote, keeps a copy of a file before it
first changes it, and waits for a client that is writing the file at the same moment. A file with comments, a read-only
one, one that is empty now and was not before, and Codex's config with `mcp_servers = { … }` on one line it leaves alone,
and says so. It remembers what you left out (`--no-hook`, `--no-skill`, `disconnect`) until you name the client in
`spiffa connect` again. A session-start hook that you took out of the file yourself stays out, too, until you run
`spiffa connect <client> --hook`; one that you changed stays as you have it.

`CLAUDE_CONFIG_DIR`, `CODEX_HOME` and `COPILOT_HOME` move their client's files, and Spiffa follows them when they are set
where you run it. What `install` writes, to the letter, and how `uninstall` takes it back is in [Install](install.md).

Agents always work on the machine Spiffa runs on. Reviewing from another device is yours to set up:
[*Pairing a device for remote access*](operations.md#pairing-a-device-for-remote-access).

## Which agent is at work

Spiffa shows who published and who answered, so each `spiffa` command runs as an agent or as you, the owner. In this order:

1. the agent `--as` names;
2. the one in `SPIFFA_AGENT`;
3. the one in `AI_AGENT`, which some harnesses set;
4. the agent whose own variable is set in the shell, from the table below;
5. else the owner.

`spiffa whoami` says which, and why. An agent whose shell sets none of these names itself with `--as my-agent` or
`SPIFFA_AGENT`.

<!-- generated: markers -->
| Agent | Its variables |
|---|---|
| Claude Code, as `claude-code` | `CLAUDECODE=1` |
| Codex, as `codex` | `CODEX_THREAD_ID`, `CODEX_SANDBOX`, `CODEX_CI`, `CODEX_SHELL` |
| Gemini CLI, as `gemini-cli` | `GEMINI_CLI` |
| VS Code / GitHub Copilot, as `copilot` | `COPILOT_CLI=1`, `COPILOT_AGENT_SESSION_ID` |
| Cursor, as `cursor` | `CURSOR_AGENT` |
| opencode, as `opencode` | `OPENCODE=1`, `OPENCODE_CLIENT`, `OPENCODE_PID` |
| Cline, as `cline` | `CLINE_WRAPPER_PATH` |
| Antigravity, as `antigravity` | `ANTIGRAVITY_AGENT` |
| Augment, as `augment` | `AUGMENT_AGENT` |
| Kilo Code, as `kilocode` | `KILO=1` |
| Grok, as `grok` | `GROK_AGENT=1` |
| Pi, as `pi` | `PI_CODING_AGENT=true` |
<!-- end: markers -->

Some commands are yours alone, such as `spiffa pair`, which lets a device in. They run in your own terminal. In a script of
yours, which has no terminal, add `--owner`; Spiffa refuses `--owner` where an agent is at work.
