package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"

	"hypercompact/internal/domain/skills"
)

type stubService struct {
	idx skills.Index
}

func (s stubService) Search(query string, limit int) ([]skills.SearchHit, error) {
	return skills.Search(s.idx, query, limit), nil
}

func (s stubService) Open(skill string, nodes []string, maxTokens int) (skills.OpenResult, error) {
	return skills.OpenNodes(s.idx, skill, nodes, maxTokens)
}

func TestServeStdioSession(t *testing.T) {
	doc := skills.ParseSkillMarkdown("deploy-k8s", "/tmp/deploy-k8s/SKILL.md", "/tmp", `---
name: deploy-k8s
description: Deploy Kubernetes services.
---
## Canary
Shift traffic 10% then 50%.
## Rollback
Use kubectl rollout undo.
`, nil)
	svc := stubService{idx: skills.Index{Version: 1, Skills: []skills.SkillDoc{doc}}}

	input := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2024-11-05"}}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"skill_search","arguments":{"query":"canary"}}}`,
		`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"skill_open","arguments":{"skill":"deploy-k8s","nodes":["s2-rollback"]}}}`,
		`{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"nope","arguments":{}}}`,
	}, "\n") + "\n"

	var out bytes.Buffer
	if err := ServeStdio(context.Background(), strings.NewReader(input), &out, svc, nil); err != nil {
		t.Fatal(err)
	}

	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 5 {
		t.Fatalf("expected 5 responses (notification produces none), got %d:\n%s", len(lines), out.String())
	}

	var listResp struct {
		Result struct {
			Tools []toolDef `json:"tools"`
		} `json:"result"`
	}
	if err := json.Unmarshal([]byte(lines[1]), &listResp); err != nil {
		t.Fatal(err)
	}
	if len(listResp.Result.Tools) != 2 {
		t.Fatalf("expected 2 tools, got %d", len(listResp.Result.Tools))
	}

	var searchResp struct {
		Result callToolResult `json:"result"`
	}
	if err := json.Unmarshal([]byte(lines[2]), &searchResp); err != nil {
		t.Fatal(err)
	}
	if searchResp.Result.IsError || !strings.Contains(searchResp.Result.Content[0].Text, "deploy-k8s") {
		t.Fatalf("unexpected search result: %+v", searchResp.Result)
	}

	var openResp struct {
		Result callToolResult `json:"result"`
	}
	if err := json.Unmarshal([]byte(lines[3]), &openResp); err != nil {
		t.Fatal(err)
	}
	if openResp.Result.IsError || !strings.Contains(openResp.Result.Content[0].Text, "kubectl rollout undo") {
		t.Fatalf("unexpected open result: %+v", openResp.Result)
	}

	var unknownResp struct {
		Result callToolResult `json:"result"`
	}
	if err := json.Unmarshal([]byte(lines[4]), &unknownResp); err != nil {
		t.Fatal(err)
	}
	if !unknownResp.Result.IsError {
		t.Fatalf("expected IsError=true for unknown tool")
	}
}

func TestServeStdioOversizedLineKeepsServing(t *testing.T) {
	big := strings.Repeat("x", maxLineBytes+10)
	input := big + "\n" + `{"jsonrpc":"2.0","id":7,"method":"tools/list"}` + "\n"
	var out bytes.Buffer
	if err := ServeStdio(context.Background(), strings.NewReader(input), &out, stubService{}, nil); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 2 {
		t.Fatalf("want 2 responses, got %d: %.200s", len(lines), out.String())
	}
	if !strings.Contains(lines[0], `"code":-32600`) || !strings.Contains(lines[1], `"id":7`) {
		t.Fatalf("unexpected responses: %.300s", out.String())
	}
}
