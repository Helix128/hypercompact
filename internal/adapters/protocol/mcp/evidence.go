package mcp

import (
	"bytes"
	"encoding/json"

	"hypercompact/internal/domain/evidence"
	"hypercompact/internal/domain/policy"
)

// OriginalReader resolves a verified artifact within the workspace pinned at server startup.
type OriginalReader func(ref, session, agent string) (string, error)

func evidenceTool() toolDef {
	return toolDef{
		Name: "artifact_evidence",
		Description: "Describe or search a saved Hypercompact tool result by its recovery ID (a unique prefix of 8+ hex digits works). Omit query and kind for counts. Search returns original line ranges and text. " +
			"If your answer depends on lines you cannot see, recover that range first; do not infer them or re-run the command.",
		Annotations: map[string]bool{"readOnlyHint": true, "openWorldHint": false},
		InputSchema: map[string]any{
			"type":                 "object",
			"required":             []string{"ref"},
			"additionalProperties": false,
			"properties": map[string]any{
				"ref":     map[string]any{"type": "string", "pattern": "^[0-9a-f]{8,32}$"},
				"session": map[string]any{"type": "string"},
				"agent":   map[string]any{"type": "string", "enum": policy.Agents},
				"query":   map[string]any{"type": "string"},
				"related": map[string]any{"type": "boolean", "description": "Rank exact lines by query terms."},
				"regex":   map[string]any{"type": "boolean"},
				"kind":    map[string]any{"type": "string", "enum": []string{"diagnostics", "paths", "symbols"}},
				"after":   map[string]any{"type": "integer", "minimum": 0, "description": "Continue after next_after from the previous page."},
				"limit":   map[string]any{"type": "integer", "minimum": 1, "maximum": 50, "default": 10},
				"context": map[string]any{"type": "integer", "minimum": 0, "maximum": 20},
			},
		},
	}
}

func callEvidence(input json.RawMessage, read OriginalReader) callToolResult {
	args := struct {
		Ref     string `json:"ref"`
		Session string `json:"session"`
		Agent   string `json:"agent"`
		Query   string `json:"query"`
		Related bool   `json:"related"`
		Regex   bool   `json:"regex"`
		Kind    string `json:"kind"`
		After   int    `json:"after"`
		Limit   int    `json:"limit"`
		Context int    `json:"context"`
	}{Limit: 10}
	decoder := json.NewDecoder(bytes.NewReader(input))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&args); err != nil {
		return errorToolResult("invalid artifact evidence arguments: %v", err)
	}
	if args.Ref == "" {
		return errorToolResult("ref is required")
	}
	original, err := read(args.Ref, args.Session, args.Agent)
	if err != nil {
		return errorToolResult("artifact evidence unavailable: %v", err)
	}
	index := evidence.New(original)
	var result any
	if args.Query == "" && args.Kind == "" {
		result = index.Facts()
	} else {
		result, err = index.Search(evidence.Query{
			Text: args.Query, Regex: args.Regex, Related: args.Related, Kind: args.Kind,
			After: args.After, Limit: args.Limit, Context: args.Context,
		})
		if err != nil {
			return errorToolResult("artifact search failed: %v", err)
		}
	}
	payload, err := json.Marshal(result)
	if err != nil {
		return errorToolResult("artifact evidence encoding failed: %v", err)
	}
	return callToolResult{Content: []textContent{{Type: "text", Text: string(payload)}}}
}
