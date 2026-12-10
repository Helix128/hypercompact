package update

import (
	"archive/tar"
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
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
)

type Source interface {
	LatestNightly(context.Context) (string, error)
	LatestStable(context.Context) (string, error)
	Read(context.Context, string, int64) ([]byte, error)
}

type Plan struct {
	Version, Archive, ArchiveURL, ChecksumsURL string
}

type Bundle struct {
	Binary []byte
}

func Resolve(ctx context.Context, source Source, channel, version, baseURL, goos, goarch string) (Plan, error) {
	if (goos != "linux" && goos != "darwin") || (goarch != "amd64" && goarch != "arm64") {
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
	return Plan{Version: version, Archive: archive, ArchiveURL: prefix + "/" + archive, ChecksumsURL: prefix + "/checksums.txt"}, nil
}

func Apply(ctx context.Context, source Source, plan Plan, install func(Bundle) error) error {
	checksums, err := source.Read(ctx, plan.ChecksumsURL, 64<<10)
	if err != nil {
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
	bundle, err := unpack(archive)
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

func unpack(archive []byte) (Bundle, error) {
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
		// Only the exact hypercomp entry is accepted (the release tars "."), so
		// traversal, nested, absolute and symlink entries are all rejected.
		if header.Typeflag == tar.TypeDir && (header.Name == "./" || header.Name == ".") {
			continue
		}
		if (header.Name != "hypercomp" && header.Name != "./hypercomp") ||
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
