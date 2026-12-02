// Package responses inspects and patches OpenAI Responses API payloads.
package responses

import (
	"hypercompact/internal/adapters/protocol/strictjson"
	"hypercompact/internal/application/proxy"
)

const MaxBytes = strictjson.MaxBytes

var ErrInvalidJSON = strictjson.ErrInvalidJSON

type Result = proxy.Result
type RequestInfo = proxy.RequestInfo
type Usage = proxy.Usage
type ParsedResponse = proxy.ParsedResponse

func ValidateJSON(body []byte) error { return strictjson.ValidateJSON(body) }

// Codec implements the relay application's provider operations.
type Codec struct{}

func (Codec) ValidateJSON(body []byte) error           { return ValidateJSON(body) }
func (Codec) Inspect(body []byte) (RequestInfo, error) { return Inspect(body) }
func (Codec) Prepare(body []byte, replacements map[string]string) ([]byte, error) {
	return Prepare(body, replacements)
}
func (Codec) Prefix(body []byte) ([]string, error)     { return Prefix(body) }
func (Codec) PolicyDigest(body []byte) (string, error) { return PolicyDigest(body) }
