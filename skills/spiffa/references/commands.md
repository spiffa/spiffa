# The spiffa command

The `spiffa` command does what the MCP server's tools do, for where MCP is not there; it starts the server when needed. Every command an agent uses:

- `spiffa publish ASSET --file ROLE=PATH... [--kind KIND] [--name NAME] [--note TEXT] [--draft] [--answers ID,ID] [--category CATEGORY] [--profile ID[:BUILD] [--copy NAME] [--arg NAME=VALUE]...]`, `spiffa publish ASSET --git FILE [--branch BRANCH] [--name NAME] [--category CATEGORY]` (a text in git), `spiffa promote ASSET N`, `spiffa versions [ASSET]`
- `spiffa category ASSET [CATEGORY | --clear]` prints or sets the asset's category
- `spiffa inbox` (what awaits you in this checkout's project, on every asset), then `spiffa threads ASSET --awaiting` (`--all`, `--json`, `--images DIR`) for each asset it names; `spiffa threads` without an asset reads only this checkout's code review
- `spiffa reply ID "TEXT" [--resolve [--fixed-in N]]`, `spiffa comment ID "TEXT" --attach PATH... [--role ROLE]` (`TEXT` `-` reads stdin), `spiffa resolve ID [--fixed-in N]`, `spiffa reopen ID` (`--fixed-in N`: the version that fixed it, as `fixed_in`)
- `spiffa decision list ASSET`, `spiffa decision add ASSET --text T --from THREAD [--ref UUID]... [--retire ID]...`, `spiffa decision update ASSET ID --text T --from THREAD`, `spiffa decision delete ASSET ID --for THREAD`
- `spiffa wait [ASSET] [--timeout S] [--session ID] [--repo DIR]` waits for the owner's next feedback, else in this checkout's project (or `--repo`'s)
- `spiffa open [branch...] [--base REF] [--note TEXT]`, `spiffa open BASE..HEAD`, `spiffa threads --review SLUG`, `spiffa compare COMMIT --review SLUG` (what changed since the owner last looked)
- `spiffa capture ASSET [N] [--view NAME|1-9] [--cam …] [--thread ID] [--profile P[:BUILD]] [--copy NAME] [--query 'k=v&…'] [--shots FILE|-] [--size WxH] [--out PATH] [--cdp WS] [--hold] [--no-overlays] [--timeout SEC] [--measure FRAMES] [--json]` takes pictures of a version ([models.md](models.md), *Pictures of a model*)
- `spiffa url [ASSET [N]] [--thread ID] [--json]` prints the local link and the remote link, as `get_link` gives them
- `archive_asset` (`spiffa archive ASSET [--reason TEXT]`) archives your own test assets that have nothing of the owner's on them; any other archive, and `request_cleanup` (`spiffa request purge ASSET N`) for a version's files, asks the owner, and `wait_for_feedback` (`spiffa wait`) with the same session gives the decision
- `spiffa whoami [--json]` says which agent `spiffa` runs as here and what named it, or that it runs as the owner (SKILL.md, *Who you are*)
- `spiffa rename OLD NEW [--entry-of ASSET] [--reason TEXT] [--session ID]` asks the owner to rename an asset (SKILL.md, *Links*); `spiffa wait` with the same session gives the decision

`spiffa help` lists everything. SKILL.md's *Who you are* says which agent `spiffa` runs as, and what you never run.
