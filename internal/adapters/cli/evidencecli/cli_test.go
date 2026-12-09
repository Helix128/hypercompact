package evidencecli

import (
	"bytes"
	"errors"
	"strings"
	"testing"
)

func TestRun(t *testing.T) {
	const text = "alpha\nbeta error\ngamma\n"
	errRead := errors.New("read failed")
	tests := []struct {
		name    string
		verb    string
		args    []string
		read    func(ref, session, agent string) (string, error)
		wantErr string
		wantOut string
	}{
		{"search ok", "search", []string{"r1", "beta"}, func(ref, s, a string) (string, error) {
			if ref != "r1" {
				t.Errorf("ref %q", ref)
			}
			return text, nil
		}, "", "beta"},
		{"search flags after positional", "search", []string{"r1", "--session", "s", "beta"}, func(ref, s, a string) (string, error) {
			if s != "s" {
				t.Errorf("session %q", s)
			}
			return text, nil
		}, "", "beta"},
		{"facts ok", "facts", []string{"r1"}, func(string, string, string) (string, error) { return text, nil }, "", ""},
		{"missing ref", "search", nil, nil, "usage: search", ""},
		{"too many args", "search", []string{"a", "b", "c"}, nil, "usage: search", ""},
		{"facts extra arg", "facts", []string{"a", "b"}, nil, "usage: facts", ""},
		{"unknown flag", "search", []string{"a", "--nope"}, nil, "nope", ""},
		{"reader error", "search", []string{"a", "q"}, func(string, string, string) (string, error) { return "", errRead }, "read failed", ""},
		{"bad regex", "search", []string{"a", "--regex", "("}, func(string, string, string) (string, error) { return text, nil }, "", ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var out bytes.Buffer
			err := Run(tc.verb, tc.args, &out, false, tc.read)
			if tc.name == "bad regex" {
				if err == nil {
					t.Fatal("expected error")
				}
				return
			}
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("err %v, want %q", err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(out.String(), tc.wantOut) || out.Len() == 0 {
				t.Fatalf("out %q", out.String())
			}
		})
	}
}

func TestRunWithDirAndAgent(t *testing.T) {
	var gotDir, gotAgent string
	read := func(dir, ref, s, agent string) (string, error) { gotDir, gotAgent = dir, agent; return "x\n", nil }
	var out bytes.Buffer
	if err := RunWithDir("facts", []string{"r", "--dir", "/w", "--agent", "ag"}, &out, true, read); err != nil {
		t.Fatal(err)
	}
	if gotDir != "/w" || gotAgent != "ag" {
		t.Fatalf("dir=%q agent=%q", gotDir, gotAgent)
	}
	if err := RunWithDir("facts", []string{"r", "--dir="}, &out, true, read); err == nil || !strings.Contains(err.Error(), "--dir") {
		t.Fatalf("err %v", err)
	}
}
