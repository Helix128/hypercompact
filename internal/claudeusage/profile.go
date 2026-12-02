package claudeusage

import (
	"fmt"
	"strings"
	"time"
)

// ProfileData describes the first-party Claude API prices and token behavior
// documented at SnapshotDate. Prices are USD per million tokens.
type ProfileData struct {
	Model            string          `json:"model"`
	Aliases          []string        `json:"aliases"`
	CacheMinTokens   int64           `json:"cache_min_tokens"`
	Thinking         string          `json:"thinking"`
	InputUSDPerMTok  float64         `json:"input_usd_per_mtok"`
	OutputUSDPerMTok float64         `json:"output_usd_per_mtok"`
	CacheReadFactor  float64         `json:"cache_read_factor"`
	CacheWrite5m     float64         `json:"cache_write_5m_factor"`
	CacheWrite1h     float64         `json:"cache_write_1h_factor"`
	SnapshotDate     string          `json:"pricing_documentation_snapshot"`
	HaikuLongInput   *LongInputPrice `json:"haiku_long_input,omitempty"`
	Sources          []string        `json:"sources"`
}

type LongInputPrice struct {
	ThresholdTokens  int64   `json:"threshold_tokens"`
	InputUSDPerMTok  float64 `json:"input_usd_per_mtok"`
	OutputUSDPerMTok float64 `json:"output_usd_per_mtok"`
}

const (
	pricingSnapshot = "2026-12-01"
	pricingSource   = "https://platform.claude.com/docs/en/about-claude/pricing"
	cacheSource     = "https://platform.claude.com/docs/en/build-with-claude/prompt-caching"
	thinkingSource  = "https://platform.claude.com/docs/en/build-with-claude/extended-thinking"
)

var profiles = []ProfileData{
	{Model: "claude-opus-5-5", Aliases: []string{"opus-5.5", "claude opus 5.5"}, CacheMinTokens: 512, Thinking: "preserved", InputUSDPerMTok: 4, OutputUSDPerMTok: 20, CacheReadFactor: .05, CacheWrite5m: 1.25, CacheWrite1h: 2, SnapshotDate: pricingSnapshot, Sources: []string{pricingSource, cacheSource, thinkingSource}},
	{Model: "claude-sonnet-5-5", Aliases: []string{"sonnet-5.5", "claude sonnet 5.5"}, CacheMinTokens: 512, Thinking: "preserved", InputUSDPerMTok: 2, OutputUSDPerMTok: 10, CacheReadFactor: .05, CacheWrite5m: 1.25, CacheWrite1h: 2, SnapshotDate: pricingSnapshot, Sources: []string{pricingSource, cacheSource, thinkingSource}},
	{Model: "claude-haiku-5-5", Aliases: []string{"haiku-5.5", "claude haiku 5.5"}, CacheMinTokens: 512, Thinking: "preserved", InputUSDPerMTok: .1, OutputUSDPerMTok: .5, CacheReadFactor: .1, CacheWrite5m: 1.25, CacheWrite1h: 2, SnapshotDate: pricingSnapshot, HaikuLongInput: &LongInputPrice{ThresholdTokens: 100000, InputUSDPerMTok: .5, OutputUSDPerMTok: 2.5}, Sources: []string{pricingSource, cacheSource, thinkingSource}},
	{Model: "claude-opus-4-6", Aliases: []string{"opus-4.6", "claude opus 4.6"}, CacheMinTokens: 4096, Thinking: "adaptive", InputUSDPerMTok: 5, OutputUSDPerMTok: 25, CacheReadFactor: .1, CacheWrite5m: 1.25, CacheWrite1h: 2, SnapshotDate: pricingSnapshot, Sources: []string{pricingSource, cacheSource, thinkingSource}},
	{Model: "claude-sonnet-4-6", Aliases: []string{"sonnet-4.6", "claude sonnet 4.6"}, CacheMinTokens: 1024, Thinking: "adaptive", InputUSDPerMTok: 3, OutputUSDPerMTok: 15, CacheReadFactor: .1, CacheWrite5m: 1.25, CacheWrite1h: 2, SnapshotDate: pricingSnapshot, Sources: []string{pricingSource, cacheSource, thinkingSource}},
	{Model: "claude-haiku-4-5-20251001", Aliases: []string{"claude-haiku-4-5", "haiku-4.5", "claude haiku 4.5"}, CacheMinTokens: 4096, Thinking: "manual", InputUSDPerMTok: 1, OutputUSDPerMTok: 5, CacheReadFactor: .1, CacheWrite5m: 1.25, CacheWrite1h: 2, SnapshotDate: pricingSnapshot, Sources: []string{pricingSource, cacheSource, thinkingSource}},
}

// Profile returns the documented profile matching an API model ID or common name.
func Profile(model string) (any, error) {
	needle := normalizeModel(model)
	for _, p := range profiles {
		date, dated := strings.CutPrefix(needle, p.Model+"-")
		_, dateErr := time.Parse("20060102", date)
		if needle == p.Model || (dated && dateErr == nil) {
			return p, nil
		}
		for _, alias := range p.Aliases {
			if needle == normalizeModel(alias) {
				return p, nil
			}
		}
	}
	return nil, fmt.Errorf("unsupported Claude model %q", model)
}

func normalizeModel(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	s = strings.ReplaceAll(s, "_", "-")
	s = strings.Join(strings.Fields(s), " ")
	return s
}
