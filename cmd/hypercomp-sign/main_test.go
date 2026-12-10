package main

import (
	"bytes"
	"crypto/ed25519"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const testSeed = "0101010101010101010101010101010101010101010101010101010101010101"

func TestSignRoundTrip(t *testing.T) {
	file := filepath.Join(t.TempDir(), "checksums.txt")
	data := []byte("abc  file.tar.gz\n")
	os.WriteFile(file, data, 0o600)
	var out bytes.Buffer
	if err := run([]string{"pubkey"}, testSeed, &out); err != nil {
		t.Fatal(err)
	}
	pub, err := hex.DecodeString(strings.TrimSpace(out.String()))
	if err != nil || len(pub) != ed25519.PublicKeySize {
		t.Fatalf("pubkey %q: %v", out.String(), err)
	}
	out.Reset()
	if err := run([]string{"sign", file}, testSeed, &out); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out.String(), testSeed) || out.Len() != 0 {
		t.Fatalf("unexpected output %q", out.String())
	}
	raw, _ := os.ReadFile(file + ".sig")
	sig, err := hex.DecodeString(strings.TrimSpace(string(raw)))
	if err != nil || !ed25519.Verify(pub, data, sig) || ed25519.Verify(pub, append(data, 'x'), sig) {
		t.Fatal("signature does not verify")
	}
}

func TestRunErrors(t *testing.T) {
	for name, tt := range map[string]struct {
		args []string
		seed string
	}{
		"no args":      {nil, testSeed},
		"unknown":      {[]string{"x"}, testSeed},
		"sign no arg":  {[]string{"sign"}, testSeed},
		"missing seed": {[]string{"pubkey"}, ""},
		"short seed":   {[]string{"pubkey"}, "abcd"},
		"missing file": {[]string{"sign", "/nonexistent/x"}, testSeed},
	} {
		t.Run(name, func(t *testing.T) {
			err := run(tt.args, tt.seed, &bytes.Buffer{})
			if err == nil || strings.Contains(err.Error(), testSeed) {
				t.Fatalf("err = %v", err)
			}
		})
	}
}
