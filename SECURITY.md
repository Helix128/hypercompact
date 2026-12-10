# Security

Hypercompact stores the original tool output on your machine so it can be recovered after compaction.

> [!WARNING]
> Treat that local state as sensitive. It can contain source code, command output, paths and anything else a tool printed.

---

## Local state

| Setting | Value |
| --- | --- |
| Hook state directory | `$HC_HOOKS_STATE_DIR`, or `$XDG_STATE_HOME/hypercompact/hooks` |
| Codex relay state directory | `$HC_CODEX_STATE_DIR`, or `$XDG_STATE_HOME/hypercompact/codex` |
| Fallback when `XDG_STATE_HOME` is unset | `$HOME/.local/state` |
| Permissions | Directories `0700`, files `0600` |
| Quota | 64 MiB per session |
| Retention | Closed sessions are removed after 24 hours |

The store also checks ownership and permissions, opens state and lock files without following symlinks, and takes a nonblocking file lock so two writers can't touch a session at once. State is scoped to a canonical workspace path and includes the saved originals and replay decisions.

### Deleting saved output

Stop any process that uses Hypercompact, then delete the session directory under the state root. Session IDs are 32 lowercase hexadecimal characters. Once deleted, that output can no longer be recovered. Normal expiry removes old sessions on its own.

---

## Compaction and failure behavior

Hook output is a candidate for compaction only when all of these hold:

- It is valid UTF-8 and between 4 KiB and 1 MiB.
- The deterministic view saves at least 512 bytes and 20 percent.
- The command policy allows it.

The policy excludes:

- interactive commands and TTY tools;
- heredocs, background commands and multiline commands;
- sensitive inspection commands such as `git diff` and `git show`;
- direct file display commands such as `cat`, `head`, `tail` and `sed`;
- commands that mention `hypercomp` (or the legacy `hc-hooks` and `hc-proxy` names).

A command that exits nonzero is not excluded outright. It gets the failing-test view, which folds only passing test lines and keeps every failure and stack trace.

If `hypercomp exec` can't persist state, it fails open and returns the literal output. In API relay mode the opposite applies: if the transformed session state is lost or doesn't match, the relay fails closed with HTTP 409 before anything is forwarded.

---

## API relay boundary

`hypercomp proxy` (and `hypercomp codex`) defaults to `https://api.openai.com/v1`. Upstream URL validation allows HTTPS only for `api.openai.com` and HTTP only for loopback hosts.

The local relay binds to `127.0.0.1` on a port the operating system picks, and uses a random bearer token for local requests. Don't expose the relay or its token to untrusted processes.

---

## Self-update trust model

`hypercomp update` resolves the release tag once (including `latest` and the nightly channel) and downloads `checksums.txt` and the archive from that same tag. Both URLs must use https (plain http only for loopback). Redirects are limited to five hops, must stay on https, and drop credentials when the host changes. The archive may contain only the exact `hypercomp` entry (as `hypercomp` or `./hypercomp`); traversal, nested, absolute and symlink entries are rejected. The update replaces the real executable (symlinks resolved), or `--dir`/`hypercomp`.

Limit: the SHA-256 in `checksums.txt` gives integrity, not authenticity. It is fetched from the same origin as the archive, so an attacker who controls the release or the download host can replace both. Release signing (for example Sigstore or minisign) is not implemented. Treat the https connection to the release host as the trust anchor.

---

## Reporting a vulnerability

This repository doesn't document a private reporting channel or a security response policy yet. Please don't post exploit details or sensitive data in a public issue. Contact the maintainer privately first to agree on a channel.
