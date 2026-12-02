package claudeusage

import (
	"encoding/json"
	"fmt"
	"hypercompact/internal/messages"
	"math"
)

// TokenCounts preserve unknown counters as nil and explicit zero counters as 0.
type TokenCounts struct {
	Input        *int64 `json:"input_tokens,omitempty"`
	Output       *int64 `json:"output_tokens,omitempty"`
	CacheRead    *int64 `json:"cache_read_input_tokens,omitempty"`
	CacheWrite   *int64 `json:"cache_creation_input_tokens,omitempty"`
	CacheWrite5m *int64 `json:"cache_creation_5m_input_tokens,omitempty"`
	CacheWrite1h *int64 `json:"cache_creation_1h_input_tokens,omitempty"`
	InputTotal   *int64 `json:"total_input_tokens,omitempty"`
	Total        *int64 `json:"total_tokens,omitempty"`
}

type ReportResult struct {
	Provider        string      `json:"provider"`
	Model           string      `json:"model,omitempty"`
	Profile         string      `json:"profile,omitempty"`
	Usage           TokenCounts `json:"usage"`
	UsageSource     string      `json:"usage_source"`
	Partial         bool        `json:"partial"`
	CostUSD         *float64    `json:"estimated_cost_usd,omitempty"`
	CostStatus      string      `json:"cost_status"`
	PricingSnapshot string      `json:"pricing_documentation_snapshot,omitempty"`
}

type usageObject map[string]json.RawMessage

// Report normalizes a Claude Messages response or a Claude Messages SSE stream.
// It uses usage.iterations in place of top-level counts when present, because
// iteration counts include compaction and the top-level counts do not.
func Report(response []byte) (any, error) {
	root, partial, err := decodeResponse(response)
	if err != nil {
		return nil, err
	}
	var r struct {
		Model string      `json:"model"`
		Usage usageObject `json:"usage"`
	}
	if err := json.Unmarshal(root, &r); err != nil {
		return nil, fmt.Errorf("decode Claude response: %w", err)
	}
	if len(r.Usage) == 0 {
		return nil, fmt.Errorf("Claude response has no usage object")
	}

	counts, source, err := normalizeUsage(r.Usage)
	if err != nil {
		return nil, err
	}
	out := ReportResult{Provider: "claude", Model: r.Model, Usage: counts, UsageSource: source, Partial: partial, CostStatus: "unknown: incomplete usage or unsupported model"}
	if p, ok := findProfile(r.Model); ok {
		out.Profile, out.PricingSnapshot = p.Model, p.SnapshotDate
		if partial {
			out.CostStatus = "unknown: interrupted stream"
		} else if cost := priceUsage(r.Usage, counts, p); cost != nil {
			out.CostUSD, out.CostStatus = cost, "estimated at documented first-party API rates"
		} else {
			out.CostStatus = "unknown: required usage counters are absent"
		}
	}
	return out, nil
}

func normalizeUsage(u usageObject) (TokenCounts, string, error) {
	if raw, ok := u["iterations"]; ok && string(raw) != "null" {
		var iterations []usageObject
		if err := json.Unmarshal(raw, &iterations); err != nil {
			return TokenCounts{}, "", fmt.Errorf("decode Claude usage.iterations: %w", err)
		}
		if len(iterations) != 0 {
			var combined TokenCounts
			for i, iteration := range iterations {
				part, err := readCounts(iteration)
				if err != nil {
					return TokenCounts{}, "", fmt.Errorf("usage.iterations[%d]: %w", i, err)
				}
				combined = sumCounts(combined, part, i == 0)
			}
			finishCounts(&combined)
			return combined, "iterations", nil
		}
	}
	c, err := readCounts(u)
	if err != nil {
		return TokenCounts{}, "", err
	}
	finishCounts(&c)
	return c, "top_level", nil
}

