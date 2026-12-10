// Package httpproxy serves the opt-in local Responses API relay for Codex.
package httpproxy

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
	"time"

	"hypercompact/internal/adapters/protocol/responses"
	"hypercompact/internal/application/proxy"
	"hypercompact/internal/domain/compact"
)

const DefaultUpstream = "https://api.openai.com/v1"
const maxConcurrent = 8

// maxRequestBytes hard-caps any client request body, including the oversized
// path that is streamed upstream without inspection.
const maxRequestBytes = 64 << 20

type RelayConfig struct {
	UpstreamURL string
	APIKey      string
	Mode        string
	Model       string
	Router      bool
	Store       proxy.Store
}

type Relay struct {
	upstreamBase *url.URL
	apiKey       string
	localToken   string
	mode         string
	coordinator  *proxy.Coordinator

	client   *http.Client
	listener net.Listener
	server   *http.Server
	hostAddr string
	sem      chan struct{}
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
		coordinator:  proxy.NewWithRouter(cfg.Store, responses.Codec{}, cfg.Mode, cfg.Model, cfg.Router, compact.DefaultCostPolicy()),
		client:       client,
		listener:     ln,
		hostAddr:     ln.Addr().String(),
		sem:          make(chan struct{}, maxConcurrent),
	}
	r.server = &http.Server{
		Handler:           r,
		ReadHeaderTimeout: 30 * time.Second,
		ReadTimeout:       2 * time.Minute, // bounds slow request bodies; no WriteTimeout so SSE can stream
		IdleTimeout:       2 * time.Minute,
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

func (r *Relay) port() string {
	_, p, _ := net.SplitHostPort(r.hostAddr)
	return p
}

func (r *Relay) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	host := req.Host
	if host != r.hostAddr && host != "localhost:"+r.port() {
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
	compactEndpoint := route == "/v1/responses/compact"
	if route != "/v1/responses" && !compactEndpoint {
		writeJSONError(w, http.StatusNotFound, "not_found", "unsupported route")
		return
	}

	if req.ContentLength > maxRequestBytes {
		writeJSONError(w, http.StatusRequestEntityTooLarge, "body_too_large", "request body too large")
		return
	}
	req.Body = http.MaxBytesReader(w, req.Body, maxRequestBytes)
	head, err := io.ReadAll(io.LimitReader(req.Body, responses.MaxBytes+1))
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, "read_error", "failed to read request body")
		return
	}

	select {
	case r.sem <- struct{}{}:
		defer func() { <-r.sem }()
	default:
		writeJSONError(w, http.StatusTooManyRequests, "concurrency_limit", "too many concurrent relay requests")
		return
	}

	var bodyReader io.Reader
	var contentLen int64 = -1

	if len(head) > responses.MaxBytes {
		if r.coordinator.RejectOversizedRequest() {
			writeJSONError(w, http.StatusRequestEntityTooLarge, "inspection_limit", "transformed session request exceeds inspection limit")
			return
		}
		bodyReader = io.MultiReader(bytes.NewReader(head), req.Body)
	} else {
		outbound, failure, code, msg := r.coordinator.PrepareOutbound(compactEndpoint, head)
		if failure != 0 {
			status := http.StatusBadRequest
			if failure == proxy.Conflict {
				status = http.StatusConflict
			}
			writeJSONError(w, status, code, msg)
			return
		}
		bodyReader = bytes.NewReader(outbound)
		contentLen = int64(len(outbound))
	}

	upReq, err := http.NewRequestWithContext(req.Context(), http.MethodPost, r.upstreamURL(route), bodyReader)
	if err != nil {
		writeJSONError(w, http.StatusBadGateway, "upstream_request_error", "failed to build upstream request")
		return
	}
	nominated := map[string]bool{}
	for _, v := range req.Header.Values("Connection") {
		for _, tok := range strings.Split(v, ",") {
			nominated[http.CanonicalHeaderKey(strings.TrimSpace(tok))] = true
		}
	}
	for k, vals := range req.Header {
		ck := http.CanonicalHeaderKey(k)
		if isHopByHop(ck) || nominated[ck] || ck == "Cookie" || ck == "Host" || ck == "Authorization" || ck == "Accept-Encoding" || ck == "Content-Length" {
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

	r.coordinator.StartAttempt()
	start := time.Now()
	failed := true
	defer func() { r.coordinator.FinishAttempt(time.Since(start).Milliseconds(), failed) }()

	upRes, err := r.client.Do(upReq)
	if err != nil {
		if req.Context().Err() != nil {
			return
		}
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			writeJSONError(w, http.StatusRequestEntityTooLarge, "body_too_large", "request body too large")
			return
		}
		writeJSONError(w, http.StatusBadGateway, "upstream_unreachable", "upstream request failed")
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
	r.coordinator.RecordResponse(compactEndpoint, parsed)
}
