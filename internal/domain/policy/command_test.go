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

func TestPersistentEffect(t *testing.T) {
	for cmd, want := range map[string]bool{
		"npm install":                 true,
		"npm ci":                      true,
		"pnpm add react":              true,
		"yarn":                        true,
		"python3 -m pip install -e .": true,
		"uv sync":                     true,
		"cargo build --release":       true,
		"cargo build -p core":         true,
		"go mod download":             true,
		"make":                        true,
		"docker build -t app .":       true,
		"git add -A":                  true,
		"git commit -m wip":           true,
		"CI=1 npm install":            true,
		"npm test":                    false,
		"go test ./...":               false,
		"cargo build --verbose":       false,
		"git commit -v -m wip":        false,
		"git add -n .":                false,
		"git diff":                    false,
		"git status":                  false,
		"cat package.json":            false,
		"sed -n 1,5p go.mod":          false,
		"npm install && npm test":     false,
		"npm install | tail -5":       false,
		"make test":                   false,
		"pip install $PKG":            false,
	} {
		if got := PersistentEffect(cmd); got != want {
			t.Errorf("PersistentEffect(%q) = %v, want %v", cmd, got, want)
		}
	}
}

func TestUnwrapCommand(t *testing.T) {
	direct := BuildWrappedCommand("/bin/hc-hooks", "claude", "s", "c", "compact", false, false, []string{"go", "test", "./..."})
	shell := BuildWrappedCommand("/bin/hc-hooks", "claude", "s", "c", "compact", false, true, []string{"echo 'hi' | wc -l"})
	for in, want := range map[string]string{
		direct:        "go test ./...",
		shell:         "echo 'hi' | wc -l",
		"npm install": "npm install",
	} {
		if got := UnwrapCommand(in); got != want {
			t.Errorf("UnwrapCommand(%q) = %q, want %q", in, got, want)
		}
	}
}
