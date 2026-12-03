package responses

import (
	"bytes"
	"encoding/json"
	"errors"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"hypercompact/internal/adapters/protocol/strictjson"
)

var (
	ErrInvalidRequest = errors.New("invalid Responses API request")
	ErrDiverged       = errors.New("recorded projection does not match Responses tool output")
)

var cargoCommand = regexp.MustCompile(`^(?:/[A-Za-z0-9_./-]+/)?cargo (?:build|check|test)(?: [A-Za-z0-9_.=/:-]+)*(?: 2>&1)?$`)

type indexedOutput struct {
	Result
	outputVal *strictjson.Value
}

// CallSignature returns a canonical SHA-256 fingerprint for a function_call.
func CallSignature(callID, name, arguments string) (string, error) {
	if callID == "" || name == "" {
		return "", ErrInvalidRequest
	}
	raw, err := json.Marshal(map[string]string{
		"arguments": arguments,
		"call_id":   callID,
		"name":      name,
	})
	if err != nil {
		return "", err
	}
	return strictjson.CanonicalHash(raw)
}

// Inspect parses a Responses API request and identifies function_call_output items.
func Inspect(body []byte) (RequestInfo, error) {
	root, indexed, _, err := inspectIndexed(body)
	if err != nil {
		return RequestInfo{}, err
	}
	info := RequestInfo{
		Model:              root.Get("model").Text(),
		PreviousResponseID: root.Get("previous_response_id").Text(),
		HasInputArray:      root.Get("input").Is('['),
	}
	info.Results = make([]Result, 0, len(indexed))
	for _, item := range indexed {
		info.Results = append(info.Results, item.Result)
		if strings.Contains(item.Output, "[hypercompact: ") {
			info.OrphanMarkers = append(info.OrphanMarkers, item.CallID)
		}
	}
	if input := root.Get("input"); input.Is('[') {
		for _, item := range input.Items {
			if t := item.Get("type").Text(); t == "compaction" || t == "compaction_summary" {
				b, err := strictjson.CanonicalHash(body[item.Start:item.End])
				if err != nil {
					return RequestInfo{}, err
				}
				info.CompactionBoundary = b
				break
			}
		}
	}
	return info, nil
}

// Prepare canonicalizes tool schemas and patches only the selected
// function_call_output.output string values, preserving all other bytes
// (reasoning, encrypted_content, compaction, whitespace).
func Prepare(body []byte, replacements map[string]string) ([]byte, error) {
	canonicalBody, err := CanonicalizeTools(body)
	if err != nil {
		return nil, err
	}
	if len(replacements) == 0 {
		return canonicalBody, nil
	}
	_, indexed, seenOutputs, err := inspectIndexed(canonicalBody)
	if err != nil {
		return nil, err
	}
	matched := make(map[string]bool, len(replacements))
	var out bytes.Buffer
	var cursor int
	for _, item := range indexed {
		repl, ok := replacements[item.CallID]
		if !ok {
			continue
		}
		matched[item.CallID] = true
		if repl == item.Output {
			continue
		}
		if len(repl) > MaxBytes || !utf8.ValidString(repl) {
			return nil, ErrDiverged
		}
		encoded, err := json.Marshal(repl)
		if err != nil {
			return nil, err
		}
		out.Write(canonicalBody[cursor:item.outputVal.Start])
		out.Write(encoded)
		cursor = item.outputVal.End
		if out.Len() > MaxBytes {
			return nil, ErrDiverged
		}
	}
	for id := range replacements {
		if seenOutputs[id] && !matched[id] {
			return nil, ErrDiverged
		}
	}
	if cursor == 0 {
		return canonicalBody, nil
	}
	out.Write(canonicalBody[cursor:])
	if out.Len() > MaxBytes {
		return nil, ErrDiverged
	}
	return out.Bytes(), nil
}

