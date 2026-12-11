package fs

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"hypercompact/internal/domain/compact"
	domain "hypercompact/internal/domain/session"
)

type semanticMock func(context.Context, string, int) (string, error)

func (f semanticMock) Summarize(ctx context.Context, text string, tokens int) (string, error) {
	return f(ctx, text, tokens)
}

const semanticDiagnostic = "src/tool.go:12:4: error: build failed\n"

func semanticFixture(t *testing.T) (func() (*Store, error), string, string) {
	t.Helper()
	root, ws := filepath.Join(t.TempDir(), "sessions"), t.TempDir()
	s, sid, err := Create(root, ws, "test")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	return func() (*Store, error) {
		s, err := Open(root, ws, sid, "test")
		if err == nil {
			s.UseShortRefs()
		}
		return s, err
	}, filepath.Join(root, sid), strings.Repeat("ordinary narrative output for the fixture\n", 200) + semanticDiagnostic
}

func semanticPolicy() compact.CostPolicy {
	p := compact.DefaultCostPolicy()
	p.Approved = map[string]bool{"literal": true}
	return p
}

func TestSemanticProjectAndReplay(t *testing.T) {
	open, _, original := semanticFixture(t)
	ctx := context.Background()
	mock := semanticMock(func(ctx context.Context, input string, budget int) (string, error) {
		if input != original || budget != 600 {
			t.Fatal("unexpected summarizer request")
		}
		if _, ok := ctx.Deadline(); !ok {
			t.Fatal("missing deadline")
		}
		// An independent writer can acquire the OS lock while the candidate is prepared.
		s, err := open()
		if err != nil {
			t.Fatal(err)
		}
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}
		return semanticDiagnostic, nil
	})
	view, err := ProjectSemantic(ctx, open, "call", "auto", original, semanticPolicy(), mock)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HC_AI_FALLBACK", "0")
	t.Setenv("ANTHROPIC_API_KEY", "")
	replay, err := ProjectSemantic(ctx, open, "call", "auto", original, semanticPolicy(), nil)
	if err != nil || replay != view {
		t.Fatalf("replay = %q, %v", replay, err)
	}
	s, err := open()
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	d := s.data.Decisions["call"]
	if len(d.ID) != ShortRefLen || view != semanticDiagnostic+"\n[recover: hypercomp show "+d.ID+"]" {
		t.Fatalf("incorrect committed recovery pointer: %q", view)
	}
	got, err := s.Show(d.ID)
	if err != nil || got != original {
		t.Fatal("recovery did not return original bytes", err)
	}
	if stats := s.Stats(); stats.AIAttempted != 1 || stats.AIAccepted != 1 {
		t.Fatalf("unexpected persisted stats: %+v", stats)
	}
	if err := s.VerifyPersisted(); err != nil {
		t.Fatal(err)
	}
	// The old codec dispatcher treats this kind as future and trusts only the original hash.
	if _, supported := compact.Replay(d.Kind, d.Original, d.ID, defaultRecoverCmd); supported || domain.Hash(d.Original) != d.Hash {
		t.Fatal("legacy reader cannot safely recover original")
	}
	d.View = "tampered" + d.View
	if domain.VerifyDecision(d, defaultRecoverCmd) || domain.FutureKind(d, defaultRecoverCmd) {
		t.Fatal("tampered known kind was accepted")
	}
}

func TestSemanticFallbacks(t *testing.T) {
	for _, tc := range []struct {
		name                        string
		summary                     string
		err                         error
		invariants, savings, failed int64
	}{
		{name: "invariant", summary: "Build complete.", invariants: 1},
		{name: "placeholder", summary: "[recover: hypercomp show abcdef12]\n" + semanticDiagnostic, invariants: 1},
		{name: "savings", summary: strings.Repeat("ordinary narrative output for the fixture\n", 200) + semanticDiagnostic, savings: 1},
		{name: "timeout", err: context.DeadlineExceeded, failed: 1},
		{name: "api error", err: errors.New("HTTP 503"), failed: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			open, _, original := semanticFixture(t)
			mock := semanticMock(func(context.Context, string, int) (string, error) { return tc.summary, tc.err })
			got, err := ProjectSemantic(context.Background(), open, "call", "auto", original, semanticPolicy(), mock)
			if err != nil || got != original {
				t.Fatal("expected silent literal fallback", err)
			}
			s, err := open()
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			stats := s.Stats()
			if stats.AIAttempted != 1 || stats.AIAccepted != 0 || stats.AIRejectedInvariants != tc.invariants ||
				stats.AIRejectedSavings != tc.savings || stats.AIFailedOrTimeout != tc.failed {
				t.Fatalf("unexpected stats: %+v", stats)
			}
		})
	}
}

