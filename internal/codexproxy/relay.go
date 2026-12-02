// Package codexproxy implements the opt-in local Responses API relay and CLI for Codex.
package codexproxy

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"hypercompact/internal/responses"
	"hypercompact/internal/session"
)

const DefaultUpstream = "https://api.openai.com/v1"
const maxConcurrent = 8

type RelayConfig struct {
	UpstreamURL string
	APIKey      string
	Mode        string
	Model       string
	Store       *session.Store
}

type Relay struct {
	upstreamBase *url.URL
	apiKey       string
	localToken   string
	mode         string
	pinnedModel  string
	store        *session.Store

	client   *http.Client
	listener net.Listener
	server   *http.Server
	hostAddr string
	sem      chan struct{}

	sessionMu   sync.Mutex
	observeSeen map[string]bool
}

func randomToken() (string, error) {
	b := make([]byte, 24)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

func validateUpstream(raw string) (*url.URL, error) {
	if raw == "" {
		raw = DefaultUpstream
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return nil, errors.New("invalid upstream URL")
	}
	host := strings.ToLower(u.Hostname())
	switch u.Scheme {
	case "https":
		if host != "api.openai.com" {
			return nil, errors.New("HTTPS upstream must be api.openai.com")
		}
	case "http":
		if host != "127.0.0.1" && host != "::1" && host != "localhost" {
			return nil, errors.New("plain HTTP upstream is restricted to loopback")
		}
	default:
		return nil, errors.New("unsupported upstream scheme")
	}
	if u.Path != "" && u.Path != "/" && u.Path != "/v1" {
		return nil, errors.New("upstream path must be empty or /v1")
	}
	return u, nil
}

// NewRelay starts an ephemeral loopback HTTP relay bound to 127.0.0.1:0.
func NewRelay(cfg RelayConfig) (*Relay, error) {
	if cfg.APIKey == "" {
		return nil, errors.New("upstream API key is required")
	}
	if cfg.Mode != "observe" && cfg.Mode != "compact" {
		return nil, errors.New("mode must be observe or compact")
	}
	if cfg.Store == nil {
		return nil, errors.New("session store is required")
	}
	u, err := validateUpstream(cfg.UpstreamURL)
	if err != nil {
		return nil, err
	}
	tok, err := randomToken()
	if err != nil {
		return nil, err
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.Proxy = nil
	tr.ResponseHeaderTimeout = 5 * time.Minute
	tr.DisableCompression = true
	client := &http.Client{
		Transport: tr,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}

	r := &Relay{
		upstreamBase: u,
		apiKey:       cfg.APIKey,
		localToken:   tok,
		mode:         cfg.Mode,
		pinnedModel:  cfg.Model,
		store:        cfg.Store,
		client:       client,
		listener:     ln,
		hostAddr:     ln.Addr().String(),
		sem:          make(chan struct{}, maxConcurrent),
		observeSeen:  make(map[string]bool),
	}
	r.server = &http.Server{
		Handler:           r,
		ReadHeaderTimeout: 30 * time.Second,
	}
	go func() { _ = r.server.Serve(ln) }()
	return r, nil
}

func (r *Relay) BaseURL() string {
	return "http://" + r.hostAddr + "/v1"
}

func (r *Relay) LocalToken() string {
	return r.localToken
}

func (r *Relay) Shutdown(ctx context.Context) error {
	return r.server.Shutdown(ctx)
}

func (r *Relay) upstreamURL(route string) string {
	base := strings.TrimSuffix(r.upstreamBase.String(), "/")
	if strings.HasSuffix(base, "/v1") && strings.HasPrefix(route, "/v1/") {
		return base + strings.TrimPrefix(route, "/v1")
	}
	return base + route
}

func writeJSONError(w http.ResponseWriter, status int, code, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"error": map[string]any{
			"message": msg,
			"type":    "hypercompact_proxy_error",
			"code":    code,
		},
	})
}

type capture struct {
	b        bytes.Buffer
	overflow bool
}

func (c *capture) Write(p []byte) (int, error) {
	if !c.overflow {
		if len(p) <= responses.MaxBytes-c.b.Len() {
			c.b.Write(p)
		} else {
			c.overflow = true
			c.b.Reset()
		}
	}
	return len(p), nil
}

