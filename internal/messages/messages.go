// Package messages prepares local tool results for the native Claude Messages API.
package messages

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strconv"
	"unicode/utf8"
)

var (
	invalidRequest = errors.New("invalid Messages request")
	ambiguousIDs   = errors.New("duplicate Messages tool ID")
	divergent      = errors.New("recorded projection does not match a Messages tool result")
)

// Result is a supported Bash tool result paired with its immediately preceding
// call. Latest identifies results eligible for a first projection. The caller
// must verify the stored Signature and its independent execution record.
type Result struct {
	ID, Name, Command, Signature, Text string
	Latest                             bool
}

type indexedResult struct {
	Result
	content *value
}

// Results identifies supported results, including history needed to replay existing projections.
func Results(body []byte) ([]Result, error) {
	indexed, _, err := indexResults(body)
	if err != nil {
		return nil, err
	}
	results := make([]Result, 0, len(indexed))
	for _, result := range indexed {
		results = append(results, result.Result)
	}
	return results, nil
}

// Prepare substitutes previously verified decisions, preserving every byte
// outside the selected content strings. The caller may commit new decisions
// only for Results marked Latest and must verify history against its state.
// Decisions absent from both the calls and results may belong to a history
// window removed by the application's native compaction.
func Prepare(body []byte, decisions map[string]string) ([]byte, error) {
	results, seen, err := indexResults(body)
	if err != nil {
		return nil, err
	}
	matched := make(map[string]bool)
	var output bytes.Buffer
	var end int
	for _, result := range results {
		projection, ok := decisions[result.ID]
		if !ok {
			continue
		}
		matched[result.ID] = true
		if projection == result.Text {
			continue
		}
		if len(projection) > MaxBytes || !utf8.ValidString(projection) {
			return nil, divergent
		}
		encoded, err := json.Marshal(projection)
		if err != nil {
			return nil, err
		}
		output.Write(body[end:result.content.start])
		output.Write(encoded)
		end = result.content.end
		if output.Len() > MaxBytes {
			return nil, divergent
		}
	}
	for id := range decisions {
		if seen[id] != 0 && !matched[id] {
			return nil, divergent
		}
	}
	if end == 0 {
		return body, nil
	}
	output.Write(body[end:])
	if output.Len() > MaxBytes {
		return nil, divergent
	}
	return output.Bytes(), nil
}

func indexResults(body []byte) ([]indexedResult, map[string]byte, error) {
	messages, err := requestMessages(body)
	if err != nil {
		return nil, nil, err
	}
	seen := make(map[string]byte)
	for _, msg := range messages.items {
		content := msg.get("content")
		if !content.is('[') {
			continue
		}
		for _, block := range content.items {
			key := "id"
			bit := byte(1)
			switch block.get("type").text() {
			case "tool_use", "server_tool_use":
			case "tool_result":
				key, bit = "tool_use_id", 2
			default:
				continue
			}
			id := block.get(key).text()
			if id == "" {
				continue
			}
			if seen[id]&bit != 0 {
				return nil, nil, ambiguousIDs
			}
			seen[id] |= bit
		}
	}

	var results []indexedResult
	for i := 1; i < len(messages.items); i++ {
		assistant, user := messages.items[i-1], messages.items[i]
		if assistant.get("role").text() != "assistant" || user.get("role").text() != "user" {
			continue
		}
		group, err := adjacentResults(body, assistant.get("content"), user.get("content"), i == len(messages.items)-1)
		if err != nil {
			return nil, nil, err
		}
		results = append(results, group...)
	}
	return results, seen, nil
}

func adjacentResults(body []byte, calls, results *value, latest bool) ([]indexedResult, error) {
	if !calls.is('[') || !results.is('[') {
		return nil, nil
	}
	local := make(map[string]*value)
	for _, block := range calls.items {
		if block.get("type").text() != "tool_use" {
			continue
		}
		id := block.get("id").text()
		if id == "" || block.get("name").text() == "" || !block.get("input").is('{') {
			return nil, nil
		}
		local[id] = block
	}
	var count int
	var matched []indexedResult
	for i, block := range results.items {
		if block.get("type").text() != "tool_result" {
			continue
		}
		id := block.get("tool_use_id").text()
		call := local[id]
		if call == nil || i != count {
			return nil, nil
		}
		count++
		name := call.get("name").text()
		command := call.get("input").get("command")
		if (name != "Bash" && name != "bash") || !command.is('"') || !supportedCall(call) || !supportedResult(block) {
			continue
		}
		signature, err := canonicalHash(body[call.start:call.end])
		if err != nil {
			return nil, err
		}
		content := block.get("content")
		matched = append(matched, indexedResult{
			Result:  Result{ID: id, Name: name, Command: command.text(), Signature: signature, Text: content.text(), Latest: latest},
			content: content,
		})
	}
	if count != len(local) {
		return nil, nil
	}
	return matched, nil
}

func supportedCall(block *value) bool {
	if caller := block.get("caller"); caller != nil && (caller.get("type").text() != "direct" || len(caller.fields) != 1) {
		return false
	}
	for key := range block.fields {
		switch key {
		case "type", "id", "name", "input", "caller", "cache_control":
		default:
			return false
		}
	}
	for key, input := range block.get("input").fields {
		switch key {
		case "command", "description":
			if !input.is('"') {
				return false
			}
		case "run_in_background", "restart":
			if !input.is('f') {
				return false
			}
		case "timeout":
			if _, err := strconv.ParseUint(input.text(), 10, 64); !input.is('#') || err != nil {
				return false
			}
		default:
			return false
		}
	}
	return true
}

func supportedResult(block *value) bool {
	if !block.get("content").is('"') || (block.get("is_error") != nil && !block.get("is_error").is('f')) {
		return false
	}
	for key := range block.fields {
		switch key {
		case "type", "tool_use_id", "content", "is_error", "cache_control":
		default:
			return false
		}
	}
	return true
}

func canonicalHash(body []byte) (string, error) {
	var data any
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.UseNumber()
	if err := dec.Decode(&data); err != nil {
		return "", invalidJSON
	}
	canonical, err := json.Marshal(data)
	if err != nil {
		return "", invalidJSON
	}
	digest := sha256.Sum256(canonical)
	return hex.EncodeToString(digest[:]), nil
}
