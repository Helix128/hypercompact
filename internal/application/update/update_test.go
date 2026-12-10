package update

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type fakeSource struct {
	nightly     string
	nightlyErr  error
	stable      string
	stableCalls *int
	files       map[string][]byte
}

func (f fakeSource) LatestNightly(context.Context) (string, error) { return f.nightly, f.nightlyErr }
func (f fakeSource) LatestStable(context.Context) (string, error) {
	if f.stableCalls != nil {
		*f.stableCalls++
	}
	return f.stable, nil
}
func (f fakeSource) Read(_ context.Context, u string, _ int64) ([]byte, error) {
	b, ok := f.files[u]
	if !ok {
		return nil, fmt.Errorf("404 %s", u)
	}
	return b, nil
}

type entry struct {
	name string
	typ  byte
	body string
}

func makeTarGz(t *testing.T, entries ...entry) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for _, e := range entries {
		typ := e.typ
		if typ == 0 {
			typ = tar.TypeReg
		}
		h := &tar.Header{Name: e.name, Typeflag: typ, Mode: 0o755, Size: int64(len(e.body))}
		if typ != tar.TypeReg {
			h.Size = 0
			h.Linkname = "x"
		}
		if err := tw.WriteHeader(h); err != nil {
			t.Fatal(err)
		}
		if typ == tar.TypeReg {
			tw.Write([]byte(e.body))
		}
	}
	tw.Close()
	gz.Close()
	return buf.Bytes()
}

func sum(b []byte) string { d := sha256.Sum256(b); return fmt.Sprintf("%x", d) }

func TestResolve(t *testing.T) {
	ctx := context.Background()
	tests := []struct {
		name                           string
		channel, version, goos, goarch string
		src                            fakeSource
		wantArchiveURL                 string
		wantVersion                    string
		wantErr                        string
	}{
		{name: "stable", channel: "stable", version: "ignored", goos: "linux", goarch: "amd64", src: fakeSource{stable: "v9.9.9"},
			wantVersion: "v9.9.9", wantArchiveURL: "https://x/rel/download/v9.9.9/hypercompact_linux_amd64.tar.gz"},
		{name: "latest version resolved to tag", version: "latest", goos: "linux", goarch: "amd64", src: fakeSource{stable: "v1.0.0"},
			wantVersion: "v1.0.0", wantArchiveURL: "https://x/rel/download/v1.0.0/hypercompact_linux_amd64.tar.gz"},
		{name: "nightly", channel: "nightly", goos: "darwin", goarch: "arm64", src: fakeSource{nightly: "nightly-1"},
			wantVersion: "nightly-1", wantArchiveURL: "https://x/rel/download/nightly-1/hypercompact_darwin_arm64.tar.gz"},
		{name: "pinned version", channel: "", version: "v1.2.3", goos: "linux", goarch: "arm64",
			wantVersion: "v1.2.3", wantArchiveURL: "https://x/rel/download/v1.2.3/hypercompact_linux_arm64.tar.gz"},
		{name: "unsupported os", channel: "stable", goos: "windows", goarch: "amd64", wantErr: "unsupported platform"},
		{name: "unsupported arch", channel: "stable", goos: "linux", goarch: "386", wantErr: "unsupported platform"},
		{name: "nightly lookup fails", channel: "nightly", goos: "linux", goarch: "amd64", src: fakeSource{nightlyErr: errors.New("down")}, wantErr: "down"},
		{name: "empty tag", channel: "", version: "", goos: "linux", goarch: "amd64", wantErr: "invalid release tag"},
		{name: "dotdot tag", channel: "", version: "..", goos: "linux", goarch: "amd64", wantErr: "invalid release tag"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p, err := Resolve(ctx, tt.src, tt.channel, tt.version, "https://x/rel/", tt.goos, tt.goarch)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("err = %v, want %q", err, tt.wantErr)
				}
				return
			}
			if err != nil || p.Version != tt.wantVersion || p.ArchiveURL != tt.wantArchiveURL {
				t.Fatalf("got (%+v, %v)", p, err)
			}
			if !strings.HasSuffix(p.ChecksumsURL, "/checksums.txt") {
				t.Fatalf("checksums url %q", p.ChecksumsURL)
			}
		})
	}
}