func isHopByHop(k string) bool {
	switch http.CanonicalHeaderKey(k) {
	case "Connection", "Keep-Alive", "Proxy-Authenticate", "Proxy-Authorization",
		"Te", "Trailers", "Transfer-Encoding", "Upgrade":
		return true
	}
	return false
}

func (r *Relay) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	host := req.Host
	if host != r.hostAddr && !strings.HasPrefix(host, "localhost:") {
		writeJSONError(w, http.StatusForbidden, "invalid_host", "host header not allowed")
		return
	}
	auth := req.Header.Get("Authorization")
	expectedAuth := "Bearer " + r.localToken
	if subtle.ConstantTimeCompare([]byte(auth), []byte(expectedAuth)) != 1 {
		writeJSONError(w, http.StatusUnauthorized, "unauthorized", "invalid local relay token")
		return
	}
	if req.Method != http.MethodPost {
		writeJSONError(w, http.StatusMethodNotAllowed, "method_not_allowed", "only POST is supported")
		return
	}
	route := req.URL.Path
	if route != "/v1/responses" && route != "/v1/responses/compact" {
		writeJSONError(w, http.StatusNotFound, "not_found", "unsupported route")
		return
	}

	select {
	case r.sem <- struct{}{}:
		defer func() { <-r.sem }()
	default:
		writeJSONError(w, http.StatusTooManyRequests, "concurrency_limit", "too many concurrent relay requests")
		return
	}

	head, err := io.ReadAll(io.LimitReader(req.Body, responses.MaxBytes+1))
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, "read_error", "failed to read request body")
		return
	}

	var bodyReader io.Reader
	var contentLen int64 = -1

	if len(head) > responses.MaxBytes {
		if r.mode == "compact" && r.store.HasTransformed() {
			writeJSONError(w, http.StatusRequestEntityTooLarge, "inspection_limit", "transformed session request exceeds inspection limit")
			return
		}
		bodyReader = io.MultiReader(bytes.NewReader(head), req.Body)
	} else {
		outbound, status, code, msg := r.prepareOutbound(route, head)
		if status != 0 {
			writeJSONError(w, status, code, msg)
			return
		}
		bodyReader = bytes.NewReader(outbound)
		contentLen = int64(len(outbound))
	}

	upReq, err := http.NewRequestWithContext(req.Context(), http.MethodPost, r.upstreamURL(route), bodyReader)
	if err != nil {
		writeJSONError(w, http.StatusBadGateway, "upstream_request_error", err.Error())
		return
	}
	for k, vals := range req.Header {
		ck := http.CanonicalHeaderKey(k)
		if isHopByHop(ck) || ck == "Host" || ck == "Authorization" || ck == "Accept-Encoding" || ck == "Content-Length" {
			continue
		}
		for _, v := range vals {
			upReq.Header.Add(k, v)
		}
	}
	upReq.Header.Set("Authorization", "Bearer "+r.apiKey)
	if upReq.Header.Get("Content-Type") == "" {
		upReq.Header.Set("Content-Type", "application/json")
	}
	if contentLen >= 0 {
		upReq.ContentLength = contentLen
	}

	_ = r.store.UpdateStats(func(v *session.Stats) {
		v.Attempts++
		v.Unmeasured++
	})
	start := time.Now()
	failed := true
	defer func() {
		elapsed := time.Since(start).Milliseconds()
		_ = r.store.UpdateStats(func(v *session.Stats) {
			v.TotalLatencyMs += elapsed
			if failed {
				v.Failed++
			}
		})
	}()

	upRes, err := r.client.Do(upReq)
	if err != nil {
		if req.Context().Err() != nil {
			return
		}
		writeJSONError(w, http.StatusBadGateway, "upstream_unreachable", err.Error())
		return
	}
	defer upRes.Body.Close()

	for k, vals := range upRes.Header {
		if isHopByHop(k) || http.CanonicalHeaderKey(k) == "Content-Length" {
			continue
		}
		for _, v := range vals {
			w.Header().Add(k, v)
		}
	}
	w.WriteHeader(upRes.StatusCode)

	flusher, _ := w.(http.Flusher)
	var capBuf capture
	buf := make([]byte, 8192)
	var copyErr error
	for {
		n, readErr := upRes.Body.Read(buf)
		if n > 0 {
			chunk := buf[:n]
			_, _ = capBuf.Write(chunk)
			if _, wErr := w.Write(chunk); wErr != nil {
				copyErr = wErr
				break
			}
			if flusher != nil {
				flusher.Flush()
			}
		}
		if readErr != nil {
			if !errors.Is(readErr, io.EOF) {
				copyErr = readErr
			}
			break
		}
	}

	if upRes.StatusCode < 200 || upRes.StatusCode >= 300 || copyErr != nil || req.Context().Err() != nil {
		return
	}
	if capBuf.overflow {
		if r.mode == "observe" {
			failed = false
		}
		return
	}

	parsed, err := responses.ParseResponse(capBuf.b.Bytes())
	if err != nil {
		if r.mode == "observe" {
			failed = false
		}
		return
	}
	if parsed.Partial {
		return
	}
	failed = false
	r.recordResponse(route, parsed)
}

