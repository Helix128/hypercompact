#!/bin/sh
# One-shot setup of release signing: uploads the ed25519 signing seed to the
# repository's GitHub Actions secrets as HYPERCOMPACT_SIGNING_SEED.
#
# Usage: scripts/setup-signing.sh [--seed-file PATH] [--yes]
#
# - Needs the GitHub CLI (`gh`), authenticated with a token that can write repo secrets.
# - Default seed file: ~/.config/hypercompact/release-signing.seed (created if missing).
# - The seed is passed to `gh` over stdin and is never printed or put in argv.
# - Refuses to upload a seed whose public key is not trusted by the updater,
#   because releases signed with it would fail verification for every user.
set -eu

SEED_FILE="${HOME}/.config/hypercompact/release-signing.seed"
ASSUME_YES=0
while [ $# -gt 0 ]; do
	case "$1" in
	--seed-file) SEED_FILE="${2:?--seed-file needs a path}"; shift 2 ;;
	--yes) ASSUME_YES=1; shift ;;
	-h | --help) sed -n '2,12p' "$0"; exit 0 ;;
	*) echo "unknown argument: $1" >&2; exit 2 ;;
	esac
done

cd "$(dirname "$0")/.."

command -v gh >/dev/null 2>&1 || { echo "error: gh (GitHub CLI) is not installed" >&2; exit 1; }
gh auth status >/dev/null 2>&1 || { echo "error: gh is not logged in; run: gh auth login" >&2; exit 1; }

REPO="$(gh repo view --json nameWithOwner -q .nameWithOwner 2>/dev/null || true)"
[ -n "$REPO" ] || { echo "error: cannot detect the GitHub repository from this checkout" >&2; exit 1; }

if go version >/dev/null 2>&1; then
	GO="go"
elif command -v mise >/dev/null 2>&1 && mise x go@1.24.13 -- go version >/dev/null 2>&1; then
	GO="mise x go@1.24.13 -- go"
else
	echo "error: go (or mise) is required to derive the public key" >&2
	exit 1
fi

if [ ! -f "$SEED_FILE" ]; then
	command -v openssl >/dev/null 2>&1 || { echo "error: no seed file and openssl is missing to create one" >&2; exit 1; }
	mkdir -p "$(dirname "$SEED_FILE")"
	( umask 077; openssl rand -hex 32 > "$SEED_FILE" )
	echo "created new seed at $SEED_FILE (back it up; it cannot be recovered)"
	echo "note: a new seed has a new public key; add it to the trusted keys in internal/application/update and scripts/install-release.sh before releasing."
fi
chmod 600 "$SEED_FILE"

SEED="$(tr -d ' \n\r\t' < "$SEED_FILE")"
case "$SEED" in
*[!0-9a-fA-F]*) echo "error: $SEED_FILE is not a 64-char hex seed" >&2; exit 1 ;;
esac
[ "${#SEED}" -eq 64 ] || { echo "error: $SEED_FILE is not a 64-char hex seed" >&2; exit 1; }

PUB="$(HYPERCOMPACT_SIGNING_SEED="$SEED" $GO run ./cmd/hypercomp-sign pubkey)"
if ! grep -rqi "$PUB" internal/application/update scripts/install-release.sh; then
	echo "error: public key $PUB is not in the updater's trusted list." >&2
	echo "Releases signed with this seed would be rejected by every client. Aborting." >&2
	exit 1
fi

echo "repository : $REPO"
echo "public key : $PUB (trusted by the updater)"
echo "secret     : HYPERCOMPACT_SIGNING_SEED (Actions, repository level)"
if [ "$ASSUME_YES" -ne 1 ]; then
	printf 'Upload the seed to %s now? [y/N] ' "$REPO"
	read -r ans
	case "$ans" in y | Y | yes) ;; *) echo "aborted"; exit 1 ;; esac
fi

printf '%s' "$SEED" | gh secret set HYPERCOMPACT_SIGNING_SEED --repo "$REPO" --app actions
unset SEED

if gh secret list --repo "$REPO" --app actions | grep -q '^HYPERCOMPACT_SIGNING_SEED'; then
	echo "ok: secret is set. The next tagged release will sign checksums.txt."
else
	echo "error: secret not visible after upload" >&2
	exit 1
fi
