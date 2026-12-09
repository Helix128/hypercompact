#!/bin/sh
set -eu

usage() {
    printf '%s\n' 'Usage: install-release.sh [--dry-run] [--help]'
}

dry_run=0
while [ "$#" -gt 0 ]; do
    case "$1" in
        --dry-run)
            dry_run=1
            ;;
        -h|--help)
            usage
            exit 0
            ;;
        *)
            usage >&2
            exit 2
            ;;
    esac
    shift
done

detect_os() {
    case "$(uname -s)" in
        Linux) printf '%s\n' 'linux' ;;
        Darwin) printf '%s\n' 'darwin' ;;
        *)
            printf 'Unsupported OS: %s\n' "$(uname -s)" >&2
            return 1
            ;;
    esac
}

detect_arch() {
    case "$(uname -m)" in
        x86_64|amd64) printf '%s\n' 'amd64' ;;
        aarch64|arm64) printf '%s\n' 'arm64' ;;
        *)
            printf 'Unsupported architecture: %s\n' "$(uname -m)" >&2
            return 1
            ;;
    esac
}

os=$(detect_os)
arch=$(detect_arch)

version=${HYPERCOMPACT_VERSION:-latest}
install_dir=${HYPERCOMPACT_INSTALL_DIR:-"$HOME/.local/bin"}
base_url=${HYPERCOMPACT_BASE_URL:-https://github.com/Helix128/hypercompact/releases}
base_url=${base_url%/}

archive="hypercompact_${os}_${arch}.tar.gz"
if [ "$version" = "latest" ]; then
    download_prefix="$base_url/latest/download"
else
    download_prefix="$base_url/download/$version"
fi

archive_url="$download_prefix/$archive"
checksums_url="$download_prefix/checksums.txt"

if [ "$dry_run" -eq 1 ]; then
    printf 'OS: %s\n' "$os"
    printf 'Arch: %s\n' "$arch"
    printf 'Version: %s\n' "$version"
    printf 'Archive URL: %s\n' "$archive_url"
    printf 'Checksums URL: %s\n' "$checksums_url"
    printf 'Install dir: %s\n' "$install_dir"
    exit 0
fi

download_file() {
    url=$1
    dest=$2
    if command -v curl >/dev/null 2>&1; then
        curl -fsSL -o "$dest" "$url"
    elif command -v wget >/dev/null 2>&1; then
        wget -qO "$dest" "$url"
    else
        printf '%s\n' 'Error: curl or wget is required to download release artifacts.' >&2
        return 1
    fi
}

sha256_file() {
    target=$1
    if command -v sha256sum >/dev/null 2>&1; then
        sha256sum "$target" | awk '{print $1}'
    elif command -v shasum >/dev/null 2>&1; then
        shasum -a 256 "$target" | awk '{print $1}'
    else
        printf '%s\n' 'Error: sha256sum or shasum is required to verify checksums.' >&2
        return 1
    fi
}

staging=$(mktemp -d "${TMPDIR:-/tmp}/hypercompact-install.XXXXXXXX")
trap 'rm -rf -- "$staging"' EXIT
trap 'exit 1' HUP INT TERM

archive_path="$staging/$archive"
checksums_path="$staging/checksums.txt"

download_file "$archive_url" "$archive_path"
download_file "$checksums_url" "$checksums_path"

expected_sum=$(awk -v name="$archive" '
    NF >= 2 {
        file = $2
        sub(/^\*/, "", file)
        sub(/^\.\//, "", file)
        if (file == name) {
            print tolower($1)
            exit 0
        }
    }
' "$checksums_path")

if [ -z "$expected_sum" ]; then
    printf 'Error: %s not found in checksums.txt\n' "$archive" >&2
    exit 1
fi

actual_sum=$(sha256_file "$archive_path" | tr '[:upper:]' '[:lower:]')
if [ "$actual_sum" != "$expected_sum" ]; then
    printf 'Error: checksum mismatch for %s (expected %s, got %s)\n' "$archive" "$expected_sum" "$actual_sum" >&2
    exit 1
fi

extract_dir="$staging/extract"
mkdir -p -- "$extract_dir"
tar -xzf "$archive_path" -C "$extract_dir"

find_binary() {
    bin_name=$1
    if [ -f "$extract_dir/$bin_name" ]; then
        printf '%s\n' "$extract_dir/$bin_name"
        return 0
    fi
    found=$(find "$extract_dir" -maxdepth 2 -type f -name "$bin_name" | head -n 1)
    if [ -n "$found" ]; then
        printf '%s\n' "$found"
        return 0
    fi
    printf 'Error: %s missing from archive %s\n' "$bin_name" "$archive" >&2
    return 1
}

mkdir -p -- "$install_dir"
src=$(find_binary hypercomp)
chmod 755 "$src"
cp "$src" "$install_dir/hypercomp.tmp.$$"
chmod 755 "$install_dir/hypercomp.tmp.$$"
mv -f "$install_dir/hypercomp.tmp.$$" "$install_dir/hypercomp"
rm -f -- "$install_dir/hc-hooks" "$install_dir/hc-proxy" "$install_dir/hc-claude"

printf 'Installed hypercomp in %s\n' "$install_dir"

if [ -z "${HYPERCOMPACT_SKIP_SETUP:-}" ]; then
    "$install_dir/hypercomp" install ||
        printf '%s\n' 'Hook setup failed; run: hypercomp install' >&2
fi