func (r *Relay) prepareOutbound(route string, body []byte) ([]byte, int, string, string) {
	r.sessionMu.Lock()
	defer r.sessionMu.Unlock()

	if r.mode == "observe" {
		if info, err := responses.Inspect(body); err == nil {
			var newlyEligible, before int64
			for _, res := range info.Results {
				if res.EligibleShell && !r.observeSeen[res.CallID] {
					r.observeSeen[res.CallID] = true
					newlyEligible++
					before += int64(len(res.Body))
				}
			}
			if newlyEligible > 0 {
				_ = r.store.UpdateStats(func(v *session.Stats) {
					v.EligibleOutputs += newlyEligible
					v.BeforeBytes += before
					v.AfterBytes += before
				})
			}
		}
		return body, 0, "", ""
	}

	if r.store.HasTransformed() {
		if err := r.store.VerifyPersisted(); err != nil {
			return nil, http.StatusConflict, "session_state_lost", err.Error()
		}
	}
	if err := responses.ValidateJSON(body); err != nil {
		return nil, http.StatusBadRequest, "invalid_json", err.Error()
	}
	info, err := responses.Inspect(body)
	if err != nil {
		return nil, http.StatusBadRequest, "invalid_request", err.Error()
	}
	if r.pinnedModel != "" && info.Model != "" && info.Model != r.pinnedModel {
		return nil, http.StatusConflict, "model_mismatch", "request model differs from pinned session model"
	}
	if info.PreviousResponseID != "" {
		if r.store.HasTransformed() {
			return nil, http.StatusConflict, "unsupported_stateful_history", "previous_response_id cannot be used after local compaction"
		}
		return body, 0, "", ""
	}

	views, err := r.store.Views()
	if err != nil {
		return nil, http.StatusConflict, "session_integrity", err.Error()
	}
	known, err := r.store.KnownCalls()
	if err != nil {
		return nil, http.StatusConflict, "session_integrity", err.Error()
	}
	for _, cid := range info.OrphanMarkers {
		if views[cid] == "" {
			return nil, http.StatusConflict, "missing_projection_state", "transformed session is missing stored projection for " + cid
		}
	}

	existing := make(map[string]string)
	for _, res := range info.Results {
		view, projected := views[res.CallID]
		if !projected {
			continue
		}
		if known[res.CallID] != res.CallSignature || !res.EligibleShell {
			return nil, http.StatusConflict, "session_diverged", session.ErrDiverged.Error()
		}
		if _, err := r.store.Project(res.CallID, res.Body); err != nil {
			return nil, http.StatusConflict, "session_diverged", err.Error()
		}
		existing[res.CallID] = res.Prefix + view
	}

	priorBody, err := responses.Prepare(body, existing)
	if err != nil {
		return nil, http.StatusConflict, "session_diverged", err.Error()
	}
	if route == "/v1/responses/compact" {
		return priorBody, 0, "", ""
	}
	if !info.HasInputArray {
		return priorBody, 0, "", ""
	}

	items, err := responses.Prefix(priorBody)
	if err != nil {
		return nil, http.StatusBadRequest, "invalid_input", err.Error()
	}
	pol, err := responses.PolicyDigest(priorBody)
	if err != nil {
		return nil, http.StatusBadRequest, "invalid_policy", err.Error()
	}
	if err := r.store.CheckHistory(items, info.CompactionBoundary, pol); err != nil {
		return nil, http.StatusConflict, "session_diverged", err.Error()
	}

	batch := make(map[string]string)
	brandNew := make(map[string]responses.Result)
	for _, res := range info.Results {
		_, projected := views[res.CallID]
		if res.EligibleShell && known[res.CallID] == res.CallSignature && (res.Latest || projected) {
			batch[res.CallID] = res.Body
			if has, _ := r.store.HasDecision(res.CallID); !has {
				brandNew[res.CallID] = res
			}
		}
	}

	newViews, err := r.store.ProjectBatch(batch)
	if err != nil {
		return nil, http.StatusConflict, "projection_failed", err.Error()
	}

	wrapped := make(map[string]string, len(existing)+len(newViews))
	for k, v := range existing {
		wrapped[k] = v
	}
	for _, res := range info.Results {
		if view, ok := newViews[res.CallID]; ok {
			wrapped[res.CallID] = res.Prefix + view
		}
	}

	outbound, err := responses.Prepare(body, wrapped)
	if err != nil {
		return nil, http.StatusConflict, "prepare_failed", err.Error()
	}
	outItems, err := responses.Prefix(outbound)
	if err != nil {
		return nil, http.StatusBadRequest, "invalid_output_history", err.Error()
	}
	if err := r.store.AdvanceHistory(outItems, info.CompactionBoundary, pol); err != nil {
		return nil, http.StatusConflict, "session_diverged", err.Error()
	}

	if len(brandNew) > 0 {
		var elig, proj, before, after int64
		for cid, res := range brandNew {
			elig++
			before += int64(len(res.Body))
			view := newViews[cid]
			after += int64(len(view))
			if view != res.Body {
				proj++
			}
		}
		_ = r.store.UpdateStats(func(v *session.Stats) {
			v.EligibleOutputs += elig
			v.ProjectedOutputs += proj
			v.BeforeBytes += before
			v.AfterBytes += after
		})
	}
	return outbound, 0, "", ""
}

