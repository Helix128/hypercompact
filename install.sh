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

(
    cd "$source_dir"
    go build -trimpath -o "$staging/hc-proxy" ./cmd/hc-proxy
    go build -trimpath -o "$staging/hc-hooks" ./cmd/hc-hooks
)
version=$(git -C "$source_dir" describe --tags --always --dirty 2>/dev/null || printf 'dev')
awk -v v="$version" 'BEGIN{done=0} !done && /^VERSION=/{print "VERSION=\"" v "\""; done=1; next} {print}' "$source_dir/hypercomp" > "$staging/hypercomp"
chmod 755 "$staging/hypercomp"
mv -fT -- "$staging/hc-proxy" "$bin_dir/hc-proxy"
mv -fT -- "$staging/hc-hooks" "$bin_dir/hc-hooks"
mv -fT -- "$staging/hypercomp" "$bin_dir/hypercomp"
rm -f -- "$bin_dir/hc-claude"

printf 'Installed hypercomp, hc-proxy, and hc-hooks in %s\n' "$bin_dir"
case :$PATH: in
    *:"$bin_dir":*) printf '%s\n' 'Start with hypercomp hooks install all' ;;
    *) printf 'Add %s to PATH, then run hypercomp hooks install all.\n' "$bin_dir" ;;
esac
