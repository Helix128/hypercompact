package mcp

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strings"

	"hypercompact/internal/domain/skills"
)

// SkillService provides auto-synced skill search and selective module opening.
type SkillService interface {
	Search(query string, limit int) ([]skills.SearchHit, error)
	Open(skill string, nodes []string, maxTokens int) (skills.OpenResult, error)
}

type rpcRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type rpcResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type toolDef struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	InputSchema map[string]any  `json:"inputSchema"`
	Annotations map[string]bool `json:"annotations,omitempty"`
}

type toolCallParams struct {
	Name      string          `json:"name"`
	Arguments json.RawMessage `json:"arguments"`
}

type textContent struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

type callToolResult struct {
	Content []textContent `json:"content"`
	IsError bool          `json:"isError,omitempty"`
}

// ServeStdio runs a newline-delimited JSON-RPC 2.0 MCP server exposing skills and optionally workspace evidence.
func ServeStdio(ctx context.Context, in io.Reader, out io.Writer, svc SkillService, evidence OriginalReader) error {
	rd := bufio.NewReaderSize(in, 64*1024)
	enc := json.NewEncoder(out)

	for {
		raw, tooLong, rerr := readLine(rd, maxLineBytes)
		if rerr != nil && len(raw) == 0 && !tooLong {
			if rerr == io.EOF {
				return nil
			}
			return rerr
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}
		if tooLong {
			if err := enc.Encode(rpcResponse{
				JSONRPC: "2.0",
				ID:      json.RawMessage("null"),
				Error:   &rpcError{Code: -32600, Message: "invalid request: line too long"},
			}); err != nil {
				return err
			}
			continue
		}

		line := strings.TrimSpace(string(raw))
		if line == "" {
			continue
		}

		var req rpcRequest
		if err := json.Unmarshal([]byte(line), &req); err != nil {
			_ = enc.Encode(rpcResponse{
				JSONRPC: "2.0",
				ID:      json.RawMessage("null"),
				Error:   &rpcError{Code: -32700, Message: "parse error"},
			})
			continue
		}

		// JSON-RPC notifications have no ID and must not receive a response.
		if len(req.ID) == 0 || string(req.ID) == "null" && strings.HasPrefix(req.Method, "notifications/") {
			continue
		}

		resp := handleRequest(req, svc, evidence)
		if err := enc.Encode(resp); err != nil {
			return err
		}
	}
}

const maxLineBytes = 4 * 1024 * 1024

// readLine reads one newline-terminated line. A line over max bytes is drained
// and reported as tooLong so the caller can reply and keep serving.
func readLine(r *bufio.Reader, max int) (line []byte, tooLong bool, err error) {
	for {
		chunk, e := r.ReadSlice('\n')
		if !tooLong {
			if len(line)+len(chunk) > max {
				tooLong, line = true, nil
			} else {
				line = append(line, chunk...)
			}
		}
		if e == bufio.ErrBufferFull {
			continue
		}
		return line, tooLong, e
	}
}

func handleRequest(req rpcRequest, svc SkillService, evidence OriginalReader) rpcResponse {
	resp := rpcResponse{
		JSONRPC: "2.0",
		ID:      req.ID,
	}

	switch req.Method {
	case "initialize":
		resp.Result = map[string]any{
			"protocolVersion": "2024-11-05",
			"capabilities": map[string]any{
				"tools": map[string]any{},
			},
			"serverInfo": map[string]any{
				"name":    "hypercompact-skills",
				"version": "0.1.0",
			},
		}
	case "ping":
		resp.Result = map[string]any{}
	case "tools/list":
		definitions := []toolDef{
			{
				Name:        "skill_search",
				Description: "Search installed skills using full-body BM25 and return compact Level-1 module trees without loading full skill bodies.",
				InputSchema: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"query": map[string]any{
							"type":        "string",
							"description": "Task or topic query to match against installed skills.",
						},
						"limit": map[string]any{
							"type":        "integer",
							"description": "Maximum number of matching skills to return (default 5).",
						},
					},
					"required": []string{"query"},
				},
			},
			{
				Name:        "skill_open",
				Description: "Load only the selected Level-2 module nodes from a skill (defaulting to overview + first 2 sections) plus remaining node outlines.",
				InputSchema: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"skill": map[string]any{
							"type":        "string",
							"description": "Skill ID or name returned by skill_search.",
						},
						"nodes": map[string]any{
							"type":        "array",
							"items":       map[string]any{"type": "string"},
							"description": "Specific node IDs to load. Omit to load overview + first 2 sections.",
						},
						"max_tokens": map[string]any{
							"type":        "integer",
							"description": "Optional token cap across loaded nodes.",
						},
					},
					"required": []string{"skill"},
				},
			},
		}
		if evidence != nil {
			definitions = append(definitions, evidenceTool())
		}
		resp.Result = map[string]any{"tools": definitions}
	case "tools/call":
		var params toolCallParams
		if err := json.Unmarshal(req.Params, &params); err != nil {
			resp.Error = &rpcError{Code: -32602, Message: "invalid tools/call params"}
			return resp
		}
		if evidence != nil && params.Name == "artifact_evidence" {
			resp.Result = callEvidence(params.Arguments, evidence)
		} else {
			resp.Result = callTool(params, svc)
		}
	default:
		resp.Error = &rpcError{Code: -32601, Message: fmt.Sprintf("method not found: %s", req.Method)}
	}
	return resp
}

func callTool(params toolCallParams, svc SkillService) callToolResult {
	switch params.Name {
	case "skill_search":
		var args struct {
			Query string `json:"query"`
			Limit int    `json:"limit"`
		}
		if len(params.Arguments) > 0 {
			if err := json.Unmarshal(params.Arguments, &args); err != nil {
				return errorToolResult("invalid arguments: %v", err)
			}
		}
		hits, err := svc.Search(args.Query, args.Limit)
		if err != nil {
			return errorToolResult("skill_search failed: %v", err)
		}
		return callToolResult{
			Content: []textContent{{Type: "text", Text: skills.FormatSearchText(hits)}},
		}
	case "skill_open":
		var args struct {
			Skill     string   `json:"skill"`
			Nodes     []string `json:"nodes"`
			MaxTokens int      `json:"max_tokens"`
		}
		if len(params.Arguments) > 0 {
			if err := json.Unmarshal(params.Arguments, &args); err != nil {
				return errorToolResult("invalid arguments: %v", err)
			}
		}
		if strings.TrimSpace(args.Skill) == "" {
			return errorToolResult("skill is required")
		}
		res, err := svc.Open(args.Skill, args.Nodes, args.MaxTokens)
		if err != nil {
			return errorToolResult("skill_open failed: %v", err)
		}
		return callToolResult{
			Content: []textContent{{Type: "text", Text: skills.FormatOpenText(res)}},
		}
	default:
		return errorToolResult("unknown tool %q", params.Name)
	}
}

func errorToolResult(format string, args ...any) callToolResult {
	return callToolResult{
		IsError: true,
		Content: []textContent{{Type: "text", Text: fmt.Sprintf(format, args...)}},
	}
}
