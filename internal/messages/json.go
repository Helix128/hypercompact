package messages

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"strconv"
	"strings"
	"unicode/utf8"
)

// MaxBytes bounds the requests and responses this adapter indexes.
const MaxBytes = 8 << 20

var invalidJSON = errors.New("invalid or ambiguous Messages JSON")

// A value retains the exact byte span so a projection can replace one string
// without re-encoding the surrounding prompt.
type value struct {
	start, end int
	kind       byte
	str        string
	fields     map[string]*value
	items      []*value
}

func (v *value) is(kind byte) bool { return v != nil && v.kind == kind }

func (v *value) get(key string) *value {
	if v == nil {
		return nil
	}
	return v.fields[key]
}

func (v *value) text() string {
	if v == nil {
		return ""
	}
	return v.str
}

// ValidateJSON rejects duplicate keys and malformed Unicode without rewriting the input.
func ValidateJSON(body []byte) error {
	_, err := parseJSON(body)
	return err
}

func parseJSON(body []byte) (*value, error) {
	if len(body) > MaxBytes || !utf8.Valid(body) {
		return nil, invalidJSON
	}
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.UseNumber()
	remaining := 200000
	root, err := parseValue(dec, body, 0, &remaining)
	if err != nil {
		return nil, invalidJSON
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, invalidJSON
	}
	return root, nil
}

func parseValue(dec *json.Decoder, body []byte, depth int, remaining *int) (*value, error) {
	// shortcut: cap supported nesting conservatively, increase if a native schema needs more.
	*remaining--
	if depth > 256 || *remaining < 0 {
		return nil, invalidJSON
	}
	start := int(dec.InputOffset())
	for start < len(body) && strings.IndexByte(" \t\n\r,:", body[start]) >= 0 {
		start++
	}
	token, err := dec.Token()
	if err != nil {
		return nil, invalidJSON
	}
	v := &value{start: start}
	switch t := token.(type) {
	case json.Delim:
		v.kind = byte(t)
		switch t {
		case '{':
			v.fields = make(map[string]*value)
			for dec.More() {
				keyStart := int(dec.InputOffset())
				keyToken, err := dec.Token()
				key, ok := keyToken.(string)
				if err != nil || !ok || v.fields[key] != nil || !validUnicode(key, body[keyStart:dec.InputOffset()]) {
					return nil, invalidJSON
				}
				v.fields[key], err = parseValue(dec, body, depth+1, remaining)
				if err != nil {
					return nil, err
				}
			}
		case '[':
			for dec.More() {
				item, err := parseValue(dec, body, depth+1, remaining)
				if err != nil {
					return nil, err
				}
				v.items = append(v.items, item)
			}
		default:
			return nil, invalidJSON
		}
		if _, err := dec.Token(); err != nil {
			return nil, invalidJSON
		}
	case string:
		v.kind, v.str = '"', t
		if !validUnicode(t, body[start:dec.InputOffset()]) {
			return nil, invalidJSON
		}
	case json.Number:
		v.kind, v.str = '#', string(t)
	case bool:
		v.kind = 'f'
		if t {
			v.kind = 't'
		}
	case nil:
		v.kind = 'n'
	}
	v.end = int(dec.InputOffset())
	return v, nil
}

func validUnicode(decoded string, raw []byte) bool {
	// encoding/json replaces lone UTF-16 surrogates with U+FFFD, which would
	// otherwise make distinct inputs share one signature.
	if !strings.ContainsRune(decoded, utf8.RuneError) {
		return true
	}
	for i := 0; i+1 < len(raw); i++ {
		if raw[i] != '\\' {
			continue
		}
		i++
		if raw[i] != 'u' {
			continue
		}
		code, _ := strconv.ParseUint(string(raw[i+1:i+5]), 16, 16)
		i += 4
		if code < 0xd800 || code > 0xdfff {
			continue
		}
		if code > 0xdbff || i+6 >= len(raw) || raw[i+1] != '\\' || raw[i+2] != 'u' {
			return false
		}
		low, _ := strconv.ParseUint(string(raw[i+3:i+7]), 16, 16)
		if low < 0xdc00 || low > 0xdfff {
			return false
		}
		i += 6
	}
	return true
}
