package policy

import (
	"strings"
	"testing"
)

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

func TestPipedFiltersCompactWithoutOpeningFiles(t *testing.T) {
	for cmd, want := range map[string]bool{
		"npm test 2>&1 | tail -50":                  true,
		"npm test |& tail -n 50":                    true,
		"make | tail -n50":                          true,
		"make | tail -n +5":                         true,
		"make | tail --lines=50":                    true,
		"make | head -c 200":                        true,
		"make | head -20 | tail -n 5":               true,
		"make | cat":                                true,
		"make | cat -":                              true,
		"make | cat -A":                             true,
		"make | nl -ba":                             true,
		"make | nl -w 3 -s ': '":                    true,
		"make | sed -n '1,50p'":                     true,
		"make | sed -e 's/a b/c/g' -e '/^$/d'":      true,
		"make | sed -n '/FAIL (x)/,$p'":             true,
		`make | sed 's/\x1b\[[0-9;]*m//g'`:          true,
		"make | LC_ALL=C sed 's|a|b|'":              true,
		"make 2>&1 | tail -5 2>/dev/null":           true,
		"make | tee build.log | tail -5":            true,
		"make | grep 'a|tail x'":                    true,
		"make | tail -5 && make check | head":       true,
		"grep head src/main.go":                     true,
		"go test ./pkg/tail":                        true,
		"tail build.log":                            false,
		"make; tail build.log":                      false,
		"make && tail -5":                           false,
		"make || tail -5":                           false,
		"make & cat build.log":                      false,
		"cat a.txt | grep x":                        false,
		"make | tail -5 other.log":                  false,
		"make | cat - other.log":                    false,
		"make | head -n 5 -- other.log":             false,
		"make | tail -f":                            false,
		"make | tail +5":                            false,
		"make | tail < other.log":                   false,
		"make | tail -5 > out.log":                  false,
		"make >| tail":                              false,
		"sort < a.txt | head":                       false,
		"make | sed -n -f script":                   false,
		"make | sed -n 1p other.log":                false,
		"make | sed -e p other.log":                 false,
		"make | sed -i s/a/b/":                      false,
		"make | sed 'r other.log'":                  false,
		"make | sed '1e cat other.log'":             false,
		"make | sed 's/a/b/w out'":                  false,
		"make | sed -n":                             false,
		"make | nl other.log":                       false,
		"find . | xargs cat":                        false,
		"find . | xargs -n1 sed -n 1p":              false,
		"find . -exec cat {} +":                     false,
		"sh -c 'cat a.txt' | tail":                  false,
		"echo $(cat a.txt)":                         false,
		`echo "$(cat a.txt)" | head`:                false,
		"echo `cat a.txt`":                          false,
		"diff_ <(cat a.txt) | head":                 false,
		"(cat a.txt)":                               false,
		"(make; tail build.log)":                    false,
		"{ cat a.txt; }":                            false,
		"if true; then cat a.txt; fi":               false,
		"time cat a.txt":                            false,
		"make | sudo tail":                          false,
		"make | sed -ne 1,5p":                       true,
		`\cat a.txt`:                                false,
		`'cat' a.txt`:                               false,
		`A="b c" cat a.txt`:                         false,
		`make | A="x tail" tail`:                    true,
		`make | A="x tail"`:                         true,
		"make | tail -n 5 ''":                       false,
		"make |\ttail\t-5":                          true,
		"git diff | head":                           false,
		"git show HEAD | tail -5":                   false,
		"make -v -vv | tail; cargo test -vv | head": false,
	} {
		if got := CanCompactBashCommand(cmd); got != want {
			t.Errorf("CanCompactBashCommand(%q) = %v, want %v", cmd, got, want)
		}
		if _, _, useShell, ok := ShouldWrapCommand(cmd); ok != want || (ok && strings.Contains(cmd, "|") && !useShell) {
			t.Errorf("ShouldWrapCommand(%q) = shell %v ok %v, want ok %v", cmd, useShell, ok, want)
		}
		if strings.Contains(cmd, "|") && PersistentEffect(cmd) {
			t.Errorf("PersistentEffect(%q) = true, want false", cmd)
		}
	}
	for _, cmd := range []string{"npm install |& tail -5", "npm install & make"} {
		if PersistentEffect(cmd) {
			t.Errorf("PersistentEffect(%q) = true, want false", cmd)
		}
	}
}
