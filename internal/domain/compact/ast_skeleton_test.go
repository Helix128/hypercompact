package compact

import (
	"go/parser"
	"go/token"
	"regexp"
	"strings"
	"testing"
)

var astMarkerPattern = regexp.MustCompile(`\[hypercompact: omitted (\d+) body lines \(original lines (\d+)-(\d+)\); recover: ([^\]]+) --lines (\d+):(\d+)\]`)

func TestASTSkeletonGo(t *testing.T) {
	src := `package sample

import (
	"context"
	"fmt"
	"strings"
)

// Config holds service settings.
type Config struct {
	Endpoint string
	Retries  int
}

// Client defines the remote transport.
type Client interface {
	Fetch(ctx context.Context, key string) (string, error)
}

// Service processes requests.
type Service struct {
	cfg Config
}

// Process validates and transforms an input payload.
func (s *Service) Process(ctx context.Context, input string) (string, error) {
	if ctx == nil {
		return "", fmt.Errorf("missing context")
	}
	trimmed := strings.TrimSpace(input)
	if trimmed == "" {
		return "", fmt.Errorf("empty input")
	}
	var out []string
	for i := 0; i < s.cfg.Retries; i++ {
		line := fmt.Sprintf("%s:%d:%s", s.cfg.Endpoint, i, trimmed)
		out = append(out, line)
		if len(out) > 100 {
			out = out[:100]
		}
	}
	joined := strings.Join(out, "\n")
	if strings.Contains(joined, "secret") {
		joined = strings.ReplaceAll(joined, "secret", "[redacted]")
	}
	if len(joined) > 1024 {
		return joined[:1024], nil
	}
	return joined, nil
}

// Helper builds a formatted summary.
func Helper(items []string) string {
	var b strings.Builder
	for idx, item := range items {
		if idx > 0 {
			b.WriteString(", ")
		}
		cleaned := strings.TrimSpace(item)
		if cleaned == "" {
			continue
		}
		b.WriteString(cleaned)
	}
	res := b.String()
	if res == "" {
		return "none"
	}
	if len(res) > 256 {
		return res[:256] + "..."
	}
	return res
}

// ValidateConfig checks that all required fields are present.
func ValidateConfig(cfg Config) error {
	if strings.TrimSpace(cfg.Endpoint) == "" {
		return fmt.Errorf("endpoint is required")
	}
	if !strings.HasPrefix(cfg.Endpoint, "https://") && !strings.HasPrefix(cfg.Endpoint, "http://") {
		return fmt.Errorf("invalid endpoint scheme: %s", cfg.Endpoint)
	}
	if cfg.Retries < 0 || cfg.Retries > 10 {
		return fmt.Errorf("retries out of range: %d", cfg.Retries)
	}
	return nil
}
`

	got := Compact("ast", src, "id-go-1", "hc-hooks show")
	if got == src {
		t.Fatalf("expected Go source to be skeletonized, got unchanged")
	}
	if Compact("ast", src, "id-go-1", "hc-hooks show") != got {
		t.Fatalf("expected deterministic output")
	}

	// Must remain valid Go syntax.
	fset := token.NewFileSet()
	if _, err := parser.ParseFile(fset, "sample.go", got, parser.ParseComments); err != nil {
		t.Fatalf("skeletonized Go is not valid syntax: %v\n%s", err, got)
	}

	for _, want := range []string{
		"package sample",
		`"context"`,
		"type Config struct",
		"type Client interface",
		"// Process validates and transforms an input payload.",
		"func (s *Service) Process(ctx context.Context, input string) (string, error) {",
		"// Helper builds a formatted summary.",
		"func Helper(items []string) string {",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %q in skeleton:\n%s", want, got)
		}
	}

	matches := astMarkerPattern.FindAllStringSubmatch(got, -1)
	if len(matches) != 3 {
		t.Fatalf("expected 3 markers, got %d:\n%s", len(matches), got)
	}
	for _, m := range matches {
		if m[2] != m[5] || m[3] != m[6] {
			t.Fatalf("line range mismatch in marker: %v", m)
		}
		if m[4] != "hc-hooks show id-go-1" {
			t.Fatalf("unexpected recover command in marker: %q", m[4])
		}
		recovered, err := SliceLines(src, m[5]+":"+m[6])
		if err != nil {
			t.Fatalf("SliceLines(%s:%s) failed: %v", m[5], m[6], err)
		}
		if strings.Count(recovered, "\n") == 0 {
			t.Fatalf("expected multi-line recovered slice for %s:%s", m[5], m[6])
		}
	}
}

