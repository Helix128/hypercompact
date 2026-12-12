package update

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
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
func (f fakeSource) Read(_ context.Context, u string, limit int64) ([]byte, error) {
	b, ok := f.files[u]
	if !ok {
		return nil, fmt.Errorf("404 %s", u)
	}
	if int64(len(b)) > limit {
		return nil, fmt.Errorf("download exceeds %d bytes: %s", limit, u)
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

func testKey(seed byte) ed25519.PrivateKey {
	return ed25519.NewKeyFromSeed(bytes.Repeat([]byte{seed}, ed25519.SeedSize))
}

func pub(k ed25519.PrivateKey) ed25519.PublicKey { return k.Public().(ed25519.PublicKey) }

func signHex(k ed25519.PrivateKey, msg []byte) []byte {
	return []byte(hex.EncodeToString(ed25519.Sign(k, msg)) + "\n")
}

var signer = testKey(1)

func testPlan(archive string) Plan {
	return Plan{Archive: archive, ArchiveURL: "a", ChecksumsURL: "c", SignatureURL: "s", Keys: []ed25519.PublicKey{pub(signer)}}
}

// withSig adds a valid signature for "c" unless the case supplies its own.
func withSig(files map[string][]byte) map[string][]byte {
	out := map[string][]byte{}
	for k, v := range files {
		out[k] = v
	}
	if _, ok := out["s"]; !ok && out["c"] != nil {
		out["s"] = signHex(signer, out["c"])
	}
	return out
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
		{name: "windows", version: "v1.2.3", goos: "windows", goarch: "amd64",
			wantVersion: "v1.2.3", wantArchiveURL: "https://x/rel/download/v1.2.3/hypercompact_windows_amd64.tar.gz"},
		{name: "unsupported os", channel: "stable", goos: "plan9", goarch: "amd64", wantErr: "unsupported platform"},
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
			if !strings.HasSuffix(p.ChecksumsURL, "/checksums.txt") || !strings.HasSuffix(p.SignatureURL, "/checksums.txt.sig") || len(p.Keys) == 0 {
				t.Fatalf("checksums url %q", p.ChecksumsURL)
			}
		})
	}
}

