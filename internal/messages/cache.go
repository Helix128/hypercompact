package messages

import "fmt"

// CacheRequest adds native Anthropic prompt caching to a Messages request,
// preserving all existing bytes except the insertion point.
func CacheRequest(body []byte, target, ttl string) ([]byte, error) {
	if target == "" {
		return body, nil
	}
	if target != "auto" && target != "system" {
		return nil, fmt.Errorf("unsupported cache target %q", target)
	}
	if ttl == "" {
		ttl = "5m"
	}
	if ttl != "5m" && ttl != "1h" {
		return nil, fmt.Errorf("unsupported cache TTL %q", ttl)
	}
	root, err := parseJSON(body)
	if err != nil || root.kind != '{' {
		return nil, fmt.Errorf("Messages request must be an object")
	}
	markers := collectMarkers(root)
	if len(markers) > 4 {
		return nil, fmt.Errorf("request already has more than four cache breakpoints")
	}
	if target == "auto" {
		if existing := root.fields["cache_control"]; existing != nil {
			got, err := cacheTTL(existing)
			if err != nil {
				return nil, err
			}
			if got != ttl {
				return nil, fmt.Errorf("automatic cache TTL conflicts with existing cache_control")
			}
			return validateMarkers(body)
		}
		if len(markers) >= 4 {
			return nil, fmt.Errorf("automatic caching would exceed four cache breakpoints")
		}
		field := `"cache_control":{"type":"ephemeral","ttl":"` + ttl + `"}`
		return checkedInsert(body, root, field)
	}

	system := root.fields["system"]
	if system == nil {
		return nil, fmt.Errorf("system cache target requires a system prompt")
	}
	if system.kind == '"' {
		if len(markers) >= 4 {
			return nil, fmt.Errorf("system caching would exceed four cache breakpoints")
		}
		quoted := body[system.start:system.end]
		encoded := append([]byte(`[{"type":"text","text":`), quoted...)
		encoded = append(encoded, []byte(`,"cache_control":{"type":"ephemeral","ttl":"`+ttl+`"}}]`)...)
		return checkedReplace(body, system.start, system.end, encoded)
	}
	if system.kind != '[' {
		return nil, fmt.Errorf("system must be a string or text block array")
	}
	var targetBlock *value
	for _, block := range system.items {
		if block.kind == '{' && block.fields["type"] != nil && block.fields["type"].str == "text" && block.fields["text"] != nil && block.fields["text"].kind == '"' {
			targetBlock = block
		}
	}
	if targetBlock == nil {
		return nil, fmt.Errorf("system has no static text block for a cache breakpoint")
	}
	if existing := targetBlock.fields["cache_control"]; existing != nil {
		got, err := cacheTTL(existing)
		if err != nil {
			return nil, err
		}
		if got != ttl {
			return nil, fmt.Errorf("system cache TTL conflicts with existing breakpoint")
		}
		return validateMarkers(body)
	}
	if len(markers) >= 4 {
		return nil, fmt.Errorf("system caching would exceed four cache breakpoints")
	}
	field := `"cache_control":{"type":"ephemeral","ttl":"` + ttl + `"}`
	return checkedInsert(body, targetBlock, field)
}

func cacheTTL(marker *value) (string, error) {
	if marker.kind != '{' {
		return "", fmt.Errorf("cache_control must be an object")
	}
	typ, ttl := marker.fields["type"], marker.fields["ttl"]
	if typ == nil || typ.kind != '"' || typ.str != "ephemeral" {
		return "", fmt.Errorf("unsupported cache_control type")
	}
	if ttl == nil {
		return "5m", nil
	}
	if ttl.kind != '"' || (ttl.str != "5m" && ttl.str != "1h") {
		return "", fmt.Errorf("unsupported existing cache TTL")
	}
	return ttl.str, nil
}

func collectMarkers(root *value) []*value {
	var found []*value
	collect := func(block *value) {
		if v := block.get("cache_control"); v != nil {
			found = append(found, v)
		}
	}
	for _, section := range []string{"tools", "system"} {
		if blocks := root.get(section); blocks.is('[') {
			for _, b := range blocks.items {
				collect(b)
			}
		}
	}
	if msgs := root.get("messages"); msgs.is('[') {
		for _, m := range msgs.items {
			if blocks := m.get("content"); blocks.is('[') {
				for _, b := range blocks.items {
					collect(b)
				}
			}
		}
	}
	collect(root)
	return found
}

func validateMarkers(raw []byte) ([]byte, error) {
	root, err := parseJSON(raw)
	if err != nil {
		return nil, err
	}
	short := false
	for _, marker := range collectMarkers(root) {
		ttl, err := cacheTTL(marker)
		if err != nil {
			return nil, err
		}
		if short && ttl == "1h" {
			return nil, fmt.Errorf("a one-hour breakpoint cannot follow a five-minute breakpoint")
		}
		short = short || ttl == "5m"
	}
	return raw, nil
}

func insertField(body []byte, obj *value, field string) []byte {
	addition := field
	if len(obj.fields) != 0 {
		addition = "," + addition
	}
	return replaceSpan(body, obj.end-1, obj.end-1, []byte(addition))
}

func replaceSpan(body []byte, start, end int, replacement []byte) []byte {
	out := make([]byte, 0, len(body)+len(replacement)-(end-start))
	out = append(out, body[:start]...)
	out = append(out, replacement...)
	out = append(out, body[end:]...)
	return out
}

func checkedInsert(body []byte, obj *value, field string) ([]byte, error) {
	out := insertField(body, obj, field)
	if len(out) > MaxBytes {
		return nil, fmt.Errorf("cached request exceeds size limit")
	}
	return validateMarkers(out)
}

func checkedReplace(body []byte, start, end int, replacement []byte) ([]byte, error) {
	out := replaceSpan(body, start, end, replacement)
	if len(out) > MaxBytes {
		return nil, fmt.Errorf("cached request exceeds size limit")
	}
	return validateMarkers(out)
}
