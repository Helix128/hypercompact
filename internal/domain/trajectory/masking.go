package trajectory

import "fmt"

const (
	defaultHighWatermarkPct = 0.70
	defaultLowWatermarkPct  = 0.40
	defaultKeepRecentTurns  = 4
)

// Turn represents a single conversation or tool-execution turn in a trajectory.
type Turn struct {
	ID          string
	Role        string
	ToolOutput  string
	ArtifactRef string
	Tokens      int
	Masked      bool
}

// MaskConfig controls epoch-batched observation masking.
type MaskConfig struct {
	Budget           int
	HighWatermarkPct float64
	LowWatermarkPct  float64
	KeepRecentTurns  int
}

// MaskResult summarizes the outcome of ApplyEpochMasking.
type MaskResult struct {
	Turns          []Turn
	MaskedCount    int
	EpochTriggered bool
	TokensBefore   int
	TokensAfter    int
}

func normalizeMaskConfig(cfg MaskConfig) MaskConfig {
	if cfg.HighWatermarkPct <= 0 || cfg.HighWatermarkPct > 1 {
		cfg.HighWatermarkPct = defaultHighWatermarkPct
	}
	if cfg.LowWatermarkPct <= 0 || cfg.LowWatermarkPct >= cfg.HighWatermarkPct {
		if defaultLowWatermarkPct < cfg.HighWatermarkPct {
			cfg.LowWatermarkPct = defaultLowWatermarkPct
		} else {
			cfg.LowWatermarkPct = cfg.HighWatermarkPct * 0.5
		}
	}
	if cfg.KeepRecentTurns <= 0 {
		cfg.KeepRecentTurns = defaultKeepRecentTurns
	}
	return cfg
}

func totalTokens(turns []Turn) int {
	total := 0
	for _, t := range turns {
		if t.Tokens > 0 {
			total += t.Tokens
		}
	}
	return total
}

func maskedMarker(artifactRef string) string {
	if artifactRef != "" {
		return fmt.Sprintf("[hypercompact: masked observation; recover: hypercomp show %s]", artifactRef)
	}
	return "[hypercompact: masked observation]"
}

func estimateTokens(text string) int {
	if len(text) == 0 {
		return 0
	}
	return (len(text) + 3) / 4
}

// ApplyEpochMasking applies epoch-batched observation masking to older turns.
//
// Below HighWatermarkPct*Budget, it is strictly append-only (zero mutations) to
// preserve prefix cache stability. Once total tokens reach or exceed the high
// watermark, it masks a contiguous older span (excluding the last
// KeepRecentTurns turns) in one single epoch until total tokens drop to or
// below LowWatermarkPct*Budget (or no eligible older tool outputs remain).
func ApplyEpochMasking(turns []Turn, cfg MaskConfig) MaskResult {
	out := make([]Turn, len(turns))
	copy(out, turns)

	tokensBefore := totalTokens(out)
	cfg = normalizeMaskConfig(cfg)

	if cfg.Budget <= 0 {
		return MaskResult{
			Turns:        out,
			TokensBefore: tokensBefore,
			TokensAfter:  tokensBefore,
		}
	}

	highWatermark := cfg.HighWatermarkPct * float64(cfg.Budget)
	if float64(tokensBefore) < highWatermark {
		return MaskResult{
			Turns:        out,
			TokensBefore: tokensBefore,
			TokensAfter:  tokensBefore,
		}
	}

	eligibleEnd := len(out) - cfg.KeepRecentTurns
	if eligibleEnd <= 0 {
		return MaskResult{
			Turns:        out,
			TokensBefore: tokensBefore,
			TokensAfter:  tokensBefore,
		}
	}

	lowWatermark := cfg.LowWatermarkPct * float64(cfg.Budget)
	currentTokens := tokensBefore
	maskedCount := 0

	for i := 0; i < eligibleEnd && float64(currentTokens) > lowWatermark; i++ {
		if out[i].Masked || out[i].ToolOutput == "" {
			continue
		}

		marker := maskedMarker(out[i].ArtifactRef)
		newTokens := estimateTokens(marker)
		if out[i].Tokens <= 0 {
			newTokens = 0
		} else if newTokens > out[i].Tokens {
			newTokens = out[i].Tokens
		}

		delta := out[i].Tokens - newTokens
		out[i].ToolOutput = marker
		out[i].Masked = true
		out[i].Tokens = newTokens
		if delta > 0 {
			currentTokens -= delta
		}
		maskedCount++
	}

	return MaskResult{
		Turns:          out,
		MaskedCount:    maskedCount,
		EpochTriggered: maskedCount > 0,
		TokensBefore:   tokensBefore,
		TokensAfter:    currentTokens,
	}
}
