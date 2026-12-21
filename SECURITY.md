# Security

Spiffa listens on `127.0.0.1` for local access. Remote access is off until the owner turns it on, and lets in only
devices paired first, which can do nearly everything the owner can ([docs/remote-access.md](docs/remote-access.md) has
the ways and what each one exposes). Its security rules are in [docs/http-api.md](docs/http-api.md) ([*The server's
listeners*](docs/http-api.md#the-servers-listeners), [*Who calls*](docs/http-api.md#who-calls), [*The remote
listener*](docs/http-api.md#the-remote-listener)), [docs/commands.md](docs/commands.md) ([*As an
agent*](docs/commands.md#as-an-agent): agents' tokens, and who may pair a device), [docs/mcp.md](docs/mcp.md) (MCP on
the local listener only, with a token) and [*Publishing folders*](docs/projects.md#publishing-folders) (the folders
files are read from).

## Reporting a vulnerability

Please do not open a public issue for a vulnerability. Open a private security advisory on the repository instead
(the repository's Security tab, "Report a vulnerability"), with what you found, how to reproduce it and the version
(`spiffa status`). You will get an answer there, and a fix is released before the advisory is made public. If you
cannot open an advisory, email timo@timokorkalainen.net with "Spiffa security" in the subject.

## Supported versions

Fixes go into the newest release only.
