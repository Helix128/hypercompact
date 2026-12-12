package hookscli

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"hypercompact/internal/adapters/release"
)

func TestSelfTargetResolvesSymlinkAndRename(t *testing.T) {
	root := t.TempDir()
	real := filepath.Join(root, "real", "hc-renamed")
	os.MkdirAll(filepath.Dir(real), 0755)
	os.WriteFile(real, []byte("x"), 0755)
	link := filepath.Join(root, "bin-link")
	if err := os.Symlink(real, link); err != nil {
		if runtime.GOOS == "windows" {
			t.Skipf("symlink unavailable: %v", err)
		}
		t.Fatal(err)
	}
	dir, name, err := selfTarget(func() (string, error) { return link, nil })
	want, _ := filepath.EvalSymlinks(filepath.Dir(real))
	if err != nil || dir != want || name != "hc-renamed" {
		t.Fatalf("got (%q, %q, %v)", dir, name, err)
	}
}

func TestUpdateInstallsSignedRelease(t *testing.T) {
	version := "v1.2.3"
	archiveName := "hypercompact_" + runtime.GOOS + "_" + runtime.GOARCH + ".tar.gz"
	binary := []byte("\x7fELFfixture")
	switch runtime.GOOS {
	case "windows":
		binary = []byte("MZfixture")
	case "darwin":
		binary = []byte("\xcf\xfa\xed\xfefixture")
	}
	var archive bytes.Buffer
	gz := gzip.NewWriter(&archive)
	tarball := tar.NewWriter(gz)
	if err := tarball.WriteHeader(&tar.Header{Name: "./" + release.ExecutableName(), Mode: 0755, Size: int64(len(binary))}); err != nil {
		t.Fatal(err)
	}
	if _, err := tarball.Write(binary); err != nil {
		t.Fatal(err)
	}
	if err := tarball.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	checksums := fmt.Appendf(nil, "%x  %s\n", sha256.Sum256(archive.Bytes()), archiveName)
	key := ed25519.NewKeyFromSeed(make([]byte, ed25519.SeedSize))
	files := map[string][]byte{
		archiveName:         archive.Bytes(),
		"checksums.txt":     checksums,
		"checksums.txt.sig": []byte(hex.EncodeToString(ed25519.Sign(key, checksums))),
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name, ok := strings.CutPrefix(r.URL.Path, "/download/"+version+"/")
		if body, found := files[name]; ok && found {
			_, _ = w.Write(body)
			return
		}
		http.NotFound(w, r)
	}))
	defer server.Close()

	t.Setenv("HYPERCOMPACT_RELEASES_API_URL", server.URL)
	t.Setenv("HYPERCOMPACT_BASE_URL", server.URL)
	t.Setenv("HYPERCOMPACT_TRUSTED_PUBKEYS", hex.EncodeToString(key.Public().(ed25519.PublicKey)))
	dir := filepath.Join(t.TempDir(), "bin with spaces")
	if err := updateCmd(t.Context(), []string{"--version", version, "--dir", dir}, io.Discard, io.Discard); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(filepath.Join(dir, release.ExecutableName()))
	if err != nil || !bytes.Equal(got, binary) {
		t.Fatalf("signed binary was not installed: %v", err)
	}
}
