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
	"path"
	"strings"
)

const (
	maxArchiveBytes = 64 << 20
	maxBundleBytes  = 128 << 20
)

type Source interface {
	LatestNightly(context.Context) (string, error)
	Read(context.Context, string, int64) ([]byte, error)
}

type Plan struct {
	Version, Archive, ArchiveURL, ChecksumsURL string
}

type Bundle struct {
	Launcher, Hooks, Proxy []byte
}

func Resolve(ctx context.Context, source Source, channel, version, baseURL, goos, goarch string) (Plan, error) {
	if (goos != "linux" && goos != "darwin") || (goarch != "amd64" && goarch != "arm64") {
		return Plan{}, fmt.Errorf("unsupported platform %s/%s", goos, goarch)
	}
	switch channel {
	case "stable":
		version = "latest"
	case "nightly":
		var err error
		version, err = source.LatestNightly(ctx)
		if err != nil {
			return Plan{}, err
		}
	}
	if version == "." || version == ".." || version == "" {
		return Plan{}, fmt.Errorf("invalid release tag %q", version)
	}
	baseURL = strings.TrimRight(baseURL, "/")
	prefix := baseURL + "/download/" + url.PathEscape(version)
	if version == "latest" {
		prefix = baseURL + "/latest/download"
	}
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
	files := map[string]*[]byte{"hypercomp": &bundle.Launcher, "hc-hooks": &bundle.Hooks, "hc-proxy": &bundle.Proxy}
	for {
		header, err := reader.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return Bundle{}, err
		}
		name := path.Clean(header.Name)
		contents, wanted := files[path.Base(name)]
		if !wanted {
			continue
		}
		// Only the three known filenames are written to disk by the installer.
		if path.IsAbs(name) || name == ".." || strings.HasPrefix(name, "../") ||
			strings.Count(name, "/") > 1 || header.Typeflag != tar.TypeReg || *contents != nil || header.Size <= 0 {
			return Bundle{}, fmt.Errorf("invalid archive entry %q", header.Name)
		}
		*contents, err = io.ReadAll(reader)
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
	for _, name := range []string{"hypercomp", "hc-hooks", "hc-proxy"} {
		if len(*files[name]) == 0 {
			return Bundle{}, fmt.Errorf("%s missing from release archive", name)
		}
	}
	return bundle, nil
}