func TestApply(t *testing.T) {
	good := makeTarGz(t, entry{name: "hypercomp", body: "BIN"})
	plan := testPlan("hypercompact_linux_amd64.tar.gz")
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
			err := Apply(context.Background(), fakeSource{files: withSig(tt.files)}, plan, func(b Bundle) error {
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
	plan := testPlan("x.tar.gz")
	src := fakeSource{files: withSig(map[string][]byte{"c": []byte(sum(good) + " x.tar.gz"), "a": good})}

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
		case "/checksums.txt.sig":
			w.Write(signHex(signer, []byte(fmt.Sprintf("%s  %s\n", sum(good), archive))))
		case "/" + archive:
			w.Write(good)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	src := httpSource{srv.Client()}

	var got Bundle
	plan := Plan{Archive: archive, ArchiveURL: srv.URL + "/" + archive, ChecksumsURL: srv.URL + "/checksums.txt", SignatureURL: srv.URL + "/checksums.txt.sig", Keys: []ed25519.PublicKey{pub(signer)}}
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
	plan := testPlan("a.tar.gz")
	src := fakeSource{files: withSig(map[string][]byte{"c": []byte(sum(good) + "  a.tar.gz\n"), "a": good})}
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

func TestDefaultKeys(t *testing.T) {
	keys := DefaultKeys()
	if len(keys) == 0 || hex.EncodeToString(keys[0]) != "146f302a230c7d7ce5c063de35c8a679938dcb925a065ac73fcd54e8e4d65dfa" {
		t.Fatalf("keys = %x", keys)
	}
}

func TestApplySignature(t *testing.T) {
	good := makeTarGz(t, entry{name: "hypercomp", body: "BIN"})
	archive := "x.tar.gz"
	checks := []byte(sum(good) + "  " + archive + "\n")
	other := testKey(2)
	tampered := []byte(strings.Repeat("0", 64) + "  " + archive + "\n")
	for _, tt := range []struct {
		name    string
		sig     []byte // nil means missing
		checks  []byte
		keys    []ed25519.PublicKey
		wantErr string
	}{
		{name: "good", sig: signHex(signer, checks), keys: []ed25519.PublicKey{pub(signer)}},
		{name: "good, no trailing newline", sig: bytes.TrimSpace(signHex(signer, checks)), keys: []ed25519.PublicKey{pub(signer)}},
		{name: "multi-key: second matches", sig: signHex(other, checks), keys: []ed25519.PublicKey{pub(signer), pub(other)}},
		{name: "multi-key: first matches", sig: signHex(signer, checks), keys: []ed25519.PublicKey{pub(signer), pub(other)}},
		{name: "multi-key: none match", sig: signHex(testKey(3), checks), keys: []ed25519.PublicKey{pub(signer), pub(other)}, wantErr: "any trusted key"},
		{name: "missing", keys: []ed25519.PublicKey{pub(signer)}, wantErr: "signature download"},
		{name: "wrong key", sig: signHex(other, checks), keys: []ed25519.PublicKey{pub(signer)}, wantErr: "any trusted key"},
		{name: "tampered checksums", sig: signHex(signer, checks), checks: tampered, keys: []ed25519.PublicKey{pub(signer)}, wantErr: "any trusted key"},
		{name: "garbage", sig: []byte("not hex"), keys: []ed25519.PublicKey{pub(signer)}, wantErr: "hex-encoded"},
		{name: "short", sig: []byte("abcd"), keys: []ed25519.PublicKey{pub(signer)}, wantErr: "hex-encoded"},
		{name: "oversized", sig: bytes.Repeat([]byte("a"), maxSigBytes+1), keys: []ed25519.PublicKey{pub(signer)}, wantErr: "exceeds"},
		{name: "no trusted keys", sig: signHex(signer, checks), wantErr: "any trusted key"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			c := checks
			if tt.checks != nil {
				c = tt.checks
			}
			files := map[string][]byte{"c": c, "a": good}
			if tt.sig != nil {
				files["s"] = tt.sig
			}
			plan := testPlan(archive)
			plan.Keys = tt.keys
			installed := false
			err := Apply(context.Background(), fakeSource{files: files}, plan, func(Bundle) error { installed = true; return nil })
			if tt.wantErr == "" {
				if err != nil || !installed {
					t.Fatalf("err = %v installed = %v", err, installed)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) || installed {
				t.Fatalf("err = %v installed = %v, want %q", err, installed, tt.wantErr)
			}
		})
	}
}

// The signature must be checked before any hash is parsed.
func TestSignatureCheckedBeforeParsing(t *testing.T) {
	files := map[string][]byte{"c": []byte("zz  x.tar.gz\n"), "s": signHex(testKey(2), []byte("zz  x.tar.gz\n"))}
	err := Apply(context.Background(), fakeSource{files: files}, testPlan("x.tar.gz"), func(Bundle) error { return nil })
	if err == nil || !strings.Contains(err.Error(), "any trusted key") {
		t.Fatalf("err = %v", err)
	}
}

func TestApplyWindowsReleaseLayout(t *testing.T) {
	plan := testPlan("hypercompact_windows_arm64.tar.gz")
	for _, name := range []string{"./hypercomp.exe", "./hypercomp"} {
		archive := makeTarGz(t, entry{name: name, body: "MZbinary"},
			entry{name: "./LICENSE", body: "license"}, entry{name: "./README.md", body: "readme"})
		files := map[string][]byte{"c": []byte(sum(archive) + "  " + plan.Archive + "\n"), "a": archive}
		called := false
		err := Apply(context.Background(), fakeSource{files: withSig(files)}, plan, func(bundle Bundle) error {
			called = true
			if string(bundle.Binary) != "MZbinary" {
				t.Fatalf("unexpected bundle %q", bundle.Binary)
			}
			return nil
		})
		if name == "./hypercomp.exe" && (err != nil || !called) {
			t.Fatalf("Windows release was rejected: %v", err)
		}
		if name == "./hypercomp" && (err == nil || called) {
			t.Fatal("Linux executable accepted in Windows release")
		}
	}
}