func TestApply(t *testing.T) {
	good := makeTarGz(t, entry{name: "hypercomp", body: "BIN"})
	plan := Plan{Archive: "hypercompact_linux_amd64.tar.gz", ArchiveURL: "a", ChecksumsURL: "c"}
	checks := func(h, name string) []byte { return []byte(h + "  " + name + "\n") }
	wrongSum := strings.Repeat("0", 64)

	tests := []struct {
		name    string
		files   map[string][]byte
		wantErr string
		wantBin string
	}{
		{name: "success", files: map[string][]byte{"c": checks(sum(good), plan.Archive), "a": good}, wantBin: "BIN"},
		{name: "success star and dot prefix", files: map[string][]byte{"c": checks(sum(good), "*"+plan.Archive), "a": good}, wantBin: "BIN"},
		{name: "checksum mismatch", files: map[string][]byte{"c": checks(wrongSum, plan.Archive), "a": good}, wantErr: "checksum mismatch"},
		{name: "missing asset in checksums", files: map[string][]byte{"c": checks(sum(good), "other.tar.gz"), "a": good}, wantErr: "not found in checksums.txt"},
		{name: "invalid digest", files: map[string][]byte{"c": checks("zz", plan.Archive), "a": good}, wantErr: "invalid SHA-256"},
		{name: "checksums download fails", files: map[string][]byte{"a": good}, wantErr: "404"},
		{name: "archive download fails", files: map[string][]byte{"c": checks(sum(good), plan.Archive)}, wantErr: "404"},
		{name: "not gzip", files: func() map[string][]byte {
			b := []byte("garbage")
			return map[string][]byte{"c": checks(sum(b), plan.Archive), "a": b}
		}(), wantErr: "EOF"},
	}
	badBundles := map[string][]entry{
		"binary missing":   {{name: "./", typ: tar.TypeDir}},
		"extra entry":      {{name: "README", body: "x"}},
		"nested":           {{name: "x/hypercomp", body: "x"}},
		"nested dotdot":    {{name: "x/../hypercomp", body: "x"}},
		"path traversal":   {{name: "../hypercomp", body: "x"}},
		"absolute path":    {{name: "/hypercomp", body: "x"}},
		"too deep":         {{name: "a/b/hypercomp", body: "x"}},
		"symlink entry":    {{name: "hypercomp", typ: tar.TypeSymlink}},
		"duplicate binary": {{name: "hypercomp", body: "x"}, {name: "hypercomp", body: "y"}},
		"empty binary":     {{name: "hypercomp", body: ""}},
	}
	bundleErr := map[string]string{"binary missing": "missing from release archive"}
	for n, entry := range map[string]string{
		"extra entry":      "README",
		"nested":           "x/hypercomp",
		"nested dotdot":    "x/../hypercomp",
		"path traversal":   "../hypercomp",
		"absolute path":    "/hypercomp",
		"too deep":         "a/b/hypercomp",
		"symlink entry":    "hypercomp",
		"duplicate binary": "hypercomp",
		"empty binary":     "hypercomp",
	} {
		bundleErr[n] = fmt.Sprintf("invalid archive entry %q", entry)
	}
	for name, es := range badBundles {
		b := makeTarGz(t, es...)
		tests = append(tests, struct {
			name    string
			files   map[string][]byte
			wantErr string
			wantBin string
		}{name: "invalid bundle: " + name, files: map[string][]byte{"c": checks(sum(b), plan.Archive), "a": b}, wantErr: bundleErr[name]})
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got Bundle
			installed := false
			err := Apply(context.Background(), fakeSource{files: tt.files}, plan, func(b Bundle) error {
				installed, got = true, b
				return nil
			})
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("err = %v, want %q", err, tt.wantErr)
				}
				if installed {
					t.Fatal("install must not run on failure")
				}
				return
			}
			if err != nil || !installed || string(got.Binary) != tt.wantBin {
				t.Fatalf("got (%q, installed=%v, %v)", got.Binary, installed, err)
			}
		})
	}
}