func readCounts(obj usageObject) (TokenCounts, error) {
	var c TokenCounts
	var err error
	if c.Input, err = count(obj, "input_tokens"); err != nil {
		return c, err
	}
	if c.Output, err = count(obj, "output_tokens"); err != nil {
		return c, err
	}
	if c.CacheRead, err = count(obj, "cache_read_input_tokens"); err != nil {
		return c, err
	}
	if c.CacheWrite, err = count(obj, "cache_creation_input_tokens"); err != nil {
		return c, err
	}
	if c.CacheWrite5m, err = nestedCount(obj, "cache_creation", "ephemeral_5m_input_tokens"); err != nil {
		return c, err
	}
	if c.CacheWrite1h, err = nestedCount(obj, "cache_creation", "ephemeral_1h_input_tokens"); err != nil {
		return c, err
	}
	if c.CacheWrite != nil && c.CacheWrite5m != nil && c.CacheWrite1h != nil && *c.CacheWrite != *c.CacheWrite5m+*c.CacheWrite1h {
		return c, fmt.Errorf("cache creation counters disagree")
	}
	return c, nil
}

func sumCounts(a, b TokenCounts, first bool) TokenCounts {
	if first {
		return b
	}
	return TokenCounts{
		Input: addKnown(a.Input, b.Input), Output: addKnown(a.Output, b.Output),
		CacheRead: addKnown(a.CacheRead, b.CacheRead), CacheWrite: addKnown(a.CacheWrite, b.CacheWrite),
		CacheWrite5m: addKnown(a.CacheWrite5m, b.CacheWrite5m), CacheWrite1h: addKnown(a.CacheWrite1h, b.CacheWrite1h),
	}
}

func addKnown(a, b *int64) *int64 {
	if a == nil || b == nil {
		return nil
	}
	n := *a + *b
	return &n
}

func finishCounts(c *TokenCounts) {
	if c.CacheWrite == nil && c.CacheWrite5m != nil && c.CacheWrite1h != nil {
		n := *c.CacheWrite5m + *c.CacheWrite1h
		c.CacheWrite = &n
	}
	if c.Input != nil && c.CacheRead != nil && c.CacheWrite != nil {
		n := *c.Input + *c.CacheRead + *c.CacheWrite
		c.InputTotal = &n
	}
	if c.InputTotal != nil && c.Output != nil {
		n := *c.InputTotal + *c.Output
		c.Total = &n
	}
}

func count(obj usageObject, key string) (*int64, error) {
	raw, ok := obj[key]
	if !ok || string(raw) == "null" {
		return nil, nil
	}
	var n int64
	if err := json.Unmarshal(raw, &n); err != nil {
		return nil, fmt.Errorf("%s must be an integer: %w", key, err)
	}
	if n < 0 || n > 1<<38 {
		return nil, fmt.Errorf("%s is outside the supported range", key)
	}
	return &n, nil
}

func nestedCount(obj usageObject, parent, key string) (*int64, error) {
	raw, ok := obj[parent]
	if !ok || string(raw) == "null" {
		return nil, nil
	}
	var nested usageObject
	if err := json.Unmarshal(raw, &nested); err != nil {
		return nil, fmt.Errorf("%s must be an object: %w", parent, err)
	}
	return count(nested, key)
}

// Long-context rates apply to each sampling iteration at its own input length.
func priceUsage(u usageObject, c TokenCounts, p ProfileData) *float64 {
	var parts []usageObject
	if raw := u["iterations"]; len(raw) > 0 && json.Unmarshal(raw, &parts) == nil && len(parts) > 0 {
		var total float64
		for _, part := range parts {
			v, e := readCounts(part)
			if e != nil {
				return nil
			}
			finishCounts(&v)
			price := estimate(v, p)
			if price == nil {
				return nil
			}
			total += *price
		}
		return &total
	}
	return estimate(c, p)
}

