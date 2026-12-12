package update

import (
	"archive/tar"
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/url"
	"strings"
)

const (
	maxArchiveBytes = 64 << 20
	maxBundleBytes  = 128 << 20
	maxSigBytes     = 1 << 10
)

// trustedKeyHex lists the ed25519 public keys (hex, 32 bytes) that may sign
// checksums.txt. A signature valid under ANY entry is accepted, which allows
// key rotation: ship a release trusting old+new keys, then sign with the new one.
var trustedKeyHex = []string{
	"146f302a230c7d7ce5c063de35c8a679938dcb925a065ac73fcd54e8e4d65dfa",
}

// DefaultKeys returns the embedded trusted public keys.
func DefaultKeys() []ed25519.PublicKey {
	keys, err := ParseKeys(strings.Join(trustedKeyHex, ","))
	if err != nil {
		panic(err) // embedded constants are covered by a unit test
	}
	return keys
}

// ParseKeys parses comma-separated hex ed25519 public keys.
func ParseKeys(csv string) ([]ed25519.PublicKey, error) {
	var keys []ed25519.PublicKey
	for _, h := range strings.Split(csv, ",") {
		raw, err := hex.DecodeString(strings.TrimSpace(h))
		if err != nil || len(raw) != ed25519.PublicKeySize {
			return nil, fmt.Errorf("invalid ed25519 public key %q", h)
		}
		keys = append(keys, ed25519.PublicKey(raw))
	}
	return keys, nil
}

// verifySignature checks a hex-encoded ed25519 signature of the exact
// checksums bytes against every trusted key.
func verifySignature(checksums, sigHex []byte, keys []ed25519.PublicKey) error {
	sig, err := hex.DecodeString(strings.TrimSpace(string(sigHex)))
	if err != nil || len(sig) != ed25519.SignatureSize {
		return fmt.Errorf("checksums.txt.sig is not a hex-encoded %d-byte ed25519 signature", ed25519.SignatureSize)
	}
	for _, key := range keys {
		if ed25519.Verify(key, checksums, sig) {
			return nil
		}
	}
	return fmt.Errorf("checksums.txt signature does not match any trusted key")
}

type Source interface {
	LatestNightly(context.Context) (string, error)
	LatestStable(context.Context) (string, error)
	Read(context.Context, string, int64) ([]byte, error)
}

type Plan struct {
	Version, Archive, ArchiveURL, ChecksumsURL, SignatureURL string
	// Keys are the trusted signing keys; Apply fails closed when empty.
	Keys []ed25519.PublicKey
}

type Bundle struct {
	Binary []byte
}

func Resolve(ctx context.Context, source Source, channel, version, baseURL, goos, goarch string) (Plan, error) {
	if (goos != "linux" && goos != "darwin" && goos != "windows") || (goarch != "amd64" && goarch != "arm64") {
		return Plan{}, fmt.Errorf("unsupported platform %s/%s", goos, goarch)
	}
	if channel == "stable" {
		version = "latest"
	}
	// Resolve the tag once so checksums.txt and the archive come from the same release.
	var err error
	switch {
	case channel == "nightly":
		version, err = source.LatestNightly(ctx)
	case version == "latest":
		version, err = source.LatestStable(ctx)
	}
	if err != nil {
		return Plan{}, err
	}
	if version == "." || version == ".." || version == "" {
		return Plan{}, fmt.Errorf("invalid release tag %q", version)
	}
	baseURL = strings.TrimRight(baseURL, "/")
	prefix := baseURL + "/download/" + url.PathEscape(version)
	archive := fmt.Sprintf("hypercompact_%s_%s.tar.gz", goos, goarch)
	return Plan{Version: version, Archive: archive, ArchiveURL: prefix + "/" + archive, ChecksumsURL: prefix + "/checksums.txt", SignatureURL: prefix + "/checksums.txt.sig", Keys: DefaultKeys()}, nil
}

func Apply(ctx context.Context, source Source, plan Plan, install func(Bundle) error) error {
	checksums, err := source.Read(ctx, plan.ChecksumsURL, 64<<10)
	if err != nil {
		return err
	}
	sig, err := source.Read(ctx, plan.SignatureURL, maxSigBytes)
	if err != nil {
		return fmt.Errorf("signature download: %w", err)
	}
	if err := verifySignature(checksums, sig, plan.Keys); err != nil {
		return err
	}
	expected, err := checksumFor(checksums, plan.Archive)
	if err != nil {
		return err
	}
	archive, err := source.Read(ctx, plan.ArchiveURL, maxArchiveBytes)
	if err != nil {
		return err
	}
	digest := sha256.Sum256(archive)
	if !bytes.Equal(digest[:], expected) {
		return fmt.Errorf("checksum mismatch for %s (expected %x, got %x)", plan.Archive, expected, digest)
	}
	executable := "hypercomp"
	if strings.HasPrefix(plan.Archive, "hypercompact_windows_") {
		executable += ".exe"
	}
	bundle, err := unpack(archive, executable)
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return install(bundle)
}

func checksumFor(checksums []byte, archive string) ([]byte, error) {
	scanner := bufio.NewScanner(bytes.NewReader(checksums))
	for scanner.Scan() {
		fields := strings.Fields(scanner.Text())
		if len(fields) < 2 || strings.TrimPrefix(strings.TrimPrefix(fields[1], "*"), "./") != archive {
			continue
		}
		digest, err := hex.DecodeString(fields[0])
		if err != nil || len(digest) != sha256.Size {
			return nil, fmt.Errorf("invalid SHA-256 for %s", archive)
		}
		return digest, nil
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}
	return nil, fmt.Errorf("%s not found in checksums.txt", archive)
}

func unpack(archive []byte, executable string) (Bundle, error) {
	stream, err := gzip.NewReader(bytes.NewReader(archive))
	if err != nil {
		return Bundle{}, err
	}
	defer stream.Close()
	input := &io.LimitedReader{R: stream, N: maxBundleBytes + 1}
	reader := tar.NewReader(input)
	var bundle Bundle
	for {
		header, err := reader.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return Bundle{}, err
		}
		// Only top-level regular files from the release layout are accepted.
		// Documentation is never extracted.
		if header.Typeflag == tar.TypeDir && (header.Name == "./" || header.Name == ".") {
			continue
		}
		name := strings.TrimPrefix(header.Name, "./")
		if (name == "LICENSE" || name == "README.md") && header.Typeflag == tar.TypeReg {
			continue
		}
		if name != executable ||
			header.Typeflag != tar.TypeReg || bundle.Binary != nil || header.Size <= 0 {
			return Bundle{}, fmt.Errorf("invalid archive entry %q", header.Name)
		}
		bundle.Binary, err = io.ReadAll(reader)
		if err != nil {
			return Bundle{}, err
		}
	}
	// Read through the gzip trailer so its integrity checks run.
	if _, err := io.Copy(io.Discard, input); err != nil {
		return Bundle{}, err
	}
	if input.N <= 0 {
		return Bundle{}, fmt.Errorf("unpacked release exceeds %d bytes", maxBundleBytes)
	}
	if len(bundle.Binary) == 0 {
		return Bundle{}, fmt.Errorf("hypercomp missing from release archive")
	}
	return bundle, nil
}