func inspectIndexed(body []byte) (*strictjson.Value, []indexedOutput, map[string]bool, error) {
	root, err := strictjson.Parse(body)
	if err != nil {
		return nil, nil, nil, err
	}
	if !root.Is('{') {
		return nil, nil, nil, ErrInvalidRequest
	}
	input := root.Get("input")
	if input == nil || !input.Is('[') {
		return root, nil, map[string]bool{}, nil
	}

	calls := make(map[string]*strictjson.Value)
	seenOutputs := make(map[string]bool)

	// Find the trailing contiguous group of function_call_output items.
	trailingStart := len(input.Items)
	for i := len(input.Items) - 1; i >= 0; i-- {
		if input.Items[i].Get("type").Text() == "function_call_output" {
			trailingStart = i
		} else {
			break
		}
	}

	var indexed []indexedOutput
	for i, item := range input.Items {
		switch item.Get("type").Text() {
		case "function_call":
			cid := item.Get("call_id").Text()
			if cid == "" || calls[cid] != nil {
				return nil, nil, nil, ErrInvalidRequest
			}
			calls[cid] = item
		case "function_call_output":
			cid := item.Get("call_id").Text()
			if cid == "" || seenOutputs[cid] {
				return nil, nil, nil, ErrInvalidRequest
			}
			seenOutputs[cid] = true
			outVal := item.Get("output")
			if !outVal.Is('"') {
				continue
			}
			res := Result{
				CallID: cid,
				Output: outVal.Text(),
				Latest: i >= trailingStart,
			}
			if call := calls[cid]; call != nil && supportedOutputItem(item) {
				if cmd, sig, ok := inspectShellCall(call); ok {
					res.ToolName = call.Get("name").Text()
					res.Command = cmd
					res.CallSignature = sig
					if prefix, bodyText, ok := UnwrapShellOutput(res.Output); ok {
						res.Prefix = prefix
						res.Body = bodyText
						res.EligibleShell = true
					}
				}
			}
			indexed = append(indexed, indexedOutput{Result: res, outputVal: outVal})
		}
	}
	return root, indexed, seenOutputs, nil
}

func supportedOutputItem(item *strictjson.Value) bool {
	for k, v := range item.Fields {
		switch k {
		case "type", "call_id", "output", "id":
			if !v.Is('"') {
				return false
			}
		case "status":
			if v.Text() != "completed" {
				return false
			}
		default:
			return false
		}
	}
	return true
}

func inspectShellCall(call *strictjson.Value) (command, sig string, ok bool) {
	name := call.Get("name").Text()
	if name != "exec_command" && name != "shell_command" {
		return "", "", false
	}
	cid := call.Get("call_id").Text()
	argsVal := call.Get("arguments")
	if !argsVal.Is('"') {
		return "", "", false
	}
	argsNode, err := strictjson.Parse([]byte(argsVal.Text()))
	if err != nil || !argsNode.Is('{') {
		return "", "", false
	}
	if name == "exec_command" {
		cmdVal := argsNode.Get("cmd")
		if !cmdVal.Is('"') {
			return "", "", false
		}
		for k, v := range argsNode.Fields {
			switch k {
			case "cmd", "workdir", "shell":
				if !v.Is('"') {
					return "", "", false
				}
			case "login":
				if !v.Is('t') && !v.Is('f') {
					return "", "", false
				}
			case "tty":
				if !v.Is('f') {
					return "", "", false
				}
			case "yield_time_ms", "max_output_tokens":
				if _, err := strconv.ParseUint(v.Text(), 10, 64); !v.Is('#') || err != nil {
					return "", "", false
				}
			case "sandbox_permissions":
				if v.Text() != "use_default" {
					return "", "", false
				}
			default:
				return "", "", false
			}
		}
		command = cmdVal.Text()
	} else {
		cmdVal := argsNode.Get("command")
		if !cmdVal.Is('"') {
			return "", "", false
		}
		for k, v := range argsNode.Fields {
			switch k {
			case "command", "workdir":
				if !v.Is('"') {
					return "", "", false
				}
			case "login":
				if !v.Is('t') && !v.Is('f') {
					return "", "", false
				}
			case "timeout_ms":
				if _, err := strconv.ParseUint(v.Text(), 10, 64); !v.Is('#') || err != nil {
					return "", "", false
				}
			case "sandbox_permissions":
				if v.Text() != "use_default" {
					return "", "", false
				}
			default:
				return "", "", false
			}
		}
		command = cmdVal.Text()
	}
	if !cargoCommand.MatchString(command) {
		return "", "", false
	}
	sig, err = CallSignature(cid, name, argsVal.Text())
	if err != nil {
		return "", "", false
	}
	return command, sig, true
}

