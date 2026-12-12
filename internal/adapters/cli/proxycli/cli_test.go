package proxycli

import (
	"bytes"
	"context"
	"path/filepath"
	"strings"
	"testing"

	"hypercompact/internal/adapters/protocol/responses"
)

func TestRunDispatch(t *testing.T) {
	tests := []struct {
		name    string
		args    []string
		wantErr string
		wantOut string
	}{
		{"no args prints help", nil, "", "reversible local compaction"},
		{"help flag", []string{"--help"}, "", "hypercomp codex"},
		{"unknown verb", []string{"bogus"}, "unknown command", ""},
		{"run without codex", []string{"run"}, "usage: hypercomp proxy run codex", ""},
		{"run wrong target", []string{"run", "other"}, "usage: hypercomp proxy run codex", ""},
		{"doctor bad arg", []string{"doctor", "x"}, "usage", ""},
		{"stats extra arg", []string{"stats", "a", "b"}, "usage", ""},
		{"report extra args", []string{"report", "a", "b"}, "usage", ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var out bytes.Buffer
			err := Run(context.Background(), tc.args, strings.NewReader(""), &out)
			if tc.wantErr == "" {
				if err != nil || !strings.Contains(out.String(), tc.wantOut) {
					t.Fatalf("err=%v out=%q", err, out.String())
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("err %v, want %q", err, tc.wantErr)
			}
		})
	}
}

func TestStateRoot(t *testing.T) {
	abs := t.TempDir()
	tests := []struct {
		name, hc, xdg, want string
		wantErr             bool
	}{
		{"explicit", abs, "", abs, false},
		{"relative rejected", "rel", "", "", true},
		{"xdg", "", abs, filepath.Join(abs, "hypercompact", "codex"), false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("HC_CODEX_STATE_DIR", tc.hc)
			t.Setenv("XDG_STATE_HOME", tc.xdg)
			got, err := stateRoot()
			if (err != nil) != tc.wantErr || got != tc.want {
				t.Fatalf("got %q err %v", got, err)
			}
		})
	}
}

func TestCheckConflictingCodexArgs(t *testing.T) {
	tests := []struct {
		name    string
		args    []string
		wantErr bool
	}{
		{"clean", []string{"exec", "hi"}, false},
		{"oss", []string{"--oss"}, true},
		{"local provider eq", []string{"--local-provider=x"}, true},
		{"-c provider", []string{"-c", "model_provider=foo"}, true},
		{"--config= provider", []string{"--config=model_providers.hc_proxy.base_url=x"}, true},
		{"-c= provider", []string{"-c=model_provider=x"}, true},
		{"-c other", []string{"-c", "model=gpt"}, false},
		{"after separator ignored", []string{"--", "--oss"}, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if err := checkConflictingCodexArgs(tc.args); (err != nil) != tc.wantErr {
				t.Fatalf("err %v, wantErr %v", err, tc.wantErr)
			}
		})
	}
}

func TestChildEnv(t *testing.T) {
	t.Setenv("MY_KEY", "secret")
	t.Setenv("HC_CODEX_RELAY_TOKEN", "old")
	env := childEnv("MY_KEY", "tok", "sid")
	joined := "\n" + strings.Join(env, "\n") + "\n"
	for _, want := range []string{"\nHC_CODEX_RELAY_TOKEN=tok\n", "\nHC_CODEX_SESSION=sid\n"} {
		if !strings.Contains(joined, want) {
			t.Errorf("missing %q", want)
		}
	}
	for _, bad := range []string{"MY_KEY=", "RELAY_TOKEN=old"} {
		if strings.Contains(joined, bad) {
			t.Errorf("leaked %q", bad)
		}
	}
}

func TestSessionCommandsErrors(t *testing.T) {
	t.Setenv("HC_CODEX_SESSION", "")
	t.Setenv("HC_CODEX_STATE_DIR", t.TempDir())
	tests := []struct {
		name string
		args []string
	}{
		{"show no id", []string{"show"}},
		{"stats no session", []string{"stats"}},
		{"stats missing session", []string{"stats", "--session", "nope"}},
		{"search missing session", []string{"search", "ref", "--session", "nope", "q"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if err := Run(context.Background(), tc.args, strings.NewReader(""), &bytes.Buffer{}); err == nil {
				t.Fatal("expected error")
			}
		})
	}
}

func TestReportStdin(t *testing.T) {
	t.Setenv("HC_CODEX_SESSION", "")
	var out bytes.Buffer
	in := strings.NewReader(`{"id":"resp_1","model":"m","status":"completed","usage":{"input_tokens":1,"output_tokens":2}}`)
	if err := Run(context.Background(), []string{"report"}, in, &out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), `"response_id":"resp_1"`) {
		t.Fatalf("out %q", out.String())
	}
	if err := Run(context.Background(), []string{"report"}, strings.NewReader(strings.Repeat("x", responses.MaxBytes+1)), &bytes.Buffer{}); err == nil {
		t.Fatal("expected size error")
	}
}

func TestReportRejectsMalformedStdin(t *testing.T) {
	t.Setenv("HC_CODEX_SESSION", "")
	var out bytes.Buffer
	if err := Run(context.Background(), []string{"report"}, strings.NewReader("not json"), &out); err == nil {
		t.Fatalf("expected error, out %q", out.String())
	}
}
