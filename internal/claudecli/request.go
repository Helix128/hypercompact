package claudecli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"

	"hypercompact/internal/claudeusage"
	"hypercompact/internal/messages"
	"hypercompact/internal/session"
)

func firstPartyClient() *http.Client {
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.Proxy = nil
	t.ResponseHeaderTimeout = 5 * time.Minute
	return &http.Client{Transport: t, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

func prepareRequest(s *session.Store, p policy, body []byte) ([]byte, error) {
	if err := messages.ValidateJSON(body); err != nil {
		return nil, err
	}
	var request map[string]json.RawMessage
	if err := json.Unmarshal(body, &request); err != nil {
		return nil, err
	}
	var model string
	if json.Unmarshal(request["model"], &model) != nil || model != p.model {
		return nil, errors.New("model differs from session profile")
	}
	if p.mode == "observe" {
		return body, nil
	}
	results, err := messages.Results(body)
	if err != nil {
		return nil, err
	}
	views, err := s.Views()
	if err != nil {
		return nil, err
	}
	known, err := s.KnownCalls()
	if err != nil {
		return nil, err
	}
	// Validate all existing associations before committing a new batch.
	prior, err := messages.Prepare(body, views)
	if err != nil {
		return nil, err
	}
	history, hErr := inspectHistory(prior)
	if hErr != nil {
		return nil, hErr
	}
	if history.summary {
		_, err = s.SummaryTail(history.items, history.config)
	} else {
		err = s.CheckHistory(history.items, history.boundary, history.config)
	}
	if err != nil {
		return nil, err
	}
	batch := map[string]string{}
	for _, r := range results {
		_, projected := views[r.ID]
		if projected && known[r.ID] != r.Signature {
			return nil, session.ErrDiverged
		}
		if known[r.ID] == r.Signature && cargoCommand.MatchString(r.Command) && (r.Latest || projected) {
			batch[r.ID] = r.Text
		}
	}
	newViews, err := s.ProjectBatch(batch)
	if err != nil {
		return nil, err
	}
	for id, view := range newViews {
		views[id] = view
	}
	return messages.Prepare(body, views)
}

// Forward immediately. Limit the local parser's copy, not the response returned to the caller.
type capture struct {
	b        bytes.Buffer
	overflow bool
}

func (c *capture) Write(p []byte) (int, error) {
	if !c.overflow {
		if len(p) <= messages.MaxBytes-c.b.Len() {
			c.b.Write(p)
		} else {
			c.overflow = true
			c.b.Reset()
		}
	}
	return len(p), nil
}
func send(ctx context.Context, client *http.Client, endpoint, key, beta string, p policy, s *session.Store, body []byte, out io.Writer) error {
	if !validBeta(beta) {
		return errors.New("invalid beta header")
	}
	body, err := prepareRequest(s, p, body)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("x-api-key", key)
	req.Header.Set("anthropic-version", "2023-06-01")
	req.Header.Set("Content-Type", "application/json")
	if beta != "" {
		req.Header.Set("anthropic-beta", beta)
	}
	var h window
	var tail []string
	if p.mode == "compact" {
		h, err = inspectHistory(body)
		if err != nil {
			return err
		}
		if h.summary {
			tail, err = s.SummaryTail(h.items, h.config)
		} else {
			err = s.AdvanceHistory(h.items, h.boundary, h.config)
		}
		if err != nil {
			return err
		}
		if h.boundary != "" || h.summary {
			req.Header.Set("anthropic-beta", withBeta(beta, "compact-2026-09-04"))
		}
	}
	if err = s.UpdateStats(func(v *session.Stats) { v.Attempts++; v.Unmeasured++; v.Unpriced++ }); err != nil {
		return err
	}
	failed := true
	defer func() {
		if failed {
			_ = s.UpdateStats(func(v *session.Stats) { v.Failed++ })
		}
	}()
	res, err := client.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		if _, err = io.Copy(out, res.Body); err != nil {
			return err
		}
		return fmt.Errorf("Messages API returned HTTP %d", res.StatusCode)
	}
	var c capture
	w := io.MultiWriter(out, &c)
	if _, err = io.Copy(w, res.Body); err != nil {
		return err
	}
	if !c.overflow {
		if result, e := claudeusage.Report(c.b.Bytes()); e == nil {
			report := result.(claudeusage.ReportResult)
			if !report.Partial {
				_ = s.UpdateStats(func(v *session.Stats) {
					if report.Usage.Total != nil {
						v.Unmeasured--
						v.MeasuredTokens += *report.Usage.Total
					}
					if report.CostUSD != nil {
						v.Unpriced--
						v.EstimatedUSD += *report.CostUSD
					}
				})
			} else if p.mode == "observe" {
				return errors.New("incomplete Messages stream")
			}
		}
	}
	if p.mode == "observe" {
		failed = false
		return nil
	}
	if c.overflow {
		return errors.New("response delivered, attribution unavailable (inspection limit); do not repeat the request")
	}
	b := c.b.Bytes()
	calls, err := messages.CallSignaturesForModel(b, p.model)
	if err != nil {
		return fmt.Errorf("response delivered, tool attribution unavailable: %w", err)
	}
	failed = false
	if h.summary {
		boundary, err := messages.ResponseBoundaryForModel(b, p.model)
		if err != nil {
			return err
		}
		if err = s.RememberBoundary(boundary, tail); err != nil {
			return err
		}
	}
	if len(calls) == 0 {
		return nil
	}
	if err = s.RecordCalls(calls); err != nil {
		return fmt.Errorf("response delivered, saving tool attribution failed: %w", err)
	}
	return nil
}

type window struct {
	items            []string
	boundary, config string
	summary          bool
}

func inspectHistory(body []byte) (w window, err error) {
	w.items, err = messages.Prefix(body)
	if err != nil {
		return
	}
	w.config, err = policyDigest(body)
	if err != nil {
		return
	}
	w.boundary, err = messages.Boundary(body)
	if err != nil {
		return
	}
	var r struct {
		Compaction struct {
			Type string `json:"type"`
		} `json:"compaction"`
	}
	err = json.Unmarshal(body, &r)
	w.summary = r.Compaction.Type == "summarize"
	return
}
