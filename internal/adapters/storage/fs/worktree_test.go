package fs

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"

	domain "hypercompact/internal/domain/session"
)

func runGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skipf("Git unavailable: %v", err)
	}
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	cmd.Env = cleanGitEnv()
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v in %s failed: %v\n%s", args, dir, err, string(out))
	}
	return strings.TrimSpace(string(out))
}

func initTestRepoWithWorktrees(t *testing.T) (repo, wt1, wt2 string) {
	t.Helper()
	base := t.TempDir()
	// Canonicalize base to match EvalSymlinks on systems with symlinked /tmp.
	canonBase, err := filepath.EvalSymlinks(base)
	if err != nil {
		t.Fatal(err)
	}
	repo = filepath.Join(canonBase, "repo")
	if err := os.MkdirAll(repo, 0755); err != nil {
		t.Fatal(err)
	}
	runGit(t, repo, "init")
	if err := os.WriteFile(filepath.Join(repo, "README.md"), []byte("init\n"), 0644); err != nil {
		t.Fatal(err)
	}
	runGit(t, repo, "add", "README.md")
	runGit(t, repo, "-c", "user.name=Test", "-c", "user.email=test@example.com", "commit", "-m", "init")

	wt1 = filepath.Join(repo, ".hypercoop", "worktrees", "T001")
	wt2 = filepath.Join(repo, ".hypercoop", "worktrees", "T002")
	if err := os.MkdirAll(filepath.Dir(wt1), 0755); err != nil {
		t.Fatal(err)
	}
	runGit(t, repo, "worktree", "add", "-b", "hc/t001", wt1)
	runGit(t, repo, "worktree", "add", "-b", "hc/t002", wt2)
	return repo, wt1, wt2
}

func TestWorkspaceKeyNormalizationAndGitEnvIsolation(t *testing.T) {
	repo, wt1, wt2 := initTestRepoWithWorktrees(t)
	sub := filepath.Join(wt1, "nested", "dir")
	if err := os.MkdirAll(sub, 0755); err != nil {
		t.Fatal(err)
	}

	// Second unrelated repo + bare repo + plain non-git dir.
	otherRepo := filepath.Join(t.TempDir(), "other")
	if err := os.MkdirAll(otherRepo, 0755); err != nil {
		t.Fatal(err)
	}
	runGit(t, otherRepo, "init")
	otherCanon, err := canonical(otherRepo)
	if err != nil {
		t.Fatal(err)
	}

	bareRepo := filepath.Join(t.TempDir(), "bare.git")
	if err := os.MkdirAll(bareRepo, 0755); err != nil {
		t.Fatal(err)
	}
	runGit(t, bareRepo, "init", "--bare")
	bareCanon, err := canonical(bareRepo)
	if err != nil {
		t.Fatal(err)
	}

	plainDir := t.TempDir()
	plainCanon, err := canonical(plainDir)
	if err != nil {
		t.Fatal(err)
	}

	// Poison GIT_* environment variables (simulating git pre-commit hook execution).
	t.Setenv("GIT_DIR", filepath.Join(otherCanon, ".git"))
	t.Setenv("GIT_WORK_TREE", otherCanon)
	t.Setenv("GIT_COMMON_DIR", filepath.Join(otherCanon, ".git"))
	t.Setenv("GIT_INDEX_FILE", filepath.Join(otherCanon, ".git", "index"))
	t.Setenv("GIT_OBJECT_DIRECTORY", filepath.Join(otherCanon, ".git", "objects"))
	t.Setenv("GIT_ALTERNATE_OBJECT_DIRECTORIES", filepath.Join(otherCanon, ".git", "objects"))

	for _, dir := range []string{repo, wt1, wt2, sub} {
		got, err := workspaceKey(dir)
		if err != nil {
			t.Fatalf("workspaceKey(%q): %v", dir, err)
		}
		if got != repo {
			t.Fatalf("workspaceKey(%q) = %q, want %q", dir, got, repo)
		}
	}

	// Symlink to worktree must also resolve to canonical main repo root.
	symLink := filepath.Join(t.TempDir(), "wt1-link")
	if err := os.Symlink(wt1, symLink); err != nil {
		if runtime.GOOS == "windows" {
			t.Skipf("symlink privilege unavailable: %v", err)
		}
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Remove(symLink) })
	if got, err := workspaceKey(symLink); err != nil || got != repo {
		t.Fatalf("workspaceKey(symlink %q) = %q, err=%v, want %q", symLink, got, err, repo)
	}

	if got, err := workspaceKey(otherRepo); err != nil || got != otherCanon {
		t.Fatalf("workspaceKey(otherRepo) = %q, err=%v, want %q", got, err, otherCanon)
	}
	if got, err := workspaceKey(bareRepo); err != nil || got != bareCanon {
		t.Fatalf("workspaceKey(bareRepo) = %q, err=%v, want %q", got, err, bareCanon)
	}
	if got, err := workspaceKey(plainDir); err != nil || got != plainCanon {
		t.Fatalf("workspaceKey(plainDir) = %q, err=%v, want %q", got, err, plainCanon)
	}
}