func TestASTSkeletonPython(t *testing.T) {
	src := `import json
from typing import Any, Dict, List

class Pipeline:
    """Orchestrates data normalization."""

    def __init__(self, name: str) -> None:
        self.name = name
        self.records: List[Dict[str, Any]] = []
        self.errors: List[str] = []
        self.count = 0
        self.initialized = True
        self.version = "1.0"

    def transform(
        self,
        payload: Dict[str, Any],
        strict: bool = False,
    ) -> Dict[str, Any]:
        """Normalize keys and validate required fields."""
        normalized: Dict[str, Any] = {}
        for key, value in payload.items():
            clean_key = key.strip().lower()
            if strict and value is None:
                raise ValueError(f"missing value for {clean_key}")
            normalized[clean_key] = value
        self.records.append(normalized)
        self.count += 1
        if self.count > 1000:
            self.records = self.records[-1000:]
        if "debug" in normalized:
            self.errors.append(f"debug record {self.count}")
        return normalized

def summarize(items: List[str]) -> str:
    lines = []
    for idx, item in enumerate(items):
        cleaned = item.strip()
        if cleaned:
            lines.append(f"{idx}: {cleaned}")
    joined = "\n".join(lines)
    if not joined:
        return "empty"
    if len(joined) > 512:
        joined = joined[:512]
    return json.dumps({"summary": joined, "count": len(lines)})

def validate_payload(payload: Dict[str, Any]) -> bool:
    if not isinstance(payload, dict):
        return False
    required = ["id", "timestamp", "source"]
    for field in required:
        if field not in payload or payload[field] is None:
            return False
    if not isinstance(payload["id"], str) or not payload["id"].strip():
        return False
    return True
`

	got := Compact("ast", src, "id-py-1", "")
	if got == src {
		t.Fatalf("expected Python source to be skeletonized, got unchanged")
	}

	for _, want := range []string{
		"import json",
		"from typing import Any, Dict, List",
		"class Pipeline:",
		`"""Orchestrates data normalization."""`,
		"def __init__(self, name: str) -> None:",
		"pass",
		`"""Normalize keys and validate required fields."""`,
		") -> Dict[str, Any]:",
		"def summarize(items: List[str]) -> str:",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %q in Python skeleton:\n%s", want, got)
		}
	}

	matches := astMarkerPattern.FindAllStringSubmatch(got, -1)
	if len(matches) != 4 {
		t.Fatalf("expected 4 Python markers, got %d:\n%s", len(matches), got)
	}
	for _, m := range matches {
		recovered, err := SliceLines(src, m[5]+":"+m[6])
		if err != nil {
			t.Fatalf("SliceLines(%s:%s) failed: %v", m[5], m[6], err)
		}
		if strings.TrimSpace(recovered) == "" {
			t.Fatalf("empty recovered slice for %s:%s", m[5], m[6])
		}
	}
}

func TestASTSkeletonJSTS(t *testing.T) {
	src := `import { EventEmitter } from "events";

export interface JobResult {
  id: string;
  ok: boolean;
}

/**
 * Executes queued jobs.
 */
export class Runner extends EventEmitter {
  async runJob(id: string, payload: Record<string, unknown>): Promise<JobResult> {
    const pattern = /^\{[a-z]+\}$/;
    const raw = JSON.stringify(payload);
    if (!pattern.test(raw)) {
      this.emit("warn", { id, message: ` + "`" + `unexpected ${id}` + "`" + ` });
    }
    const started = Date.now();
    const ok = raw.length > 2 && started > 0;
    if (!ok) {
      this.emit("error", { id, reason: "empty payload" });
    }
    this.emit("done", { id, ok, elapsed: Date.now() - started });
    return { id, ok };
  }
}

export const formatBatch = (items: string[]): string => {
  const cleaned: string[] = [];
  for (const item of items) {
    const trimmed = item.trim();
    if (trimmed.length > 0) {
      cleaned.push(trimmed);
    }
  }
  if (cleaned.length === 0) {
    return "none";
  }
  return cleaned.join(", ");
};

export function parseHeader(raw: string): Record<string, string> {
  const out: Record<string, string> = {};
  for (const line of raw.split("\n")) {
    const idx = line.indexOf(":");
    if (idx > 0) {
      const key = line.slice(0, idx).trim().toLowerCase();
      const val = line.slice(idx + 1).trim();
      if (key.length > 0) {
        out[key] = val;
      }
    }
  }
  return out;
}

export function validateResult(result: JobResult): boolean {
  if (!result || typeof result.id !== "string") {
    return false;
  }
  if (result.id.trim().length === 0) {
    return false;
  }
  if (typeof result.ok !== "boolean") {
    return false;
  }
  return true;
}
`

	got := Compact("ast", src, "id-ts-1", "hc-hooks show")
	if got == src {
		t.Fatalf("expected TS source to be skeletonized, got unchanged")
	}

	for _, want := range []string{
		`import { EventEmitter } from "events";`,
		"export interface JobResult {",
		"export class Runner extends EventEmitter {",
		"async runJob(id: string, payload: Record<string, unknown>): Promise<JobResult> {",
		"export const formatBatch = (items: string[]): string => {",
		"export function parseHeader(raw: string): Record<string, string> {",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %q in TS skeleton:\n%s", want, got)
		}
	}

	matches := astMarkerPattern.FindAllStringSubmatch(got, -1)
	if len(matches) != 4 {
		t.Fatalf("expected 4 TS markers, got %d:\n%s", len(matches), got)
	}
	for _, m := range matches {
		if _, err := SliceLines(src, m[5]+":"+m[6]); err != nil {
			t.Fatalf("SliceLines(%s:%s) failed: %v", m[5], m[6], err)
		}
	}
}

func TestASTSkeletonShortFilesUntouched(t *testing.T) {
	shortGo := `package tiny

func Add(a, b int) int {
	x := a + b
	y := x * 2
	return y
}
`
	if got := Compact("ast", shortGo, "id-short", "hc-hooks show"); got != shortGo {
		t.Fatalf("expected short Go file to stay untouched, got:\n%s", got)
	}

	shortPy := `def add(a: int, b: int) -> int:
    x = a + b
    y = x * 2
    return y
`
	if got := Compact("ast", shortPy, "id-short", "hc-hooks show"); got != shortPy {
		t.Fatalf("expected short Python file to stay untouched, got:\n%s", got)
	}
}
