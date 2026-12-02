// Package responses inspects and patches OpenAI Responses API payloads
// without altering surrounding fields, reasoning blocks, or metadata.
package responses

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"strconv"
	"strings"
	"unicode/utf8"
)

// MaxBytes bounds the Responses API requests and responses inspected locally.
const MaxBytes = 4 << 20

var ErrInvalidJSON = errors.New("invalid or ambiguous Responses JSON")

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

// ValidateJSON rejects duplicate keys, lone UTF-16 surrogates, and malformed UTF-8.
func ValidateJSON(body []byte) error {
	_, err := parseJSON(body)
	return err
}

func parseJSON(body []byte) (*value, error) {
	if len(body) > MaxBytes || !utf8.Valid(body) {
		return nil, ErrInvalidJSON
	}
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.UseNumber()
	remaining := 200000
	root, err := parseValue(dec, body, 0, &remaining)
	if err != nil {
		return nil, ErrInvalidJSON
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, ErrInvalidJSON
	}
	return root, nil
}

func parseValue(dec *json.Decoder, body []byte, depth int, remaining *int) (*value, error) {
	*remaining--
	if depth > 256 || *remaining < 0 {
		return nil, ErrInvalidJSON
	}
	start := int(dec.InputOffset())
	for start < len(body) && strings.IndexByte(" \t\n\r,:", body[start]) >= 0 {
		start++
	}
	token, err := dec.Token()
	if err != nil {
		return nil, ErrInvalidJSON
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
					return nil, ErrInvalidJSON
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
			return nil, ErrInvalidJSON
		}
		if _, err := dec.Token(); err != nil {
			return nil, ErrInvalidJSON
		}
	case string:
		v.kind, v.str = '"', t
		if !validUnicode(t, body[start:dec.InputOffset()]) {
			return nil, ErrInvalidJSON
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
		if i+4 >= len(raw) {
			return false
		}
		code, err := strconv.ParseUint(string(raw[i+1:i+5]), 16, 16)
		if err != nil {
			return false
		}
		i += 4
		if code < 0xd800 || code > 0xdfff {
			continue
		}
		if code > 0xdbff || i+6 >= len(raw) || raw[i+1] != '\\' || raw[i+2] != 'u' {
			return false
		}
		low, err := strconv.ParseUint(string(raw[i+3:i+7]), 16, 16)
		if err != nil || low < 0xdc00 || low > 0xdfff {
			return false
		}
		i += 6
	}
	return true
}

func canonicalHash(body []byte) (string, error) {
	var data any
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.UseNumber()
	if err := dec.Decode(&data); err != nil {
		return "", ErrInvalidJSON
	}
	canonical, err := json.Marshal(data)
	if err != nil {
		return "", ErrInvalidJSON
	}
	digest := sha256.Sum256(canonical)
	return hex.EncodeToString(digest[:]), nil
}
