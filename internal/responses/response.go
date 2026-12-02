package responses

import (
	"bytes"
	"encoding/json"
	"errors"
	"unicode/utf8"
)

var ErrInvalidResponse = errors.New("incomplete or unsupported Responses API response")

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

// WalkEvents visits complete SSE records. A trailing partial record returns complete=false.
func WalkEvents(response []byte, visit func(string, []byte) error) (bool, error) {
	if len(response) > MaxBytes || !utf8.Valid(response) {
		return false, ErrInvalidResponse
	}
	response = bytes.TrimPrefix(response, []byte("\xef\xbb\xbf"))
	var event string
	var data bytes.Buffer
	for len(response) > 0 {
		n := bytes.IndexAny(response, "\r\n")
		if n < 0 {
			return false, nil
		}
		line := response[:n]
		skip := 1
		if response[n] == '\r' && n+1 < len(response) && response[n+1] == '\n' {
			skip++
		}
		response = response[n+skip:]
		if len(line) == 0 {
			if data.Len() > 0 {
				if err := visit(event, data.Bytes()); err != nil {
					return false, err
				}
			}
			event = ""
			data.Reset()
			continue
		}
		if line[0] == ':' {
			continue
		}
		field, val, _ := bytes.Cut(line, []byte(":"))
		val = bytes.TrimPrefix(val, []byte(" "))
		switch string(field) {
		case "event":
			event = string(val)
		case "data":
			data.Write(val)
			data.WriteByte('\n')
		}
	}
	return data.Len() == 0 && event == "", nil
}

// ParseResponse extracts tool calls, compaction windows, and usage from either
// a Responses JSON object or a Responses SSE event stream.
func ParseResponse(data []byte) (ParsedResponse, error) {
	if len(data) > MaxBytes || !utf8.Valid(data) {
		return ParsedResponse{}, ErrInvalidResponse
	}
	trimmed := bytes.TrimSpace(data)
	if bytes.HasPrefix(trimmed, []byte("{")) {
		return parseJSONResponse(trimmed)
	}
	return parseSSEResponse(data)
}

func parseJSONResponse(data []byte) (ParsedResponse, error) {
	root, err := parseJSON(data)
	if err != nil || !root.is('{') {
		return ParsedResponse{}, ErrInvalidResponse
	}
	out := ParsedResponse{
		ResponseID: root.get("id").text(),
		Model:      root.get("model").text(),
		Status:     root.get("status").text(),
		Calls:      map[string]string{},
	}
	if out.Status != "" && out.Status != "completed" {
		out.Partial = true
	}
	if output := root.get("output"); output.is('[') {
		out.CompactedWindow = make([]string, len(output.items))
		for i, item := range output.items {
			h, err := canonicalHash(data[item.start:item.end])
			if err != nil {
				return ParsedResponse{}, err
			}
			out.CompactedWindow[i] = h
			switch item.get("type").text() {
			case "function_call":
				if !out.Partial {
					cid := item.get("call_id").text()
					name := item.get("name").text()
					args := item.get("arguments").text()
					if cid == "" || out.Calls[cid] != "" {
						return ParsedResponse{}, ErrInvalidResponse
					}
					sig, err := CallSignature(cid, name, args)
					if err != nil {
						return ParsedResponse{}, ErrInvalidResponse
					}
					out.Calls[cid] = sig
				}
			case "compaction", "compaction_summary":
				out.CompactionBoundary = h
			}
		}
	}
	if usageNode := root.get("usage"); usageNode.is('{') {
		out.UsagePresent = true
		out.Usage = parseUsageNode(usageNode)
	}
	return out, nil
}

