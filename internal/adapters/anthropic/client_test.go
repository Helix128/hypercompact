package anthropic

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

const completeResponse = `{"stop_reason":"end_turn","content":[{"type":"text","text":"Build finished."}]}`

func TestSummarizeRequest(t *testing.T) {
	raw := strings.Repeat("x", 80000)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" || r.URL.Path != "/v1/messages" || r.Header.Get("x-api-key") != "test-key" ||
			r.Header.Get("anthropic-version") != "2023-06-01" || r.Header.Get("Content-Type") != "application/json" {
			t.Error("unexpected Messages API request")
		}
		var body struct {
			Model     string
			MaxTokens int `json:"max_tokens"`
			System    string
			Messages  []struct{ Role, Content string }
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		if body.Model != "claude-haiku-5-5" || body.MaxTokens != 600 || len(body.Messages) != 1 ||
			body.Messages[0].Role != "user" || body.Messages[0].Content != raw {
			t.Error("unexpected model, budget, or input")
		}
		for _, phrase := range []string{"paths", "symbols", "hashes", "URLs", "error codes", "verbatim", "Never abbreviate", "..."} {
			if !strings.Contains(body.System, phrase) {
				t.Errorf("prompt missing %q", phrase)
			}
		}
		fmt.Fprint(w, completeResponse)
	}))
	defer server.Close()
	client := New("test-key")
	client.endpoint = server.URL + "/v1/messages"
	got, err := client.Summarize(context.Background(), raw, 600)
	if err != nil || got != "Build finished." {
		t.Fatalf("summary = %q, error = %v", got, err)
	}
}

func TestSummarizeRejectsResponses(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		body   string
	}{
		{"unauthorized", 401, ""},
		{"rate limited", 429, ""},
		{"server error", 503, ""},
		{"malformed", 200, "{broken"},
		{"trailing data", 200, completeResponse + "{}"},
		{"token limit", 200, strings.Replace(completeResponse, "end_turn", "max_tokens", 1)},
		{"oversized", 200, completeResponse + strings.Repeat(" ", maxResponseBytes)},
		{"empty", 200, strings.Replace(completeResponse, "Build finished.", " ", 1)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(tc.status)
				fmt.Fprint(w, tc.body)
			}))
			defer server.Close()
			client := New("test-key")
			client.endpoint = server.URL
			if got, err := client.Summarize(context.Background(), "tool output", 600); err == nil || got != "" {
				t.Fatalf("summary = %q, error = %v", got, err)
			}
		})
	}
}

func TestSummarizeRejectsInputBeforeHTTP(t *testing.T) {
	client := New("test-key")
	client.endpoint = "://"
	if _, err := client.Summarize(context.Background(), "tool output", 599); err == nil || err.Error() != "invalid semantic summary request" {
		t.Fatalf("non-fixed output budget reached request construction: %v", err)
	}
	for _, raw := range []string{"", "\xff", strings.Repeat("x", 80001)} {
		if _, err := client.Summarize(context.Background(), raw, 600); err == nil || err.Error() != "invalid semantic summary request" {
			t.Fatalf("invalid input reached request construction: %v", err)
		}
	}
}

func TestSummarizeTimeoutAndCancellation(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Flush headers and leave the body pending to exercise the read deadline.
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	}))
	defer server.Close()

	client := New("test-key")
	client.endpoint = server.URL
	if client.httpClient.Timeout != 3*time.Second {
		t.Fatal("expected a three-second default timeout")
	}
	client.httpClient.Timeout = 100 * time.Millisecond
	if _, err := client.Summarize(context.Background(), "tool output", 600); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected deadline exceeded, got %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := client.Summarize(ctx, "tool output", 600); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected cancellation, got %v", err)
	}
}
