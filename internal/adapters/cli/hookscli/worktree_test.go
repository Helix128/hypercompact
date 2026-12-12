package hookscli

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"

	"hypercompact/internal/adapters/hookenv"
	"hypercompact/internal/adapters/protocol/agy"
	"hypercompact/internal/adapters/protocol/claude"
	"hypercompact/internal/adapters/protocol/codex"
	"hypercompact/internal/adapters/runner"
	session "hypercompact/internal/adapters/storage/fs"
	domain "hypercompact/internal/domain/session"
)

func cleanGitTestEnv() []string {
	var out []string
	for _, kv := range os.Environ() {
		k, _, ok := strings.Cut(kv, "=")
		if !ok || strings.HasPrefix(k, "GIT_") {
			continue
		}
		out = append(out, kv)
	}
	return out
}

func runGitCLI(t *testing.T, dir string, args ...string) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skipf("Git unavailable: %v", err)
	}
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	cmd.Env = cleanGitTestEnv()
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v in %s: %v\n%s", args, dir, err, string(out))
	}
}

func setupGitRepoAndWorktrees(t *testing.T) (repo, wt1, wt2 string) {
	t.Helper()
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	repo = filepath.Join(base, "repo")
	if err := os.MkdirAll(repo, 0755); err != nil {
		t.Fatal(err)
	}
	runGitCLI(t, repo, "init")
	if err := os.WriteFile(filepath.Join(repo, "file.txt"), []byte("hello\n"), 0644); err != nil {
		t.Fatal(err)
	}
	runGitCLI(t, repo, "add", "file.txt")
	runGitCLI(t, repo, "-c", "user.name=Test", "-c", "user.email=test@example.com", "commit", "-m", "initial")

	wt1 = filepath.Join(repo, ".hypercoop", "worktrees", "T001")
	wt2 = filepath.Join(repo, ".hypercoop", "worktrees", "T002")
	if err := os.MkdirAll(filepath.Dir(wt1), 0755); err != nil {
		t.Fatal(err)
	}
	runGitCLI(t, repo, "worktree", "add", "-b", "hc/t001", wt1)
	runGitCLI(t, repo, "worktree", "add", "-b", "hc/t002", wt2)
	return repo, wt1, wt2
}

func TestSameCwdWorktreeAndIsolation(t *testing.T) {
	repo, wt1, wt2 := setupGitRepoAndWorktrees(t)

	otherBase, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	otherRepo := filepath.Join(otherBase, "other")
	if err := os.MkdirAll(otherRepo, 0755); err != nil {
		t.Fatal(err)
	}
	runGitCLI(t, otherRepo, "init")
	plainA := t.TempDir()
	plainB := t.TempDir()

	origDir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chdir(origDir) }()

	// Main repo <-> worktree T001
	if err := os.Chdir(repo); err != nil {
		t.Fatal(err)
	}
	if !hookenv.SameCwd(wt1) {
		t.Fatalf("expected SameCwd(%q) == true from main repo %q", wt1, repo)
	}
	if hookenv.SameCwd(otherRepo) {
		t.Fatalf("expected SameCwd(%q) == false from unrelated repo %q", otherRepo, repo)
	}
	if hookenv.SameCwd(plainA) {
		t.Fatalf("expected SameCwd(%q) == false from repo %q", plainA, repo)
	}
	if hookenv.SameCwd("") || hookenv.SameCwd(filepath.Join(repo, "does-not-exist")) {
		t.Fatal("expected SameCwd to reject empty and missing paths")
	}

	// Worktree T001 <-> main repo and T002
	if err := os.Chdir(wt1); err != nil {
		t.Fatal(err)
	}
	if !hookenv.SameCwd(repo) {
		t.Fatalf("expected SameCwd(%q) == true from worktree %q", repo, wt1)
	}
	if !hookenv.SameCwd(wt2) {
		t.Fatalf("expected SameCwd(%q) == true from worktree %q", wt2, wt1)
	}
	if hookenv.SameCwd(otherRepo) {
		t.Fatalf("expected SameCwd(%q) == false from worktree %q", otherRepo, wt1)
	}

	// Non-git dirs remain strictly isolated.
	if err := os.Chdir(plainA); err != nil {
		t.Fatal(err)
	}
	if !hookenv.SameCwd(plainA) {
		t.Fatal("expected SameCwd(self) == true for non-git dir")
	}
	if hookenv.SameCwd(plainB) || hookenv.SameCwd(repo) {
		t.Fatal("expected SameCwd to isolate non-git dirs")
	}
}

