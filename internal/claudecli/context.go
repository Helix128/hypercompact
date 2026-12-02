package claudecli

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"

	"hypercompact/internal/messages"
)

type contextOptions struct {
	operation, exclude  string
	threshold, minClear int
}

func (o contextOptions) apply(body []byte, beta string) ([]byte, string, error) {
	if o.operation == "" {
		if o.threshold != 0 || o.minClear != 0 || o.exclude != "" {
			return nil, "", errors.New("context options need --context threshold or clear")
		}
		return body, beta, nil
	}
	if err := messages.ValidateJSON(body); err != nil {
		return nil, "", err
	}
	var req map[string]json.RawMessage
	if json.Unmarshal(body, &req) != nil || req["messages"] == nil {
		return nil, "", errors.New("expected a Messages request")
	}
	if req["compaction"] != nil || req["context_management"] != nil {
		return nil, "", errors.New("request already defines a context policy")
	}
	var field, header string
	var value any
	switch o.operation {
	case "summarize":
		if o.threshold != 0 || o.minClear != 0 || o.exclude != "" {
			return nil, "", errors.New("summarize accepts no threshold or clearing options")
		}
		field, header, value = "compaction", "compact-2026-09-04", map[string]string{"type": "summarize"}
	case "threshold", "clear":
		if o.threshold <= 0 {
			return nil, "", errors.New("provide --threshold in input tokens")
		}
		field = "context_management"
		edit := map[string]any{"trigger": map[string]any{"type": "input_tokens", "value": o.threshold}}
		if o.operation == "threshold" {
			if o.threshold < 50000 || o.minClear != 0 || o.exclude != "" {
				return nil, "", errors.New("threshold compaction starts at 50000 tokens and accepts no clearing options")
			}
			header = "compact-2026-01-12"
			edit["type"] = "compact_20260112"
		} else {
			if o.minClear <= 0 || o.exclude == "" {
				return nil, "", errors.New("clear requires --min-clear and --exclude-tools list for pending evidence")
			}
			exclude := strings.Split(o.exclude, ",")
			for _, t := range exclude {
				if strings.TrimSpace(t) == "" {
					return nil, "", errors.New("empty excluded tool name")
				}
			}
			header = "context-management-2025-06-27"
			edit["type"] = "clear_tool_uses_20250919"
			edit["exclude_tools"] = exclude
			edit["clear_at_least"] = map[string]any{"type": "input_tokens", "value": o.minClear}
		}
		value = map[string]any{"edits": []any{edit}}
	default:
		return nil, "", errors.New("choose summarize, threshold or clear")
	}
	add, err := json.Marshal(map[string]any{field: value})
	if err != nil {
		return nil, "", err
	}
	end := bytes.LastIndexByte(body, '}')
	out := append([]byte{}, body[:end]...)
	out = append(out, ',')
	out = append(out, add[1:len(add)-1]...)
	out = append(out, body[end:]...)
	return out, withBeta(beta, header), nil
}
func withBeta(existing, header string) string {
	for _, v := range strings.Split(existing, ",") {
		if v == header {
			return existing
		}
	}
	if existing == "" {
		return header
	}
	return existing + "," + header
}

// Only the caller's stable prefix configuration participates in this digest.
// Mode changes, tool catalogs or system text start a separate experiment.
func policyDigest(body []byte) (string, error) {
	var req map[string]json.RawMessage
	if err := json.Unmarshal(body, &req); err != nil {
		return "", err
	}
	fields := map[string]any{}
	for _, key := range []string{"model", "system", "tools", "thinking"} {
		if raw, ok := req[key]; ok {
			var v any
			d := json.NewDecoder(bytes.NewReader(raw))
			d.UseNumber()
			if err := d.Decode(&v); err != nil {
				return "", err
			}
			fields[key] = v
		}
	}
	b, err := json.Marshal(fields)
	if err != nil {
		return "", err
	}
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:]), nil
}
