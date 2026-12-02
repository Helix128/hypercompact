package messages

import (
	"bytes"
	"encoding/json"
	"errors"
	"strconv"
	"unicode/utf8"
)

var invalidResponse = errors.New("incomplete or unsupported Messages response")

type localCall struct {
	name, signature string
}

type responseDetails struct {
	calls           map[string]localCall
	model, boundary string
}

// Calls identifies native local tool_use blocks in a completed tool-use response.
// Both Messages JSON and the native SSE event stream are accepted.
func Calls(response []byte) (map[string]string, error) {
	details, err := completedResponse(response)
	if err != nil {
		return nil, err
	}
	names := make(map[string]string, len(details.calls))
	for id, call := range details.calls {
		names[id] = call.name
	}
	return names, nil
}

// CallSignatures pairs the same IDs as Calls with a SHA-256 of each canonical tool_use block.
func CallSignatures(response []byte) (map[string]string, error) {
	details, err := completedResponse(response)
	if err != nil {
		return nil, err
	}
	return signatures(details.calls), nil
}

// CallSignaturesForModel records calls only when the provider resolved the
// requested model exactly. Responses without a match remain usable.
func CallSignaturesForModel(response []byte, expected string) (map[string]string, error) {
	details, err := completedResponse(response)
	if err != nil {
		return nil, err
	}
	if details.model == "" || details.model != expected {
		return map[string]string{}, nil
	}
	return signatures(details.calls), nil
}

// ResponseBoundary identifies a completed signed on-demand compaction result.
func ResponseBoundary(response []byte) (string, error) {
	details, err := completedResponse(response)
	return details.boundary, err
}

// ResponseBoundaryForModel additionally verifies the provider's resolved model.
func ResponseBoundaryForModel(response []byte, expected string) (string, error) {
	details, err := completedResponse(response)
	if err != nil || details.model == "" || details.model != expected {
		return "", err
	}
	return details.boundary, nil
}

func signatures(calls map[string]localCall) map[string]string {
	signatures := make(map[string]string, len(calls))
	for id, call := range calls {
		signatures[id] = call.signature
	}
	return signatures
}

func completedResponse(response []byte) (responseDetails, error) {
	if len(response) > MaxBytes || !utf8.Valid(response) {
		return responseDetails{}, invalidResponse
	}
	if !bytes.HasPrefix(bytes.TrimSpace(response), []byte("{")) {
		return streamCalls(response)
	}
	root, err := parseJSON(response)
	if err != nil {
		return responseDetails{}, err
	}
	content := root.get("content")
	stop := root.get("stop_reason").text()
	model := root.get("model").text()
	if root.get("type").text() != "message" || root.get("role").text() != "assistant" || !content.is('[') || stop == "" {
		return responseDetails{}, invalidResponse
	}
	details := responseDetails{model: model}
	if stop == "compaction" && len(content.items) == 1 {
		details.boundary, err = signedBoundary(response, content.items[0])
		return details, err
	}
	if stop != "tool_use" {
		return details, nil
	}
	details.calls = make(map[string]localCall)
	ids := make(map[string]bool)
	for _, block := range content.items {
		switch block.get("type").text() {
		case "tool_use", "server_tool_use":
			if err := noteCallID(block, ids); err != nil {
				return responseDetails{}, err
			}
			if block.get("type").text() == "tool_use" {
				if err := saveLocalCall(response[block.start:block.end], block, details.calls); err != nil {
					return responseDetails{}, err
				}
			}
		}
	}
	return details, nil
}

func noteCallID(block *value, ids map[string]bool) error {
	id := block.get("id").text()
	if id == "" {
		return invalidResponse
	}
	if ids[id] {
		return ambiguousIDs
	}
	ids[id] = true
	return nil
}

func saveLocalCall(raw []byte, block *value, calls map[string]localCall) error {
	name := block.get("name").text()
	if name == "" || !block.get("input").is('{') {
		return invalidResponse
	}
	signature, err := canonicalHash(raw)
	if err != nil {
		return err
	}
	calls[block.get("id").text()] = localCall{name: name, signature: signature}
	return nil
}

type streamBlock struct {
	raw     []byte
	block   *value
	input   bytes.Buffer
	hasJSON bool
}

type streamState struct {
	started, finalizing, finished bool
	stopReason, model, boundary   string
	nextIndex                     int
	open                          map[int]*streamBlock
	calls                         map[string]localCall
	ids                           map[string]bool
}