func TestNilSemanticMatchesDeterministicProjection(t *testing.T) {
	t.Setenv("ANTHROPIC_API_KEY", "")
	open, _, original := semanticFixture(t)
	policy := semanticPolicy()
	s, err := open()
	if err != nil {
		t.Fatal(err)
	}
	direct, err := s.ProjectRoutedWithPolicy("base", "auto", original, policy)
	if err != nil {
		t.Fatal(err)
	}
	s.Close()
	optional, err := ProjectSemantic(context.Background(), open, "nil", "auto", original, policy, nil)
	if err != nil || optional != direct {
		t.Fatal("nil summarizer changed deterministic projection", err)
	}
	s, err = open()
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if s.data.Decisions["base"] != s.data.Decisions["nil"] || s.Stats().AIAttempted != 0 {
		t.Fatal("nil summarizer changed decisions or counters")
	}
}

func TestSemanticConfirmsCurrentHistoryAndDecision(t *testing.T) {
	for _, change := range []string{"history", "same call", "call signature"} {
		t.Run(change, func(t *testing.T) {
			open, _, original := semanticFixture(t)
			policy := semanticPolicy()
			started, resume := make(chan struct{}), make(chan struct{})
			mock := semanticMock(func(context.Context, string, int) (string, error) {
				close(started)
				<-resume
				return semanticDiagnostic, nil
			})
			result := make(chan error, 1)
			go func() {
				got, err := ProjectSemantic(context.Background(), open, "call", "auto", original, policy, mock)
				if err == nil && got != original {
					err = errors.New("stale summary was published")
				}
				result <- err
			}()
			<-started
			func() {
				defer close(resume)
				s, err := open()
				if err != nil {
					t.Fatal(err)
				}
				defer s.Close()
				switch change {
				case "history":
					err = s.AdvanceHistory([]string{"new"}, "", "policy")
				case "same call":
					_, err = s.ProjectRoutedWithPolicy("call", "auto", original, policy)
				case "call signature":
					err = s.RecordCalls(map[string]string{"call": "signature"})
				}
				if err != nil {
					t.Fatal(err)
				}
			}()
			if err := <-result; err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestSemanticWriteFailureStaysLiteral(t *testing.T) {
	open, dir, original := semanticFixture(t)
	target := filepath.Join(dir, "state.json")
	backup := target + ".backup"
	calls := 0
	failWrite := func() (*Store, error) {
		s, err := open()
		if err != nil {
			return nil, err
		}
		calls++
		if calls == 2 {
			if err := os.Rename(target, backup); err != nil {
				t.Fatal(err)
			}
			if err := os.Mkdir(target, 0700); err != nil {
				t.Fatal(err)
			}
		}
		return s, nil
	}
	mock := semanticMock(func(context.Context, string, int) (string, error) { return semanticDiagnostic, nil })
	got, err := ProjectSemantic(context.Background(), failWrite, "call", "auto", original, semanticPolicy(), mock)
	if err != nil || got != original {
		t.Fatal("write failure must return original", err)
	}
	if err := os.Remove(target); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(backup, target); err != nil {
		t.Fatal(err)
	}
	s, err := open()
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, ok := s.data.Decisions["call"]; ok || s.Stats().AIAccepted != 0 || s.Stats().AIFailedOrTimeout != 1 {
		t.Fatal("unwritten candidate was counted or recoverable")
	}
}

func TestSemanticQuotaFallsBackAndPinsLiteral(t *testing.T) {
	open, _, original := semanticFixture(t)
	s, err := open()
	if err != nil {
		t.Fatal(err)
	}
	// Leave room for a literal decision, but not for the evidence bytes.
	s.data.Calls["quota-fixture"] = strings.Repeat("x", maxStore-4096)
	if err := s.save(s.data); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	mock := semanticMock(func(context.Context, string, int) (string, error) { return semanticDiagnostic, nil })
	got, err := ProjectSemantic(context.Background(), open, "call", "auto", original, semanticPolicy(), mock)
	if err != nil || got != original {
		t.Fatal("quota failure must return original", err)
	}
	s, err = open()
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	d := s.data.Decisions["call"]
	if d.ID != "" || d.Hash != domain.Hash(original) || s.Stats().AIFailedOrTimeout != 1 {
		t.Fatal("quota fallback did not pin the literal result")
	}
}

func TestSemanticNeverSendsFromReadOnlySession(t *testing.T) {
	open, _, original := semanticFixture(t)
	readOnly := func() (*Store, error) {
		s, err := open()
		if err != nil {
			return nil, err
		}
		data, dir := s.data, s.dir
		if err := s.Close(); err != nil {
			return nil, err
		}
		return &Store{data: data, dir: dir, readOnly: true}, nil
	}
	mock := semanticMock(func(context.Context, string, int) (string, error) {
		t.Fatal("read-only session sent tool output")
		return "", nil
	})
	got, err := ProjectSemantic(context.Background(), readOnly, "call", "auto", original, semanticPolicy(), mock)
	if err == nil || got != original {
		t.Fatal("expected the deterministic read-only error")
	}
}
