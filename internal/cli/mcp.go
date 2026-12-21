package cli

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"awake/internal/domain"
)

type jsonRPCRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type jsonRPCResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Result  any             `json:"result,omitempty"`
	Error   *jsonRPCError   `json:"error,omitempty"`
}

type jsonRPCError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

func (c *CLI) mcp(ctx context.Context, args []string) error {
	if len(args) != 0 {
		return fmt.Errorf("usage: awake mcp")
	}
	return c.serveMCP(ctx, os.Stdin, c.stdout)
}

// serveMCP runs a zero-dependency newline-delimited JSON-RPC 2.0 MCP server over stdio.
func (c *CLI) serveMCP(ctx context.Context, in io.Reader, out io.Writer) error {
	scanner := bufio.NewScanner(in)
	scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	encoder := json.NewEncoder(out)
	encoder.SetEscapeHTML(false)

	for scanner.Scan() {
		if ctx.Err() != nil {
			return nil
		}
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var req jsonRPCRequest
		if err := json.Unmarshal([]byte(line), &req); err != nil {
			_ = encoder.Encode(jsonRPCResponse{
				JSONRPC: "2.0",
				Error:   &jsonRPCError{Code: -32700, Message: "parse error"},
			})
			continue
		}
		// Notifications have no ID and must not receive a response.
		if len(req.ID) == 0 || string(req.ID) == "null" {
			continue
		}
		resp := c.handleMCPRequest(ctx, req)
		if err := encoder.Encode(resp); err != nil {
			return err
		}
	}
	return scanner.Err()
}

func (c *CLI) handleMCPRequest(ctx context.Context, req jsonRPCRequest) jsonRPCResponse {
	switch req.Method {
	case "initialize":
		return jsonRPCResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result: map[string]any{
				"protocolVersion": "2024-11-05",
				"capabilities":    map[string]any{"tools": map[string]any{}},
				"serverInfo":      map[string]any{"name": "awake", "version": "1.3.0"},
			},
		}
	case "ping":
		return jsonRPCResponse{JSONRPC: "2.0", ID: req.ID, Result: map[string]any{}}
	case "tools/list":
		return jsonRPCResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result: map[string]any{
				"tools": []map[string]any{
					{
						"name":        "awake_hold",
						"description": "Acquire or refresh a sleep-prevention lease while an AI agent or long task is running.",
						"inputSchema": map[string]any{
							"type": "object",
							"properties": map[string]any{
								"id":     map[string]any{"type": "string", "description": "Unique hold identifier (e.g. session or task name)"},
								"ttl":    map[string]any{"type": "string", "description": "Lease duration (e.g. 30m, 2h). Defaults to 30m."},
								"reason": map[string]any{"type": "string", "description": "Optional human-readable reason shown in menu bar."},
							},
							"required": []string{"id"},
						},
					},
					{
						"name":        "awake_release",
						"description": "Release a previously acquired Awake sleep-prevention hold.",
						"inputSchema": map[string]any{
							"type": "object",
							"properties": map[string]any{
								"id": map[string]any{"type": "string", "description": "Hold identifier to release"},
							},
							"required": []string{"id"},
						},
					},
					{
						"name":        "awake_status",
						"description": "Read current Awake sleep-prevention status, active leases, and guard state.",
						"inputSchema": map[string]any{
							"type":       "object",
							"properties": map[string]any{},
						},
					},
				},
			},
		}
	case "tools/call":
		return c.handleMCPToolCall(ctx, req)
	default:
		return jsonRPCResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Error:   &jsonRPCError{Code: -32601, Message: fmt.Sprintf("method not found: %s", req.Method)},
		}
	}
}

func (c *CLI) handleMCPToolCall(ctx context.Context, req jsonRPCRequest) jsonRPCResponse {
	var params struct {
		Name      string          `json:"name"`
		Arguments json.RawMessage `json:"arguments"`
	}
	if err := json.Unmarshal(req.Params, &params); err != nil {
		return jsonRPCResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Error:   &jsonRPCError{Code: -32602, Message: "invalid tools/call params"},
		}
	}

	toolResult := func(text string, isError bool) jsonRPCResponse {
		return jsonRPCResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result: map[string]any{
				"content": []map[string]any{{"type": "text", "text": text}},
				"isError": isError,
			},
		}
	}

	switch params.Name {
	case "awake_hold":
		var args struct {
			ID     string `json:"id"`
			TTL    string `json:"ttl"`
			Reason string `json:"reason"`
		}
		if err := json.Unmarshal(params.Arguments, &args); err != nil {
			return toolResult(fmt.Sprintf("invalid arguments: %v", err), true)
		}
		id := strings.TrimSpace(args.ID)
		if id == "" || strings.ContainsAny(id, "\x00\n\r\t") {
			return toolResult("id is required", true)
		}
		ttl := 30 * time.Minute
		if strings.TrimSpace(args.TTL) != "" {
			parsed, err := ParseDuration(args.TTL)
			if err != nil || parsed <= 0 {
				return toolResult(fmt.Sprintf("invalid ttl %q", args.TTL), true)
			}
			ttl = parsed
		}
		reason := strings.TrimSpace(args.Reason)
		if reason == "" {
			reason = "Agent hold: " + id
		}
		lease := domain.Lease{
			ID:        "hold:" + id,
			Source:    domain.SourceCommand,
			Reason:    reason,
			ExpiresAt: c.now().Add(ttl),
		}
		if err := c.coordinator.AddLease(ctx, lease); err != nil {
			_ = c.coordinator.Release(ctx, lease.ID)
			if err := c.coordinator.AddLease(ctx, lease); err != nil {
				return toolResult(err.Error(), true)
			}
		}
		if _, err := c.coordinator.Tick(ctx); err != nil {
			return toolResult(err.Error(), true)
		}
		return toolResult(fmt.Sprintf("Holding sleep prevention for %q (ttl %v)", id, ttl), false)

	case "awake_release":
		var args struct {
			ID string `json:"id"`
		}
		if err := json.Unmarshal(params.Arguments, &args); err != nil {
			return toolResult(fmt.Sprintf("invalid arguments: %v", err), true)
		}
		id := strings.TrimSpace(args.ID)
		if id == "" {
			return toolResult("id is required", true)
		}
		targetID := id
		if !strings.HasPrefix(targetID, "hold:") {
			targetID = "hold:" + id
		}
		if err := c.coordinator.Release(ctx, targetID); err != nil {
			return toolResult(err.Error(), true)
		}
		if _, err := c.coordinator.Tick(ctx); err != nil {
			return toolResult(err.Error(), true)
		}
		return toolResult(fmt.Sprintf("Released sleep prevention for %q", id), false)

	case "awake_status":
		eval, err := c.coordinator.Tick(ctx)
		if err != nil {
			return toolResult(err.Error(), true)
		}
		state, err := c.coordinator.Read()
		if err != nil {
			return toolResult(err.Error(), true)
		}
		data, err := json.MarshalIndent(statusFrom(state, eval), "", "  ")
		if err != nil {
			return toolResult(err.Error(), true)
		}
		return toolResult(string(data), false)

	default:
		return toolResult(fmt.Sprintf("unknown tool %q", params.Name), true)
	}
}