func streamCalls(response []byte) (responseDetails, error) {
	state := streamState{open: make(map[int]*streamBlock), calls: make(map[string]localCall), ids: make(map[string]bool)}
	complete, err := WalkEvents(response, state.event)
	if err != nil {
		return responseDetails{}, err
	}
	if !state.finished || !complete {
		return responseDetails{}, invalidResponse
	}
	details := responseDetails{model: state.model}
	if state.stopReason == "tool_use" {
		details.calls = state.calls
	}
	if state.stopReason == "compaction" && state.nextIndex == 1 {
		details.boundary = state.boundary
	}
	return details, nil
}

func (s *streamState) event(event string, data []byte) error {
	root, err := parseJSON(data)
	if err != nil {
		return err
	}
	kind := root.get("type").text()
	if event != "" && event != kind {
		return invalidResponse
	}
	if kind == "ping" {
		return nil
	}
	if s.finished || (!s.started && kind != "message_start") {
		return invalidResponse
	}
	switch kind {
	case "message_start":
		message := root.get("message")
		content := message.get("content")
		if s.started || message.get("type").text() != "message" || message.get("role").text() != "assistant" ||
			!content.is('[') || len(content.items) != 0 {
			return invalidResponse
		}
		s.started = true
		s.model = message.get("model").text()
	case "message_delta":
		delta := root.get("delta")
		stop := delta.get("stop_reason")
		if !delta.is('{') || len(s.open) != 0 {
			return invalidResponse
		}
		if stop != nil && !stop.is('n') {
			if stop.text() == "" || (s.stopReason != "" && stop.text() != s.stopReason) {
				return invalidResponse
			}
			s.stopReason = stop.text()
		}
		s.finalizing = true
	case "message_stop":
		if s.stopReason == "" {
			return invalidResponse
		}
		s.finished = true
	case "content_block_start", "content_block_delta", "content_block_stop":
		indexValue := root.get("index")
		index, err := strconv.Atoi(indexValue.text())
		if s.finalizing || !indexValue.is('#') || err != nil || index < 0 {
			return invalidResponse
		}
		return s.blockEvent(kind, index, root, data)
	default:
		return invalidResponse
	}
	return nil
}

func (s *streamState) blockEvent(kind string, index int, root *value, data []byte) error {
	open, exists := s.open[index]
	switch kind {
	case "content_block_start":
		block := root.get("content_block")
		blockType := block.get("type").text()
		if exists || index != s.nextIndex || blockType == "" {
			return invalidResponse
		}
		if blockType == "server_tool_use" || blockType == "tool_use" {
			if err := noteCallID(block, s.ids); err != nil {
				return err
			}
		}
		if blockType == "tool_use" {
			open = &streamBlock{raw: bytes.Clone(data[block.start:block.end]), block: block}
		}
		if blockType == "compaction" && index == 0 {
			var err error
			s.boundary, err = signedBoundary(data, block)
			if err != nil {
				return err
			}
		}
		s.open[index] = open
		s.nextIndex++
	case "content_block_delta":
		delta := root.get("delta")
		if !exists || delta.get("type").text() == "" {
			return invalidResponse
		}
		if index == 0 {
			s.boundary = ""
		}
		if open != nil {
			part := delta.get("partial_json")
			if delta.get("type").text() != "input_json_delta" || !part.is('"') {
				return invalidResponse
			}
			open.hasJSON = true
			open.input.WriteString(part.text())
		}
	case "content_block_stop":
		if !exists {
			return invalidResponse
		}
		if open != nil {
			if err := open.save(s.calls); err != nil {
				return err
			}
		}
		delete(s.open, index)
	}
	return nil
}

func (b *streamBlock) save(calls map[string]localCall) error {
	if !b.hasJSON {
		return saveLocalCall(b.raw, b.block, calls)
	}
	initial := b.block.get("input")
	if !initial.is('{') || len(initial.fields) != 0 {
		return invalidResponse
	}
	input, err := parseJSON(b.input.Bytes())
	if err != nil || !input.is('{') {
		return invalidResponse
	}
	var block map[string]json.RawMessage
	if err := json.Unmarshal(b.raw, &block); err != nil {
		return invalidResponse
	}
	block["input"] = b.input.Bytes()
	raw, err := json.Marshal(block)
	if err != nil {
		return invalidResponse
	}
	return saveLocalCall(raw, b.block, calls)
}

// WalkEvents visits complete SSE records. A trailing partial record is never attributed.
func WalkEvents(response []byte, visit func(string, []byte) error) (bool, error) {
	if len(response) > MaxBytes || !utf8.Valid(response) {
		return false, invalidResponse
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
		field, value, _ := bytes.Cut(line, []byte(":"))
		value = bytes.TrimPrefix(value, []byte(" "))
		switch string(field) {
		case "event":
			event = string(value)
		case "data":
			data.Write(value)
			data.WriteByte('\n')
		}
	}
	return data.Len() == 0 && event == "", nil
}
