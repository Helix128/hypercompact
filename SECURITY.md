# Security

Hypercompact stores original tool output locally so it can be recovered after compaction. Treat that state as potentially sensitive: it may contain source code, command output, paths, or other data printed by tools.

## Local state protections

Hook state uses `$HC_HOOKS_STATE_DIR` when set, or `$XDG_STATE_HOME/hypercompact/hooks`. Codex relay state uses `$HC_CODEX_STATE_DIR` when set, or `$XDG_STATE_HOME/hypercompact/codex` (with the usual `$HOME/.local/state` fallback when `XDG_STATE_HOME` is unset).

The store creates private directories with mode `0700` and files with mode `0600`, checks ownership and permissions, opens state and lock files without following symlinks, and uses a nonblocking file lock to prevent concurrent session writers. It enforces a 64 MiB quota per session and removes closed sessions after 24 hours. State is scoped to a canonical workspace path and includes saved originals and replay decisions.

To remove saved originals immediately, stop processes using Hypercompact and delete the relevant session directory under the configured state root. Session IDs are 32 lowercase hexadecimal characters. Deleting state prevents recovery of its saved output. The normal expiry cleanup removes old sessions.

## Compaction and failure behavior

Hook output is considered for compaction only when it is valid UTF-8 and between 4 KiB and 1 MiB, and the deterministic view saves at least 512 bytes and 20 percent. The command policy excludes nonzero exits, interactive commands and TTY tools, heredocs, background commands, multiline commands, sensitive inspection commands such as `git diff` and `git show`, direct file display commands such as `cat`, `head`, `tail`, and `sed`, and commands mentioning `hc-hooks`, `hypercomp`, or `hc-proxy`.

When `hc-hooks exec` cannot persist state, it fails open and returns the literal output. In API relay mode, loss or mismatch of transformed session state fails closed with HTTP 409 before the request is forwarded.

## API relay boundary

`hc-proxy` defaults to `https://api.openai.com/v1`. Its upstream URL validation permits HTTPS only for `api.openai.com` and HTTP only for loopback hosts. The local relay binds to `127.0.0.1` on an operating-system assigned port and uses a random bearer token for local requests. Do not expose the relay or its token to untrusted processes.

## Reporting a vulnerability

This repository does not currently document a private vulnerability reporting channel or a security response policy. Avoid posting exploit details or sensitive data in a public issue. Contact the repository maintainer privately to arrange a reporting channel before sharing those details.
