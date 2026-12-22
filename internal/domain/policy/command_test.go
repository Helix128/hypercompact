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

func TestTrailingFilter(t *testing.T) {
	for cmd, want := range map[string]bool{
		"npm test 2>&1 | tail -50":            true,
		"npm test |& tail -n 50":              true,
		"make | tail":                         true,
		"make | head -n50":                    true,
		"make | tail -n +5":                   true,
		"make | head -c 200":                  true,
		"make |\ttail\t--lines=5":             true,
		"make | head -20 | tail -n 5":         true,
		"make | tee build.log | tail -5":      true,
		`sh -c "echo head"`:                   true,
		"grep head $(pwd)/x":                  true,
		"tail build.log":                      false,
		"| tail":                              false,
		"make || tail -5":                     false,
		`make \| tail`:                        true,
		"make >| tail":                        false,
		"make; tail build.log":                false,
		"make | tail -f":                      false,
		"make | tail -5 other.log":            false,
		"make | tail < other.log":             false,
		"make | tail -5 > out.log":            false,
		"make | tail -5 2>&1":                 false,
		"make | tail -5 | grep x":             false,
		"cat a.txt | grep x":                  false,
		"cat a.txt | head":                    false,
		"git diff | head":                     false,
		"git -C . diff | head":                false,
		"git --no-pager show | head":          false,
		"make | sed p -e p":                   false,
		"2>&1 cat f | head":                   false,
		"{\tcat f;} | head":                   false,
		"case a in a) cat f;; esac | head":    false,
		"setsid cat f | head":                 false,
		"busybox cat f | head":                false,
		"fd -x cat | head":                    false,
		"cat -- -f":                           false,
		`A=x\ y cat f | head`:                 false,
		`\cat f | head`:                       false,
		`sh -c "cat f" | head`:                false,
		"echo $(cat f) | tail":                false,
		"cargo test -- --nocapture | tail -5": false,
		"hypercomp show x | tail":             false,
		"make & | tail -f":                    false,
	} {
		if got := CanCompactBashCommand(cmd); got != want {
			t.Errorf("CanCompactBashCommand(%q) = %v, want %v", cmd, got, want)
		}
		argv, _, useShell, ok := ShouldWrapCommand(cmd)
		if ok != want {
			t.Errorf("ShouldWrapCommand(%q) ok = %v, want %v", cmd, ok, want)
		}
		if ok && strings.Contains(cmd, "|") && (!useShell || len(argv) != 1 || argv[0] != cmd) {
			t.Errorf("ShouldWrapCommand(%q) = %q, want the whole command in a shell", cmd, argv)
		}
		if strings.Contains(cmd, "|") && PersistentEffect(cmd) {
			t.Errorf("PersistentEffect(%q) = true, want false", cmd)
		}
	}
	for _, cmd := range []string{"npm install | tail", "npm install |& tail -5"} {
		if !CanCompactBashCommand(cmd) || PersistentEffect(cmd) {
			t.Errorf("%q: want compactable and not persistent", cmd)
		}
	}
}

// Commands without a trailing filter must get the answer they got before filters
// were recognized, so compare against that decision over generated commands.
func TestCommandsWithoutTrailingFilterAreUnchanged(t *testing.T) {
	words := []string{"make", "cat", "head", "tail", "sed", "git diff", "git -C . show", "sudo", "cd", "true",
		"cargo test -vv", "A=1", `"x | head"`, "$(pwd)", "hypercomp", ""}
	joins := []string{" ", " | ", " |& ", " || ", " && ", "; ", " & ", " >| "}
	ends := []string{"", " x", " &", " || head", " | tail -f", " | head x", " | tail -5 >o", ` \| tail`, " | grep tail"}
	compared := 0
	for _, a := range words {
		for _, join := range joins {
			for _, b := range words {
				for _, end := range ends {
					cmd := a + join + b + end
					if trailingFilter.MatchString(strings.TrimSpace(cmd)) {
						continue
					}
					compared++
					if got, want := CanCompactBashCommand(cmd), canCompactWithoutFilters(cmd); got != want {
						t.Fatalf("CanCompactBashCommand(%q) = %v, previously %v", cmd, got, want)
					}
				}
			}
		}
	}
	if compared < 10000 {
		t.Fatalf("compared only %d commands", compared)
	}
}

func canCompactWithoutFilters(cmd string) bool {
	trimmed := strings.TrimSpace(cmd)
	if trimmed == "" || len(trimmed) > 4096 || strings.ContainsAny(trimmed, "\r\n") || strings.Contains(trimmed, "<<") {
		return false
	}
	if strings.HasSuffix(trimmed, "&") && !strings.HasSuffix(trimmed, "&&") && !strings.HasSuffix(trimmed, ">&") {
		return false
	}
	// The legacy hc-hooks and hc-proxy names stay in the guard so older installs are still skipped.
	if strings.Contains(trimmed, "hc-hooks") || strings.Contains(trimmed, "hypercomp") || strings.Contains(trimmed, "hc-proxy") {
		return false
	}

	hasRealCmd := false
	for _, seg := range splitShellSegments(trimmed) {
		fields := strings.Fields(seg)
		idx := 0
		for idx < len(fields) && isEnvAssign(fields[idx]) {
			idx++
		}
		if idx >= len(fields) {
			continue
		}
		bin := baseCmdName(fields[idx])
		sub := ""
		if idx+1 < len(fields) {
			sub = strings.Trim(fields[idx+1], `"'`)
		}
		if bin == "git" && (sub == "diff" || sub == "show" || sub == "format-patch" || sub == "apply" || sub == "patch") {
			return false
		}
		if hasRawOutputFlag(bin, sub, fields[idx:]) {
			return false
		}
		switch bin {
		case "vi", "vim", "nvim", "nano", "emacs", "less", "more", "top", "htop", "watch",
			"tmux", "screen", "ssh", "scp", "sftp", "ftp", "telnet", "sudo", "su", "passwd",
			"man", "fzf", "read", "clear", "reset", "exec", "eval", "exit", "logout", "source", ".",
			"diff", "colordiff", "delta", "cat", "head", "tail", "sed", "nl", "bat", "xxd", "hexdump", "base64":
			return false
		case "cd", "export", "unset", "alias", "pwd", "true", "false", ":":
			continue
		default:
			hasRealCmd = true
		}
	}
	return hasRealCmd
}
