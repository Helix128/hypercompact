# OpenCode

[Hypercompact](../../README.md) · [Documentation](../README.md) · [Setup](setup.md)

OpenCode has no command hooks, so Hypercompact ships a small server plugin instead. Install it for your account, or add `--scope project` for one repository and `--mode observe` to measure eligible output without changing it:

```sh
hypercomp install opencode
```

The command writes `~/.config/opencode/plugins/hypercompact.js` (or `$XDG_CONFIG_HOME/opencode/plugins/` when set). Project scope writes `.opencode/plugins/hypercompact.js`. OpenCode discovers both locations on its own, so no config file is edited. Restart OpenCode after installing.

## What OpenCode sees

After `shell`, `grep`, `glob`, `webfetch`, `websearch` or an MCP tool completes, the plugin sends the result to `hypercomp handle opencode`. Eligible output comes back as a shorter view with a `hypercomp show` pointer, which replaces the text the model reads. For `shell`, only the command output part changes; the exit code part stays as is. Failed calls only update the local counters. Calls made inside a Code Mode script are left alone, because the script may parse them. Results from `hypercompact-skills` itself are never folded.

Every agent request also gets a short system note about recovery and the `hypercompact-skills` MCP server. Compaction requests get guidance to preserve your focus, decisions, constraints, open Hypercoop task IDs, relevant files, next steps and test outcomes, plus recorded recovery IDs and non-zero exits from the session.

The plugin registers `hypercompact-skills` as a local MCP server unless your config already defines one with that name. It starts it as `hypercomp skills mcp --evidence-workspace .`; OpenCode runs local MCP servers in the session workspace, so the relative path resolves to your project.

When `shell` is unavailable, the model recovers folded results with the `artifact_evidence` tool of that server, passing the recovery ID as `ref`. A `hypercompact-skills` entry you define yourself needs the same `--evidence-workspace` flag to offer that tool. If the binary fails or takes more than 10 seconds, the original output passes through unchanged.

If the first session note fails (the binary cannot start, exits non-zero or prints something that is not JSON; a timeout does not count), the plugin retries once in the same request, before anything reaches the system prompt. A timeout is not retried, and later requests in that session never retry, so the system prompt stays the same for the rest of the session. A tool event that carries no tool name is ignored instead of raising an error. MCP servers that OpenCode adds after the plugin starts are not folded yet, because the plugin docs available today do not say whether re-reading the server list is safe. No savings are claimed for any of this.

## Recover output and check savings

Recovery works as with the other clients. Run these from the same workspace:

```sh
hypercomp show 0123456789ab --lines 2:41
hypercomp opencode stats
hypercomp opencode sessions
```

## Remove

```sh
hypercomp uninstall opencode
```

Uninstall deletes only a `hypercompact.js` that Hypercompact wrote. Reinstalling overwrites it, so put your own changes in a separate plugin file.

## Limitations

- Compaction applies after the tool runs. Unlike Codex, nothing wraps the command before it starts.
- Installing at both user and project scope runs the plugin twice. Pick one scope.
- The plugin forwards only `opencode` sessions started in the workspace where OpenCode runs. Events from another directory pass through unchanged.
