package proxy

// Codec inspects provider requests and prepares byte-preserving patches.
type Codec interface {
	ValidateJSON(body []byte) error
	Inspect(body []byte) (RequestInfo, error)
	Prepare(body []byte, replacements map[string]string) ([]byte, error)
	Prefix(body []byte) ([]string, error)
	PolicyDigest(body []byte) (string, error)
}

// Result describes one string function_call_output item in a Responses API request.
type Result struct {
	CallID        string
	ToolName      string
	Command       string
	CallSignature string
	Output        string
	Prefix        string
	Body          string
	EligibleShell bool
	Latest        bool
}

// RequestInfo summarizes the inspected Responses API request.
type RequestInfo struct {
	Model              string
	PreviousResponseID string
	HasInputArray      bool
	Results            []Result
	CompactionBoundary string
	OrphanMarkers      []string
}

// Usage preserves unknown provider counters as nil and explicit zero counters as 0.
type Usage struct {
	InputTokens         *int64 `json:"input_tokens,omitempty"`
	CachedInputTokens   *int64 `json:"cached_input_tokens,omitempty"`
	OrdinaryInputTokens *int64 `json:"ordinary_input_tokens,omitempty"`
	CacheWriteTokens    *int64 `json:"cache_write_tokens,omitempty"`
	CacheWrite30mTokens *int64 `json:"cache_write_30m_tokens,omitempty"`
	CacheWrite12hTokens *int64 `json:"cache_write_12h_tokens,omitempty"`
	OutputTokens        *int64 `json:"output_tokens,omitempty"`
	ReasoningTokens     *int64 `json:"reasoning_tokens,omitempty"`
	TotalTokens         *int64 `json:"total_tokens,omitempty"`
}

// ParsedResponse contains attributed tool calls, compaction boundaries, and usage.
type ParsedResponse struct {
	Model              string
	ResponseID         string
	Status             string
	Partial            bool
	Calls              map[string]string
	CompactedWindow    []string
	CompactionBoundary string
	Usage              Usage
	UsagePresent       bool
}
