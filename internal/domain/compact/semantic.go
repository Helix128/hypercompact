package compact

import "context"

// SemanticSummarizer proposes a view of tool output for local verification.
type SemanticSummarizer interface {
	Summarize(ctx context.Context, original string, maxOutputTokens int) (summary string, err error)
}