func TestWorktreeSessionsRecoverAfterRemovalAndStayIsolated(t *testing.T) {
	repo, wt1, wt2 := initTestRepoWithWorktrees(t)
	root := filepath.Join(t.TempDir(), "store")

	otherRepo := filepath.Join(t.TempDir(), "other-repo")
	if err := os.MkdirAll(otherRepo, 0755); err != nil {
		t.Fatal(err)
	}
	runGit(t, otherRepo, "init")
	plainDir := t.TempDir()

	// Parallel workers in T001 and T002 get distinct session IDs even with identical session key.
	sid1 := domain.SessionIDForKey("claude", wt1, "shared-sess")
	sid2 := domain.SessionIDForKey("claude", wt2, "shared-sess")
	if sid1 == sid2 {
		t.Fatalf("expected distinct session IDs for separate worktrees, both got %q", sid1)
	}

	orig1 := strings.Repeat(cargoProgress, 100) + "warning: wt1_evidence_sentinel\n"
	orig2 := strings.Repeat(cargoProgress, 100) + "warning: wt2_evidence_sentinel\n"

	// Open and write concurrently from both worktrees with zero lock contention.
	var ref1, ref2 string
	var wg sync.WaitGroup
	errs := make(chan error, 2)
	wg.Add(2)
	go func() {
		defer wg.Done()
		s, err := OpenOrCreate(root, wt1, sid1, "claude|compact", "hc-hooks show")
		if err != nil {
			errs <- err
			return
		}
		s.UseShortRefs()
		if _, err := s.Project("call_1", orig1); err != nil {
			_ = s.Close()
			errs <- err
			return
		}
		refs, err := s.RecentRefs(1)
		if err != nil || len(refs) != 1 {
			_ = s.Close()
			errs <- err
			return
		}
		ref1 = refs[0]
		errs <- s.Close()
	}()
	go func() {
		defer wg.Done()
		s, err := OpenOrCreate(root, wt2, sid2, "claude|compact", "hc-hooks show")
		if err != nil {
			errs <- err
			return
		}
		s.UseShortRefs()
		if _, err := s.Project("call_2", orig2); err != nil {
			_ = s.Close()
			errs <- err
			return
		}
		refs, err := s.RecentRefs(1)
		if err != nil || len(refs) != 1 {
			_ = s.Close()
			errs <- err
			return
		}
		ref2 = refs[0]
		errs <- s.Close()
	}()
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent worktree session error: %v", err)
		}
	}

	// Verify stored workspace normalized to main repo root.
	list, err := ListSessions(root, repo)
	if err != nil || len(list) != 2 {
		t.Fatalf("ListSessions(repo) = %+v, err=%v (want 2 sessions)", list, err)
	}
	for _, item := range list {
		if item.Workspace != repo {
			t.Fatalf("stored Workspace = %q, want normalized main repo %q", item.Workspace, repo)
		}
	}

	// Recover from main repo root and from sibling worktree.
	for _, queryDir := range []string{repo, wt2} {
		got1, gotSID1, err := FindByRef(root, queryDir, ref1)
		if err != nil || gotSID1 != sid1 || got1 != orig1 {
			t.Fatalf("FindByRef(ref1 from %s) failed: err=%v sid=%q", queryDir, err, gotSID1)
		}
		got2, gotSID2, err := FindByRef(root, queryDir, ref2)
		if err != nil || gotSID2 != sid2 || got2 != orig2 {
			t.Fatalf("FindByRef(ref2 from %s) failed: err=%v sid=%q", queryDir, err, gotSID2)
		}
	}

	// Remove T001 worktree via git worktree remove, then verify recovery still succeeds from main repo and wt2.
	runGit(t, repo, "worktree", "remove", "--force", wt1)
	if _, err := os.Stat(wt1); !os.IsNotExist(err) {
		t.Fatalf("expected %s to be removed", wt1)
	}
	for _, queryDir := range []string{repo, wt2} {
		got1, gotSID1, err := FindByRef(root, queryDir, ref1)
		if err != nil || gotSID1 != sid1 || got1 != orig1 {
			t.Fatalf("post-removal FindByRef(ref1 from %s) failed: err=%v sid=%q", queryDir, err, gotSID1)
		}
		ro, err := OpenReadOnly(root, queryDir, sid1)
		if err != nil {
			t.Fatalf("post-removal OpenReadOnly from %s failed: %v", queryDir, err)
		}
		shown, err := ro.Show(ref1)
		_ = ro.Close()
		if err != nil || shown != orig1 {
			t.Fatalf("post-removal ro.Show from %s failed: %v", queryDir, err)
		}
	}

	// Unrelated git repo and non-git dir remain strictly isolated.
	for _, isolated := range []string{otherRepo, plainDir} {
		if _, _, err := FindByRef(root, isolated, ref1); err == nil {
			t.Fatalf("expected FindByRef from isolated dir %s to fail", isolated)
		}
		if _, err := OpenReadOnly(root, isolated, sid1); err == nil {
			t.Fatalf("expected OpenReadOnly from isolated dir %s to fail", isolated)
		}
		isoList, err := ListSessions(root, isolated)
		if err != nil || len(isoList) != 0 {
			t.Fatalf("expected 0 sessions in isolated dir %s, got %+v err=%v", isolated, isoList, err)
		}
	}
}