func estimate(c TokenCounts, p ProfileData) *float64 {
	if c.Input == nil || c.CacheRead == nil || c.Output == nil {
		return nil
	}
	baseIn, outRate := p.InputUSDPerMTok, p.OutputUSDPerMTok
	inputTotal := c.InputTotal
	if p.HaikuLongInput != nil {
		if inputTotal == nil {
			return nil
		}
		if *inputTotal > p.HaikuLongInput.ThresholdTokens {
			baseIn, outRate = p.HaikuLongInput.InputUSDPerMTok, p.HaikuLongInput.OutputUSDPerMTok
		}
	}
	cost := float64(*c.Input)*baseIn + float64(*c.CacheRead)*baseIn*p.CacheReadFactor + float64(*c.Output)*outRate
	if c.CacheWrite != nil && *c.CacheWrite == 0 {
		zero := int64(0)
		if c.CacheWrite5m == nil {
			c.CacheWrite5m = &zero
		}
		if c.CacheWrite1h == nil {
			c.CacheWrite1h = &zero
		}
	}
	if c.CacheWrite5m == nil || c.CacheWrite1h == nil {
		return nil
	}
	cost += float64(*c.CacheWrite5m)*baseIn*p.CacheWrite5m + float64(*c.CacheWrite1h)*baseIn*p.CacheWrite1h
	if !finite(cost) {
		return nil
	}
	result := cost / 1_000_000
	return &result
}

func finite(n float64) bool { return !math.IsNaN(n) && !math.IsInf(n, 0) }

func findProfile(model string) (ProfileData, bool) {
	p, err := Profile(model)
	if err != nil {
		return ProfileData{}, false
	}
	return p.(ProfileData), true
}

// decodeResponse returns the final usage snapshot assembled from SSE events.
func decodeResponse(data []byte) (json.RawMessage, bool, error) {
	var parsed map[string]json.RawMessage
	if err := json.Unmarshal(data, &parsed); err == nil && parsed != nil {
		if err := messages.ValidateJSON(data); err != nil {
			return nil, false, err
		}
		return json.RawMessage(data), false, nil
	}
	return decodeSSE(data)
}

func decodeSSE(data []byte) (json.RawMessage, bool, error) {
	usage := usageObject{}
	var model string
	var seenUsage, stopped, started, failed bool
	complete, err := messages.WalkEvents(data, func(name string, payload []byte) error {
		if e := messages.ValidateJSON(payload); e != nil {
			return e
		}
		var event struct {
			Type    string `json:"type"`
			Message struct {
				Model string      `json:"model"`
				Usage usageObject `json:"usage"`
			} `json:"message"`
			Usage usageObject `json:"usage"`
		}
		if err := json.Unmarshal(payload, &event); err != nil {
			return err
		}
		if name != "" && event.Type != name {
			return fmt.Errorf("SSE event type mismatch")
		}
		if event.Type == "ping" {
			return nil
		}
		if stopped || failed {
			return fmt.Errorf("event follows stream termination")
		}
		if event.Type == "error" {
			failed = true
			return nil
		}
		if event.Type == "message_start" {
			if started {
				return fmt.Errorf("duplicate message start")
			}
			started = true
		} else if !started {
			return fmt.Errorf("missing message start")
		}
		if event.Type != "message_start" && event.Type != "message_delta" && event.Type != "message_stop" {
			return nil
		}
		if event.Type == "message_stop" {
			stopped = true
		}
		if event.Message.Model != "" {
			model = event.Message.Model
		}
		incoming := event.Usage
		if event.Message.Usage != nil {
			incoming = event.Message.Usage
		}
		if incoming != nil {
			seenUsage = true
			for k, v := range incoming {
				usage[k] = v
			}
		}
		return nil
	})
	if err != nil {
		return nil, false, err
	}
	if !seenUsage {
		return nil, false, fmt.Errorf("input is neither Claude JSON response nor SSE with usage")
	}
	root, err := json.Marshal(map[string]any{"model": model, "usage": usage})
	return root, !complete || !stopped || failed, err
}
