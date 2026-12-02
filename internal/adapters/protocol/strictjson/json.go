package strictjson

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

type Value struct {
	Start, End int
	Kind       byte
	String     string
	Fields     map[string]*Value
	Items      []*Value
}

func (v *Value) Is(kind byte) bool { return v != nil && v.Kind == kind }

func (v *Value) Get(key string) *Value {
	if v == nil {
		return nil
	}
	return v.Fields[key]
}

func (v *Value) Text() string {
	if v == nil {
		return ""
	}
	return v.String
}

// ValidateJSON rejects duplicate keys, lone UTF-16 surrogates, and malformed UTF-8.
func ValidateJSON(body []byte) error {
	_, err := Parse(body)
	return err
}

func Parse(body []byte) (*Value, error) {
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

func parseValue(dec *json.Decoder, body []byte, depth int, remaining *int) (*Value, error) {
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
	v := &Value{Start: start}
	switch t := token.(type) {
	case json.Delim:
		v.Kind = byte(t)
		switch t {
		case '{':
			v.Fields = make(map[string]*Value)
			for dec.More() {
				keyStart := int(dec.InputOffset())
				keyToken, err := dec.Token()
				key, ok := keyToken.(string)
				if err != nil || !ok || v.Fields[key] != nil || !validUnicode(key, body[keyStart:dec.InputOffset()]) {
					return nil, ErrInvalidJSON
				}
				v.Fields[key], err = parseValue(dec, body, depth+1, remaining)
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
				v.Items = append(v.Items, item)
			}
		default:
			return nil, ErrInvalidJSON
		}
		if _, err := dec.Token(); err != nil {
			return nil, ErrInvalidJSON
		}
	case string:
		v.Kind, v.String = '"', t
		if !validUnicode(t, body[start:dec.InputOffset()]) {
			return nil, ErrInvalidJSON
		}
	case json.Number:
		v.Kind, v.String = '#', string(t)
	case bool:
		v.Kind = 'f'
		if t {
			v.Kind = 't'
		}
	case nil:
		v.Kind = 'n'
	}
	v.End = int(dec.InputOffset())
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

func CanonicalHash(body []byte) (string, error) {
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
