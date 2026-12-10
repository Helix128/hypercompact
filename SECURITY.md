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

### Authenticity: ed25519 signature

Every release publishes `checksums.txt.sig`: the hex-encoded (128 characters) ed25519 signature of the exact `checksums.txt` bytes. `hypercomp update` downloads it (1 KiB cap) and verifies it with `crypto/ed25519` against the trusted public keys embedded in `internal/application/update/update.go` **before** parsing any hash. A missing, malformed or invalid signature aborts the update with an error and nothing is installed. A signature valid under any listed key is accepted. The SHA-256 in the verified `checksums.txt` then authenticates the archive, so a tampered release origin can no longer substitute both files.

`scripts/install-release.sh` performs the same check when `openssl` supports raw ed25519 verification (`openssl pkeyutl -verify -rawin`, OpenSSL 3.x). On older OpenSSL, LibreSSL (stock macOS) or no openssl, it prints a warning and verifies the checksum only, so the installer never fails just because of an old toolchain. This is a deliberate tradeoff: on those hosts the first install has the weaker integrity-only guarantee; run `hypercomp update` afterwards, which always verifies the signature.

Test-only key override: `HYPERCOMPACT_TRUSTED_PUBKEYS` (comma-separated hex public keys) replaces the embedded list, but only when the releases API and base URLs are loopback http (`localhost`, `127.0.0.1`, `::1`). With any https or non-loopback URL the variable is rejected with an error, so setting an environment variable alone cannot downgrade a production update.

Private key handling: the signing seed lives only in the `HYPERCOMPACT_SIGNING_SEED` GitHub Actions secret (and the maintainer's offline backup). It is never committed to the repo, and `cmd/hypercomp-sign` never prints it. The release workflow fails if the secret is missing.

Key rotation: generate a new seed, derive its public key with `HYPERCOMPACT_SIGNING_SEED=<seed> hypercomp-sign pubkey`, and add it to `trustedKeyHex` in `update.go` and `trusted_keys` in `install-release.sh` (keeping the old key). Release signed with the old key so existing installs learn the new key; once installs have updated, switch the secret to the new seed and later drop the old key. Rotation is never silent: clients trust only keys shipped in a binary or script they already verified.

Key loss or compromise: if the seed is lost, no further releases can be signed with a trusted key; existing installs cannot accept a release signed by a new key because they do not know it. Users must reinstall manually (`scripts/install-release.sh` from a trusted copy of the repo, verifying the new key out of band) after a release of a binary that embeds the new key. A compromised seed is the same recovery plus revoking the old key in that release and rotating the secret. Keep an offline backup of the seed to avoid the lost-key case.

Bootstrap caveat: installs made before the signing key existed have no embedded key and cannot verify signatures, so they need one manual update (re-run the install script, or download a signed release) to a version that embeds the key. Until then they only have the checksum-level protection described above.

Remaining limit: signature verification trusts the keys compiled into the running binary (or the install script you fetched). An attacker who can alter the install script itself, or an already-installed binary, is out of scope.

---

## Reporting a vulnerability

This repository doesn't document a private reporting channel or a security response policy yet. Please don't post exploit details or sensitive data in a public issue. Contact the maintainer privately first to agree on a channel.