func TestWorktreeHookRecordingAndRecoveryAcrossWorktreesAndRemoval(t *testing.T) {
	repo, wt1, wt2 := setupGitRepoAndWorktrees(t)

	otherBase, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	otherRepo := filepath.Join(otherBase, "other")
	if err := os.MkdirAll(otherRepo, 0755); err != nil {
		t.Fatal(err)
	}
	runGitCLI(t, otherRepo, "init")
	plainDir := t.TempDir()

	stateDir := filepath.Join(t.TempDir(), "state")
	t.Setenv("HC_HOOKS_STATE_DIR", stateDir)

	origDir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chdir(origDir) }()

	// Poison GIT_* env vars to verify git hook env never breaks workspace resolution.
	t.Setenv("GIT_DIR", filepath.Join(otherRepo, ".git"))
	t.Setenv("GIT_WORK_TREE", otherRepo)

	// 1. Record Claude PostToolUse inside wt1 (while process cwd is wt1).
	if err := os.Chdir(wt1); err != nil {
		t.Fatal(err)
	}
	orig1 := strings.Repeat("    Blocking waiting for file lock on build directory\n", 120) + "warning: t001_diagnostic\n"
	claudeIn1, _ := json.Marshal(map[string]any{
		"hook_event_name": "PostToolUse",
		"tool_name":       "Bash",
		"tool_use_id":     "call_t001",
		"session_id":      "shared_claude_sess",
		"cwd":             wt1,
		"tool_input":      map[string]any{"command": "cargo test"},
		"tool_response": map[string]any{
			"stdout":      orig1,
			"stderr":      "",
			"exitCode":    0,
			"interrupted": false,
		},
	})
	var claudeOut1 bytes.Buffer
	if err := claude.Handle("/usr/local/bin/hc-hooks", "compact", bytes.NewReader(claudeIn1), &claudeOut1); err != nil {
		t.Fatal(err)
	}
	m1 := regexp.MustCompile(`hypercomp show ([0-9a-f]{12})\]`).FindSubmatch(claudeOut1.Bytes())
	if len(m1) != 2 {
		t.Fatalf("missing recovery ref in T001 output: %s", claudeOut1.String())
	}
	ref1 := string(m1[1])

	// 2. Record exec output in wt2 with the same raw session key; verify distinct session IDs.
	if err := os.Chdir(wt2); err != nil {
		t.Fatal(err)
	}
	sidWT1 := domain.SessionIDForKey("claude", wt1, "shared_claude_sess")
	sidWT2 := domain.SessionIDForKey("claude", wt2, "shared_claude_sess")
	if sidWT1 == sidWT2 {
		t.Fatalf("expected distinct session IDs for wt1 and wt2, got %q", sidWT1)
	}

	binDir := t.TempDir()
	fakeCargo := filepath.Join(binDir, "cargo")
	if runtime.GOOS == "windows" {
		t.Log("POSIX external-command fixture skipped on Windows")
		return
	}
	script := "#!/bin/sh\ni=0; while [ $i -lt 120 ]; do printf '    Blocking waiting for file lock on build directory\\n'; i=$((i+1)); done\nprintf 'warning: t002_diagnostic\\n'\n"
	if err := os.WriteFile(fakeCargo, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))

	var execOut2, execErr2 bytes.Buffer
	if err := runner.Exec([]string{"--agent", "codex", "--session", sidWT2, "--call-id", "call_t002", "--mode", "compact", "--", fakeCargo, "test"}, &execOut2, &execErr2); err != nil {
		t.Fatal(err)
	}
	m2 := regexp.MustCompile(`hypercomp show ([0-9a-f]{12})\]`).FindSubmatch(execOut2.Bytes())
	if len(m2) != 2 {
		t.Fatalf("missing recovery ref in T002 exec output: %q", execOut2.String())
	}
	ref2 := string(m2[1])

	// Also verify AGY + Codex hooks resolve worktree cwd to main repo.
	agyIn, _ := json.Marshal(map[string]any{
		"hookEventName":  "PreToolUse",
		"conversationId": "agy_wt_conv",
		"cwd":            wt1,
		"toolCall": map[string]any{
			"id":   "toolu_agy_wt",
			"name": "run_command",
			"args": map[string]any{"CommandLine": "cargo test"},
		},
	})
	var agyOut bytes.Buffer
	if err := agy.Handle("/usr/local/bin/hc-hooks", "compact", bytes.NewReader(agyIn), &agyOut); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(agyOut.String(), "--agent 'agy'") {
		t.Fatalf("expected AGY hook to wrap cargo test in worktree: %s", agyOut.String())
	}

	// Cross-cwd Claude hook: process cwd is main repo while event.cwd is wt1.
	if err := os.Chdir(repo); err != nil {
		t.Fatal(err)
	}
	codexPre, _ := json.Marshal(map[string]any{
		"hook_event_name": "PreToolUse",
		"tool_name":       "Bash",
		"tool_use_id":     "cx_wt_1",
		"session_id":      "cx_sess_wt",
		"cwd":             wt1,
		"tool_input":      map[string]any{"command": "cargo test"},
	})
	var codexOut bytes.Buffer
	if err := codex.Handle("/usr/local/bin/hc-hooks", "compact", bytes.NewReader(codexPre), &codexOut); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(codexOut.String(), "updatedInput") {
		t.Fatalf("expected Codex hook from repo cwd to accept wt1 event.cwd: %s", codexOut.String())
	}

	// Reject event from unrelated repo even while process cwd is main repo.
	unrelatedEvent, _ := json.Marshal(map[string]any{
		"hook_event_name": "PreToolUse",
		"tool_name":       "Bash",
		"tool_use_id":     "cx_other",
		"session_id":      "cx_sess_other",
		"cwd":             otherRepo,
		"tool_input":      map[string]any{"command": "cargo test"},
	})
	codexOut.Reset()
	if err := codex.Handle("/usr/local/bin/hc-hooks", "compact", bytes.NewReader(unrelatedEvent), &codexOut); err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(codexOut.String()) != "{}" {
		t.Fatalf("expected neutral {} for unrelated repo event.cwd, got %s", codexOut.String())
	}

	// 3. Remove wt1 via git worktree remove!
	runGitCLI(t, repo, "worktree", "remove", "--force", wt1)

	// Recover T001 evidence from main repo root (cwd = repo) and from wt2 (cwd = wt2),
	// AND via explicit --dir from an unrelated cwd (origDir).
	for _, tc := range []struct {
		name    string
		cwd     string
		dirFlag string
	}{
		{"main_repo_cwd", repo, ""},
		{"wt2_cwd", wt2, ""},
		{"explicit_dir_main_repo", origDir, repo},
		{"explicit_dir_wt2", origDir, wt2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := os.Chdir(tc.cwd); err != nil {
				t.Fatal(err)
			}
			dirArgs := []string{}
			if tc.dirFlag != "" {
				dirArgs = []string{"--dir", tc.dirFlag}
			}

			// show
			var showOut bytes.Buffer
			if err := Run(context.Background(), append([]string{"show", ref1}, dirArgs...), nil, &showOut, nil); err != nil {
				t.Fatalf("show ref1 failed: %v", err)
			}
			if showOut.String() != orig1 {
				t.Fatalf("show ref1 mismatch")
			}

			// search
			var searchOut bytes.Buffer
			if err := Run(context.Background(), append(append([]string{"search", ref1}, dirArgs...), "--", "t001_diagnostic"), nil, &searchOut, nil); err != nil {
				t.Fatalf("search ref1 failed: %v", err)
			}
			if !strings.Contains(searchOut.String(), "t001_diagnostic") {
				t.Fatalf("search missing diagnostic: %s", searchOut.String())
			}

			// around
			var aroundOut bytes.Buffer
			if err := Run(context.Background(), append(append([]string{"around", ref2, "--context", "1"}, dirArgs...), "--", "t002_diagnostic"), nil, &aroundOut, nil); err != nil {
				t.Fatalf("around ref2 failed: %v", err)
			}
			if !strings.Contains(aroundOut.String(), "t002_diagnostic") {
				t.Fatalf("around missing diagnostic: %s", aroundOut.String())
			}

			// facts
			var factsOut bytes.Buffer
			if err := Run(context.Background(), append([]string{"facts", ref1}, dirArgs...), nil, &factsOut, nil); err != nil {
				t.Fatalf("facts ref1 failed: %v", err)
			}
			if !strings.Contains(factsOut.String(), `"lines":121`) {
				t.Fatalf("unexpected facts output: %s", factsOut.String())
			}

			// stats
			var statsOut bytes.Buffer
			if err := Run(context.Background(), append([]string{"stats"}, dirArgs...), nil, &statsOut, nil); err != nil {
				t.Fatalf("stats failed: %v", err)
			}
			var statsPayload struct {
				Sessions int `json:"sessions"`
			}
			if err := json.Unmarshal(statsOut.Bytes(), &statsPayload); err != nil || statsPayload.Sessions != 2 {
				t.Fatalf("expected 2 sessions in stats, got %s (err=%v)", statsOut.String(), err)
			}

			// sessions
			var sessOut bytes.Buffer
			if err := Run(context.Background(), append([]string{"sessions", "--json"}, dirArgs...), nil, &sessOut, nil); err != nil {
				t.Fatalf("sessions failed: %v", err)
			}
			var rows []struct {
				Agent string `json:"agent"`
				session.SessionSummary
			}
			if err := json.Unmarshal(sessOut.Bytes(), &rows); err != nil || len(rows) != 2 {
				t.Fatalf("expected 2 session rows, got %s (err=%v)", sessOut.String(), err)
			}
			if rows[0].ID == rows[1].ID {
				t.Fatalf("expected distinct session IDs, got %+v", rows)
			}
			for _, r := range rows {
				if r.Workspace != repo {
					t.Fatalf("expected session workspace %q, got %q", repo, r.Workspace)
				}
			}
		})
	}

	// 4. Verify unrelated git repo and non-git dir remain strictly isolated via --dir.
	for _, isolated := range []string{otherRepo, plainDir} {
		var out bytes.Buffer
		if err := Run(context.Background(), []string{"show", ref1, "--dir", isolated}, nil, &out, nil); err == nil {
			t.Fatalf("expected show --dir %s to fail for repoA ref", isolated)
		}
		if err := Run(context.Background(), []string{"search", ref1, "--dir", isolated, "--", "t001_diagnostic"}, nil, &out, nil); err == nil {
			t.Fatalf("expected search --dir %s to fail for repoA ref", isolated)
		}
		out.Reset()
		if err := Run(context.Background(), []string{"sessions", "--dir", isolated, "--json"}, nil, &out, nil); err != nil {
			t.Fatalf("sessions --dir %s failed: %v", isolated, err)
		}
		if strings.TrimSpace(out.String()) != "null" && strings.TrimSpace(out.String()) != "[]" {
			t.Fatalf("expected empty sessions for isolated dir %s, got %s", isolated, out.String())
		}
	}
}