func parseSSEResponse(data []byte) (ParsedResponse, error) {
	out := ParsedResponse{Calls: map[string]string{}}
	var completed, failed bool
	complete, err := WalkEvents(data, func(_ string, payload []byte) error {
		trimmed := bytes.TrimSpace(payload)
		if bytes.Equal(trimmed, []byte("[DONE]")) {
			return nil
		}
		root, err := parseJSON(trimmed)
		if err != nil || !root.is('{') {
			return ErrInvalidResponse
		}
		evType := root.get("type").text()
		switch evType {
		case "error", "response.failed", "response.incomplete":
			failed = true
			if resp := root.get("response"); resp.is('{') {
				if m := resp.get("model").text(); m != "" {
					out.Model = m
				}
				if s := resp.get("status").text(); s != "" {
					out.Status = s
				}
				if u := resp.get("usage"); u.is('{') {
					out.UsagePresent = true
					out.Usage = parseUsageNode(u)
				}
			}
		case "response.created", "response.in_progress":
			if resp := root.get("response"); resp.is('{') {
				if id := resp.get("id").text(); id != "" {
					out.ResponseID = id
				}
				if m := resp.get("model").text(); m != "" {
					out.Model = m
				}
			}
		case "response.output_item.done":
			item := root.get("item")
			if !item.is('{') {
				return nil
			}
			switch item.get("type").text() {
			case "function_call":
				cid := item.get("call_id").text()
				name := item.get("name").text()
				args := item.get("arguments").text()
				if cid == "" || out.Calls[cid] != "" {
					return ErrInvalidResponse
				}
				sig, err := CallSignature(cid, name, args)
				if err != nil {
					return ErrInvalidResponse
				}
				out.Calls[cid] = sig
			case "compaction", "compaction_summary":
				h, err := canonicalHash(trimmed[item.start:item.end])
				if err != nil {
					return err
				}
				out.CompactionBoundary = h
			}
		case "response.completed":
			completed = true
			resp := root.get("response")
			if resp.is('{') {
				if id := resp.get("id").text(); id != "" {
					out.ResponseID = id
				}
				if m := resp.get("model").text(); m != "" {
					out.Model = m
				}
				if s := resp.get("status").text(); s != "" {
					out.Status = s
				} else {
					out.Status = "completed"
				}
				if u := resp.get("usage"); u.is('{') {
					out.UsagePresent = true
					out.Usage = parseUsageNode(u)
				}
				if output := resp.get("output"); output.is('[') {
					for _, item := range output.items {
						if item.get("type").text() == "function_call" {
							cid := item.get("call_id").text()
							name := item.get("name").text()
							args := item.get("arguments").text()
							if cid == "" {
								return ErrInvalidResponse
							}
							sig, err := CallSignature(cid, name, args)
							if err != nil {
								return ErrInvalidResponse
							}
							if prev, exists := out.Calls[cid]; exists && prev != sig {
								return ErrInvalidResponse
							}
							out.Calls[cid] = sig
						}
					}
				}
			}
		}
		return nil
	})
	if err != nil {
		return ParsedResponse{}, err
	}
	if !complete || !completed || failed || out.Status != "completed" {
		out.Partial = true
		out.Calls = map[string]string{}
	}
	return out, nil
}

func parseUsageNode(u *value) Usage {
	var out Usage
	out.InputTokens = intPtr(u.get("input_tokens"))
	out.OutputTokens = intPtr(u.get("output_tokens"))
	out.TotalTokens = intPtr(u.get("total_tokens"))
	if details := u.get("input_tokens_details"); details.is('{') {
		out.CachedInputTokens = intPtr(details.get("cached_tokens"))
	}
	out.CacheWriteTokens = intPtr(u.get("cache_write_tokens"))
	if wDetails := u.get("cache_write_tokens_details"); wDetails.is('{') {
		out.CacheWrite30mTokens = intPtr(wDetails.get("ttl_30m_tokens"))
		out.CacheWrite12hTokens = intPtr(wDetails.get("ttl_12h_tokens"))
	}
	if outDetails := u.get("output_tokens_details"); outDetails.is('{') {
		out.ReasoningTokens = intPtr(outDetails.get("reasoning_tokens"))
	}
	if out.InputTokens != nil && out.CachedInputTokens != nil {
		ord := *out.InputTokens - *out.CachedInputTokens
		if out.CacheWriteTokens != nil {
			ord -= *out.CacheWriteTokens
		}
		if ord >= 0 {
			out.OrdinaryInputTokens = &ord
		}
	}
	return out
}

func intPtr(v *value) *int64 {
	if !v.is('#') {
		return nil
	}
	n, err := json.Number(v.text()).Int64()
	if err != nil || n < 0 {
		return nil
	}
	return &n
}
