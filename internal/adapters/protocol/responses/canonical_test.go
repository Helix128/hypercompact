package responses

import (
	"bytes"
	"encoding/json"
	"testing"
)

func TestCanonicalizeToolsAbsentOrEmpty(t *testing.T) {
	noTools := []byte("{\n  \"model\": \"gpt-5.4\",\n  \"input\": \"hello\"\n}")
	out, err := CanonicalizeTools(noTools)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(out, noTools) {
		t.Fatalf("expected byte-for-byte unchanged output when tools absent, got %q", out)
	}

	emptyTools := []byte("{\n  \"model\": \"gpt-5.4\",\n  \"tools\": [ ],\n  \"input\": \"hello\"\n}")
	out, err = CanonicalizeTools(emptyTools)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(out, emptyTools) {
		t.Fatalf("expected byte-for-byte unchanged output when tools empty, got %q", out)
	}
}

func TestCanonicalizeToolsSortsKeysRecursivelyAndPreservesOrder(t *testing.T) {
	reqA := []byte(`{
  "model": "gpt-5.4",
  "tools": [
    {
      "type": "function",
      "name": "zeta",
      "parameters": {
        "type": "object",
        "properties": {
          "z_arg": {"type": "string", "description": "last"},
          "a_arg": {"type": "integer", "minimum": 1}
        },
        "required": ["z_arg", "a_arg"]
      }
    },
    {
      "name": "alpha",
      "type": "function"
    }
  ],
  "input": [{"type": "reasoning", "encrypted_content": "opaque_blob"}]
}`)

	reqB := []byte(`{
  "model": "gpt-5.4",
  "tools": [
    {
      "parameters": {
        "required": ["z_arg", "a_arg"],
        "properties": {
          "a_arg": {"minimum": 1, "type": "integer"},
          "z_arg": {"description": "last", "type": "string"}
        },
        "type": "object"
      },
      "name": "zeta",
      "type": "function"
    },
    {
      "type": "function",
      "name": "alpha"
    }
  ],
  "input": [{"type": "reasoning", "encrypted_content": "opaque_blob"}]
}`)

	canonA, err := CanonicalizeTools(reqA)
	if err != nil {
		t.Fatal(err)
	}
	canonB, err := CanonicalizeTools(reqB)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(canonA, canonB) {
		t.Fatalf("expected identical canonicalized payloads:\nA: %s\nB: %s", canonA, canonB)
	}

	// Verify array element order is preserved (zeta before alpha).
	var parsed struct {
		Tools []struct {
			Name string `json:"name"`
		} `json:"tools"`
	}
	if err := json.Unmarshal(canonA, &parsed); err != nil {
		t.Fatal(err)
	}
	if len(parsed.Tools) != 2 || parsed.Tools[0].Name != "zeta" || parsed.Tools[1].Name != "alpha" {
		t.Fatalf("expected tools array order [zeta, alpha], got %+v", parsed.Tools)
	}

	// Verify other top-level fields and formatting are preserved.
	if !bytes.Contains(canonA, []byte("\"input\": [{\"type\": \"reasoning\", \"encrypted_content\": \"opaque_blob\"}]")) {
		t.Fatalf("expected non-tools fields to be preserved byte-for-byte, got %s", canonA)
	}
}

func TestPrepareCanonicalizesToolsWithAndWithoutReplacements(t *testing.T) {
	body := []byte(`{"model":"gpt-5.4","tools":[{"type":"function","name":"exec","parameters":{"type":"object","properties":{"b":{"type":"string"},"a":{"type":"integer"}}}}],"input":[{"type":"function_call","call_id":"c1","name":"exec","arguments":"{}"},{"type":"function_call_output","call_id":"c1","output":"raw"}]}`)

	// Without replacements, tools should still be canonicalized.
	outNoRepl, err := Prepare(body, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(outNoRepl, []byte(`"properties":{"a":{"type":"integer"},"b":{"type":"string"}}`)) {
		t.Fatalf("expected Prepare without replacements to canonicalize tools, got %s", outNoRepl)
	}

	// With replacements, both tools canonicalization and output patching apply.
	outRepl, err := Prepare(body, map[string]string{"c1": "patched"})
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(outRepl, []byte(`"properties":{"a":{"type":"integer"},"b":{"type":"string"}}`)) {
		t.Fatalf("expected Prepare with replacements to canonicalize tools, got %s", outRepl)
	}
	if !bytes.Contains(outRepl, []byte(`"output":"patched"`)) {
		t.Fatalf("expected Prepare to patch output, got %s", outRepl)
	}
}

func TestCanonicalizeToolsRejectsDuplicateKeys(t *testing.T) {
	if _, err := CanonicalizeTools([]byte(`{"model":"gpt-5.4","model":"other"}`)); err == nil {
		t.Fatal("expected duplicate key error")
	}
}