func TestApplyInstallErrorAndCancel(t *testing.T) {
	good := makeTarGz(t, entry{name: "hypercomp", body: "BIN"})
	plan := Plan{Archive: "x.tar.gz", ArchiveURL: "a", ChecksumsURL: "c"}
	src := fakeSource{files: map[string][]byte{"c": []byte(sum(good) + " x.tar.gz"), "a": good}}

	want := errors.New("disk full")
	if err := Apply(context.Background(), src, plan, func(Bundle) error { return want }); err != want {
		t.Fatalf("err = %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := Apply(ctx, src, plan, func(Bundle) error { t.Fatal("installed"); return nil }); !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v", err)
	}
}

// httpSource exercises Apply end to end against a local httptest server.
type httpSource struct{ c *http.Client }

func (httpSource) LatestNightly(context.Context) (string, error) { return "", nil }
func (httpSource) LatestStable(context.Context) (string, error)  { return "", nil }
func (h httpSource) Read(ctx context.Context, u string, max int64) ([]byte, error) {
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	resp, err := h.c.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("status %d", resp.StatusCode)
	}
	var buf bytes.Buffer
	_, err = buf.ReadFrom(http.MaxBytesReader(nil, resp.Body, max))
	return buf.Bytes(), err
}

func TestApplyHTTP(t *testing.T) {
	good := makeTarGz(t, entry{name: "hypercomp", body: "BIN"})
	archive := "hypercompact_linux_amd64.tar.gz"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/checksums.txt":
			fmt.Fprintf(w, "%s  %s\n", sum(good), archive)
		case "/" + archive:
			w.Write(good)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	src := httpSource{srv.Client()}

	var got Bundle
	plan := Plan{Archive: archive, ArchiveURL: srv.URL + "/" + archive, ChecksumsURL: srv.URL + "/checksums.txt"}
	if err := Apply(context.Background(), src, plan, func(b Bundle) error { got = b; return nil }); err != nil || string(got.Binary) != "BIN" {
		t.Fatalf("got (%q, %v)", got.Binary, err)
	}
	plan.ArchiveURL = srv.URL + "/missing"
	if err := Apply(context.Background(), src, plan, func(Bundle) error { return nil }); err == nil || !strings.Contains(err.Error(), "404") {
		t.Fatalf("err = %v", err)
	}
}

func TestApplyAcceptsDotSlashEntry(t *testing.T) {
	good := makeTarGz(t, entry{name: "./", typ: tar.TypeDir}, entry{name: "./hypercomp", body: "BIN"})
	plan := Plan{Archive: "a.tar.gz", ArchiveURL: "a", ChecksumsURL: "c"}
	src := fakeSource{files: map[string][]byte{"c": []byte(sum(good) + "  a.tar.gz\n"), "a": good}}
	var got Bundle
	if err := Apply(context.Background(), src, plan, func(b Bundle) error { got = b; return nil }); err != nil || string(got.Binary) != "BIN" {
		t.Fatalf("got (%q, %v)", got.Binary, err)
	}
}

// Both asset URLs must carry the one tag resolved up front (no "latest" race).
func TestResolveLatestPinsTagOnce(t *testing.T) {
	n := 0
	p, err := Resolve(context.Background(), fakeSource{stable: "v2", stableCalls: &n}, "stable", "", "https://x/rel", "linux", "amd64")
	if err != nil || n != 1 || strings.Contains(p.ArchiveURL, "latest") || strings.Contains(p.ChecksumsURL, "latest") ||
		!strings.Contains(p.ChecksumsURL, "/download/v2/") || !strings.Contains(p.ArchiveURL, "/download/v2/") {
		t.Fatalf("got (%+v, %v, calls=%d)", p, err, n)
	}
}
