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
        Darwin)
            printf 'macOS is not supported yet: releases are Linux-only until 1.0\n' >&2
            return 1
            ;;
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
signature_url="$download_prefix/checksums.txt.sig"

# Trusted ed25519 public keys (hex), space separated. A signature valid under
# any of them is accepted (key rotation). Keep in sync with
# internal/application/update/update.go.
trusted_keys='146f302a230c7d7ce5c063de35c8a679938dcb925a065ac73fcd54e8e4d65dfa'
# Test-only override, honoured solely for loopback http base URLs so the
# environment alone cannot downgrade a real install.
if [ -n "${HYPERCOMPACT_TRUSTED_PUBKEYS:-}" ]; then
    case "$base_url" in
        http://127.0.0.1|http://127.0.0.1[:/]*|http://localhost|http://localhost[:/]*|http://\[::1\]|http://\[::1\][:/]*)
            trusted_keys=$(printf '%s' "$HYPERCOMPACT_TRUSTED_PUBKEYS" | tr ',' ' ')
            ;;
        *)
            printf '%s\n' 'Error: HYPERCOMPACT_TRUSTED_PUBKEYS is only allowed with a loopback http base URL.' >&2
            exit 1
            ;;
    esac
fi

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

# hex_to_file HEX FILE: write the bytes encoded by HEX (POSIX sh, no xxd).
hex_to_file() {
    hex=$1
    : > "$2"
    while [ -n "$hex" ]; do
        rest=${hex#??}
        pair=${hex%"$rest"}
        # shellcheck disable=SC2059
        printf "\\$(printf '%03o' "$((0x$pair))")" >> "$2"
        hex=$rest
    done
}

# verify_signature KEYHEX: succeed if openssl verifies checksums.txt.sig.
verify_signature() {
    hex_to_file "302a300506032b6570032100$1" "$staging/key.der" || return 1
    openssl pkeyutl -verify -pubin -inkey "$staging/key.der" -keyform DER \
        -rawin -in "$checksums_path" -sigfile "$staging/sig.bin" >/dev/null 2>&1
}

# Probe: can this openssl do raw ed25519 verification? Checked against the
# RFC 8032 test vector 1 (empty message). Old OpenSSL and LibreSSL fail it and
# fall back to checksum-only with a warning.
can_verify_signature() {
    command -v openssl >/dev/null 2>&1 || return 1
    hex_to_file '302a300506032b6570032100d75a980182b10ab7d54bfed3c964073a0ee172f3daa62325af021a68f707511a' "$staging/probe.der" || return 1
    hex_to_file 'e5564300c360ac729086e2cc806e828a84877f1eb8e5d974d873e065224901555fb8821590a33bacc61e39701cf9b46bd25bf5f0595bbe24655141438e7a100b' "$staging/probe.sig" || return 1
    : > "$staging/probe.msg"
    openssl pkeyutl -verify -pubin -inkey "$staging/probe.der" -keyform DER \
        -rawin -in "$staging/probe.msg" -sigfile "$staging/probe.sig" >/dev/null 2>&1
}

staging=$(mktemp -d "${TMPDIR:-/tmp}/hypercompact-install.XXXXXXXX")
trap 'rm -rf -- "$staging"' EXIT
trap 'exit 1' HUP INT TERM

archive_path="$staging/$archive"
checksums_path="$staging/checksums.txt"

download_file "$archive_url" "$archive_path"
download_file "$checksums_url" "$checksums_path"

if can_verify_signature; then
    download_file "$signature_url" "$staging/sig.hex" ||
        { printf '%s\n' 'Error: checksums.txt.sig could not be downloaded; refusing to install.' >&2; exit 1; }
    sig_hex=$(tr -d ' \t\r\n' < "$staging/sig.hex")
    case "$sig_hex" in
        *[!0-9a-fA-F]*|'') sig_hex= ;;
    esac
    if [ "${#sig_hex}" -ne 128 ]; then
        printf '%s\n' 'Error: checksums.txt.sig is not a 64-byte hex ed25519 signature.' >&2
        exit 1
    fi
    hex_to_file "$sig_hex" "$staging/sig.bin"
    verified=0
    for key in $trusted_keys; do
        if verify_signature "$key"; then
            verified=1
            break
        fi
    done
    if [ "$verified" -ne 1 ]; then
        printf '%s\n' 'Error: checksums.txt signature does not match any trusted key; refusing to install.' >&2
        exit 1
    fi
else
    printf '%s\n' 'Warning: openssl with ed25519 support not found; only the SHA-256 checksum was verified, not the release signature. Run "hypercomp update" afterwards, which verifies signatures.' >&2
fi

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
