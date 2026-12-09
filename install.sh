#!/bin/sh
set -eu

if [ "${1:-}" = --help ] || [ "${1:-}" = -h ]; then
    printf '%s\n' 'Usage: ./install.sh [bin-directory] (default: ~/.local/bin)'
    exit
fi
if [ "$#" -gt 1 ]; then
    printf '%s\n' 'Usage: ./install.sh [bin-directory]' >&2
    exit 2
fi
command -v go >/dev/null || {
    printf '%s\n' 'Hypercompact needs Go 1.24 or newer to build. Install it from https://go.dev/dl/ and rerun ./install.sh.' >&2
    exit 1
}

source_dir=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
bin_dir=${1:-"$HOME/.local/bin"}
mkdir -p -- "$bin_dir"
bin_dir=$(CDPATH= cd -- "$bin_dir" && pwd)
staging=$(mktemp -d "$bin_dir/.hypercomp.XXXXXXXX")
trap 'rm -rf -- "$staging"' EXIT
trap 'exit 1' HUP INT TERM

version=$(git -C "$source_dir" describe --tags --always --dirty 2>/dev/null || printf 'dev')
(
    cd "$source_dir"
    go build -trimpath -ldflags="-X hypercompact/internal/adapters/cli/maincli.Version=$version" -o "$staging/hypercomp" ./cmd/hypercomp
)
chmod 755 "$staging/hypercomp"
mv -fT -- "$staging/hypercomp" "$bin_dir/hypercomp"
rm -f -- "$bin_dir/hc-proxy" "$bin_dir/hc-hooks" "$bin_dir/hc-claude"

printf 'Installed hypercomp in %s\n' "$bin_dir"
case :$PATH: in
    *:"$bin_dir":*) printf '%s\n' 'Start with hypercomp install' ;;
    *) printf 'Add %s to PATH, then run hypercomp install.\n' "$bin_dir" ;;
esac
