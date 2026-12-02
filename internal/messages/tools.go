package messages

import (
	"bytes"
	"encoding/json"
	"errors"
	"sort"
	"strings"
)

// ConfigureTools changes only named, application-owned tool definitions. The
// application must itself supply the server tool that grants the capability.
func ConfigureTools(body []byte, deferred, programmatic string) ([]byte, error) {
	if deferred == "" && programmatic == "" {
		return body, nil
	}
	root, err := parseJSON(body)
	if err != nil {
		return nil, err
	}
	tools := root.get("tools")
	if !tools.is('[') {
		return nil, errors.New("request has no tool catalog")
	}
	index := map[string]*value{}
	var search bool
	var executor string
	for _, t := range tools.items {
		name := t.get("name").text()
		if name == "" || index[name] != nil {
			return nil, errors.New("tool catalog needs unique names")
		}
		index[name] = t
		switch t.get("type").text() {
		case "tool_search_tool_regex_20251119", "tool_search_tool_bm25_20251119":
			search = true
		case "code_execution_20260120", "code_execution_20250825":
			if executor != "" {
				return nil, errors.New("ambiguous code execution tool")
			}
			executor = t.get("type").text()
		}
	}
	if deferred != "" && !search {
		return nil, errors.New("deferred loading requires a native Tool Search tool in tools")
	}
	if programmatic != "" && executor == "" {
		return nil, errors.New("programmatic calls require a supported code_execution tool in tools")
	}
	type edit struct {
		at    int
		field []byte
	}
	var edits []edit
	for _, spec := range []struct {
		names, key string
		setting    any
	}{{deferred, "defer_loading", true}, {programmatic, "allowed_callers", []string{executor}}} {
		if spec.names == "" {
			continue
		}
		seen := map[string]bool{}
		for _, name := range strings.Split(spec.names, ",") {
			t := index[name]
			if seen[name] || t == nil || (t.get("type") != nil && t.get("type").text() != "custom") || !t.get("input_schema").is('{') {
				return nil, errors.New("select unique names of existing application-defined tools")
			}
			seen[name] = true
			if t.get(spec.key) != nil {
				return nil, errors.New("tool already defines the requested policy")
			}
			raw, err := json.Marshal(spec.setting)
			if err != nil {
				return nil, err
			}
			field := append([]byte(`,"`+spec.key+`":`), raw...)
			edits = append(edits, edit{t.end - 1, field})
		}
	}
	sort.SliceStable(edits, func(i, j int) bool { return edits[i].at < edits[j].at })
	var out bytes.Buffer
	last := 0
	for _, e := range edits {
		out.Write(body[last:e.at])
		out.Write(e.field)
		last = e.at
	}
	out.Write(body[last:])
	if out.Len() > MaxBytes {
		return nil, errors.New("tool configuration exceeds size limit")
	}
	return out.Bytes(), nil
}