// UnwrapShellOutput validates Codex's exec_command/shell_command output wrapper
// and separates its metadata prefix from the command's raw output body.
// Commands that are still running, exited nonzero, or were truncated by the
// client are rejected (ok == false) so they remain untouched.
func UnwrapShellOutput(output string) (prefix, body string, ok bool) {
	if !utf8.ValidString(output) {
		return "", "", false
	}
	const marker = "Output:\n"
	idx := strings.Index(output, marker)
	if idx < 0 {
		return "", "", false
	}
	header := output[:idx]
	body = output[idx+len(marker):]
	prefix = output[:idx+len(marker)]

	if body == "" {
		return "", "", false
	}
	for _, frag := range []string{
		"tokens truncated",
		"chars truncated",
		"Warning: truncated output",
		"<truncated omitted_approx_tokens=",
	} {
		if strings.Contains(body, frag) {
			return "", "", false
		}
	}

	var seenChunk, seenWall, seenExit0, seenOrig bool
	lines := strings.Split(strings.TrimSuffix(header, "\n"), "\n")
	if header == "" {
		return "", "", false
	}
	for _, line := range lines {
		switch {
		case strings.HasPrefix(line, "Chunk ID: "):
			if seenChunk || len(line) <= len("Chunk ID: ") {
				return "", "", false
			}
			seenChunk = true
		case strings.HasPrefix(line, "Wall time: "):
			if seenWall || !strings.HasSuffix(line, " seconds") {
				return "", "", false
			}
			seenWall = true
		case line == "Process exited with code 0":
			if seenExit0 {
				return "", "", false
			}
			seenExit0 = true
		case strings.HasPrefix(line, "Original token count: "):
			if seenOrig {
				return "", "", false
			}
			n := strings.TrimPrefix(line, "Original token count: ")
			if _, err := strconv.ParseUint(n, 10, 64); err != nil {
				return "", "", false
			}
			seenOrig = true
		default:
			return "", "", false
		}
	}
	if !seenExit0 {
		return "", "", false
	}
	return prefix, body, true
}

// Prefix hashes each item in the Responses API `input` array (or string) in order.
func Prefix(body []byte) ([]string, error) {
	root, err := strictjson.Parse(body)
	if err != nil {
		return nil, err
	}
	input := root.Get("input")
	if input == nil {
		return nil, ErrInvalidRequest
	}
	if input.Is('"') {
		h, err := strictjson.CanonicalHash(body[input.Start:input.End])
		if err != nil {
			return nil, err
		}
		return []string{h}, nil
	}
	if !input.Is('[') {
		return nil, ErrInvalidRequest
	}
	items := make([]string, len(input.Items))
	for i, item := range input.Items {
		items[i], err = strictjson.CanonicalHash(body[item.Start:item.End])
		if err != nil {
			return nil, err
		}
	}
	return items, nil
}

// PolicyDigest fingerprints the stable request configuration outside `input`.
func PolicyDigest(body []byte) (string, error) {
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(body, &raw); err != nil {
		return "", ErrInvalidJSON
	}
	stable := make(map[string]json.RawMessage)
	for _, key := range []string{"model", "instructions", "tool_choice", "parallel_tool_calls", "reasoning"} {
		if v, ok := raw[key]; ok {
			stable[key] = v
		}
	}
	b, err := json.Marshal(stable)
	if err != nil {
		return "", err
	}
	return strictjson.CanonicalHash(b)
}
