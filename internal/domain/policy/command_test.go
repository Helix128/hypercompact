package policy

import "testing"

func TestRawOutputFlagsBypassCompaction(t *testing.T) {
	bypassCases := []string{
		"cargo test -- --nocapture",
		"cargo test -- --show-output",
		"cargo build --verbose",
		"cargo test -vv",
		"pytest -vv",
		"pytest -vvv",
		"pytest -s",
		"pytest --capture=no",
		"python3 -m pytest -vv",
		"python3 -m pytest --verbose",
		"npm test -- --verbose",
		"go test -v -vv ./...",
		"cd sub && cargo test -- --nocapture",
		"RUST_BACKTRACE=1 cargo test -- --nocapture",
		// Existing bypasses must stay intact.
		"git diff",
		"git show HEAD",
		"cat main.go",
		"head -n 20 main.go",
	}

	for _, cmd := range bypassCases {
		if CanCompactBashCommand(cmd) {
			t.Errorf("CanCompactBashCommand(%q) = true, want false", cmd)
		}
		if _, _, _, ok := ShouldWrapCommand(cmd); ok {
			t.Errorf("ShouldWrapCommand(%q) ok = true, want false", cmd)
		}
	}
}

func TestStandardTestAndBuildCommandsStillCompact(t *testing.T) {
	allowCases := []string{
		"go test ./...",
		"go test -v ./internal/...",
		"go build ./...",
		"cargo test",
		"cargo build --release",
		"pytest -q",
		"python3 -m pytest tests/",
		"npm test",
		"vitest run",
		"git status",
		"git log -n 10",
		"rg TODO internal/",
	}

	for _, cmd := range allowCases {
		if !CanCompactBashCommand(cmd) {
			t.Errorf("CanCompactBashCommand(%q) = false, want true", cmd)
		}
		if _, _, _, ok := ShouldWrapCommand(cmd); !ok {
			t.Errorf("ShouldWrapCommand(%q) ok = false, want true", cmd)
		}
	}
}
