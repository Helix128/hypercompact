package responses

import (
	"bytes"
	"encoding/json"

	"hypercompact/internal/adapters/protocol/strictjson"
)

// CanonicalizeTools deterministically sorts JSON object keys recursively inside
// the top-level "tools" array while preserving array element order and all other
// top-level fields. If "tools" is absent or empty, body is returned unchanged.
func CanonicalizeTools(body []byte) ([]byte, error) {
	root, err := strictjson.Parse(body)
	if err != nil {
		return nil, err
	}
	if !root.Is('{') {
		return nil, ErrInvalidRequest
	}
	tools := root.Get("tools")
	if tools == nil || !tools.Is('[') || len(tools.Items) == 0 {
		return body, nil
	}

	var parsed []any
	dec := json.NewDecoder(bytes.NewReader(body[tools.Start:tools.End]))
	dec.UseNumber()
	if err := dec.Decode(&parsed); err != nil {
		return nil, ErrInvalidJSON
	}
	canonicalTools, err := json.Marshal(parsed)
	if err != nil {
		return nil, ErrInvalidJSON
	}
	if bytes.Equal(canonicalTools, body[tools.Start:tools.End]) {
		return body, nil
	}

	var out bytes.Buffer
	out.Grow(len(body) - (tools.End - tools.Start) + len(canonicalTools))
	out.Write(body[:tools.Start])
	out.Write(canonicalTools)
	out.Write(body[tools.End:])
	if out.Len() > MaxBytes {
		return nil, ErrInvalidRequest
	}
	return out.Bytes(), nil
}
