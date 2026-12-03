package responses

import (
	"bytes"
	"encoding/json"
	"errors"
	"unicode/utf8"

	"hypercompact/internal/adapters/protocol/strictjson"
)

var ErrInvalidResponse = errors.New("incomplete or unsupported Responses API response")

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
	root, err := strictjson.Parse(data)
	if err != nil || !root.Is('{') {
		return ParsedResponse{}, ErrInvalidResponse
	}
	out := ParsedResponse{
		ResponseID: root.Get("id").Text(),
		Model:      root.Get("model").Text(),
		Status:     root.Get("status").Text(),
		Calls:      map[string]string{},
	}
	if out.Status != "" && out.Status != "completed" {
		out.Partial = true
	}
	if output := root.Get("output"); output.Is('[') {
		out.CompactedWindow = make([]string, len(output.Items))
		for i, item := range output.Items {
			h, err := strictjson.CanonicalHash(data[item.Start:item.End])
			if err != nil {
				return ParsedResponse{}, err
			}
			out.CompactedWindow[i] = h
			switch item.Get("type").Text() {
			case "function_call":
				if !out.Partial {
					cid := item.Get("call_id").Text()
					name := item.Get("name").Text()
					args := item.Get("arguments").Text()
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
	if usageNode := root.Get("usage"); usageNode.Is('{') {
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
		root, err := strictjson.Parse(trimmed)
		if err != nil || !root.Is('{') {
			return ErrInvalidResponse
		}
		evType := root.Get("type").Text()
		switch evType {
		case "error", "response.failed", "response.incomplete":
			failed = true
			if resp := root.Get("response"); resp.Is('{') {
				if m := resp.Get("model").Text(); m != "" {
					out.Model = m
				}
				if s := resp.Get("status").Text(); s != "" {
					out.Status = s
				}
				if u := resp.Get("usage"); u.Is('{') {
					out.UsagePresent = true
					out.Usage = parseUsageNode(u)
				}
			}
		case "response.created", "response.in_progress":
			if resp := root.Get("response"); resp.Is('{') {
				if id := resp.Get("id").Text(); id != "" {
					out.ResponseID = id
				}
				if m := resp.Get("model").Text(); m != "" {
					out.Model = m
				}
			}
		case "response.output_item.done":
			item := root.Get("item")
			if !item.Is('{') {
				return nil
			}
			switch item.Get("type").Text() {
			case "function_call":
				cid := item.Get("call_id").Text()
				name := item.Get("name").Text()
				args := item.Get("arguments").Text()
				if cid == "" || out.Calls[cid] != "" {
					return ErrInvalidResponse
				}
				sig, err := CallSignature(cid, name, args)
				if err != nil {
					return ErrInvalidResponse
				}
				out.Calls[cid] = sig
			case "compaction", "compaction_summary":
				h, err := strictjson.CanonicalHash(trimmed[item.Start:item.End])
				if err != nil {
					return err
				}
				out.CompactionBoundary = h
			}
		case "response.completed":
			completed = true
			resp := root.Get("response")
			if resp.Is('{') {
				if id := resp.Get("id").Text(); id != "" {
					out.ResponseID = id
				}
				if m := resp.Get("model").Text(); m != "" {
					out.Model = m
				}
				if s := resp.Get("status").Text(); s != "" {
					out.Status = s
				} else {
					out.Status = "completed"
				}
				if u := resp.Get("usage"); u.Is('{') {
					out.UsagePresent = true
					out.Usage = parseUsageNode(u)
				}
				if output := resp.Get("output"); output.Is('[') {
					for _, item := range output.Items {
						if item.Get("type").Text() == "function_call" {
							cid := item.Get("call_id").Text()
							name := item.Get("name").Text()
							args := item.Get("arguments").Text()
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

func parseUsageNode(u *strictjson.Value) Usage {
	var out Usage
	out.InputTokens = intPtr(u.Get("input_tokens"))
	out.OutputTokens = intPtr(u.Get("output_tokens"))
	out.TotalTokens = intPtr(u.Get("total_tokens"))
	details := u.Get("input_tokens_details")
	out.CachedInputTokens = intPtr(details.Get("cached_tokens"))
	out.CacheWriteTokens = intPtr(details.Get("cache_write_tokens"))
	if out.CacheWriteTokens == nil {
		out.CacheWriteTokens = intPtr(u.Get("cache_write_tokens"))
	}
	wDetails := details.Get("cache_write_tokens_details")
	if !wDetails.Is('{') {
		wDetails = u.Get("cache_write_tokens_details")
	}
	if wDetails.Is('{') {
		out.CacheWrite30mTokens = intPtr(wDetails.Get("ttl_30m_tokens"))
		out.CacheWrite12hTokens = intPtr(wDetails.Get("ttl_12h_tokens"))
	}
	if outDetails := u.Get("output_tokens_details"); outDetails.Is('{') {
		out.ReasoningTokens = intPtr(outDetails.Get("reasoning_tokens"))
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

func intPtr(v *strictjson.Value) *int64 {
	if !v.Is('#') {
		return nil
	}
	n, err := json.Number(v.Text()).Int64()
	if err != nil || n < 0 {
		return nil
	}
	return &n
}