func (r *Relay) recordResponse(route string, parsed responses.ParsedResponse) {
	r.sessionMu.Lock()
	defer r.sessionMu.Unlock()

	if parsed.UsagePresent {
		_ = r.store.UpdateStats(func(v *session.Stats) {
			if parsed.Usage.TotalTokens != nil {
				v.Unmeasured--
				v.MeasuredTokens += *parsed.Usage.TotalTokens
			}
			if parsed.Usage.InputTokens != nil {
				v.InputTokens += *parsed.Usage.InputTokens
			}
			if parsed.Usage.CachedInputTokens != nil {
				v.CachedInputTokens += *parsed.Usage.CachedInputTokens
			}
			if parsed.Usage.CacheWriteTokens != nil {
				v.CacheWriteTokens += *parsed.Usage.CacheWriteTokens
			}
			if parsed.Usage.OutputTokens != nil {
				v.OutputTokens += *parsed.Usage.OutputTokens
			}
			if parsed.Usage.ReasoningTokens != nil {
				v.ReasoningTokens += *parsed.Usage.ReasoningTokens
			}
		})
	}

	if r.mode != "compact" {
		return
	}
	if route == "/v1/responses/compact" {
		if len(parsed.CompactedWindow) > 0 {
			_ = r.store.RememberCompactedWindow(parsed.CompactedWindow)
			_ = r.store.UpdateStats(func(v *session.Stats) { v.PostCompact++ })
		}
		return
	}
	if parsed.Status == "completed" {
		if len(parsed.Calls) > 0 {
			_ = r.store.RecordCalls(parsed.Calls)
		}
		if parsed.CompactionBoundary != "" {
			_ = r.store.RememberBoundary(parsed.CompactionBoundary, nil)
			_ = r.store.UpdateStats(func(v *session.Stats) { v.PostCompact++ })
		}
	}
}
