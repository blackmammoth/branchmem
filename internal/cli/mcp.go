package cli

import (
	"bufio"
	"encoding/json"
	"errors"
	"io"
	"os"
	"strings"

	"github.com/spf13/cobra"

	"github.com/blackmammoth/branchmem/internal/notes"
	"github.com/blackmammoth/branchmem/internal/store"
)

// "bm mcp" is a small MCP server over stdio, for agents that don't do
// skills but should still read the notes and add to them. To register it:
//
//	claude mcp add branchmem -- bm mcp

func mcpCmd() *cobra.Command {
	return &cobra.Command{
		Use:    "mcp",
		Args:   cobra.NoArgs,
		Hidden: true, // it's in the README, but not something you run by hand
		RunE: func(cmd *cobra.Command, args []string) error {
			return serveMCP(os.Stdin, os.Stdout)
		},
	}
}

type rpcRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type rpcResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

var mcpVersions = []string{"2025-06-18", "2025-03-26", "2024-11-05"}

type mcpTool struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	InputSchema map[string]any `json:"inputSchema"`
}

func textSchema(desc string) map[string]any {
	return map[string]any{
		"type":       "object",
		"properties": map[string]any{"text": map[string]any{"type": "string", "description": desc}},
		"required":   []string{"text"},
	}
}

var mcpTools = []mcpTool{
	{
		Name: "get_branch_memory",
		Description: "Read the memory of the current git branch: what was tried, decided and abandoned, " +
			"open todos, commits and stashes, oldest first. Call it before starting work on a branch so you " +
			"don't repeat an approach that already failed.",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"branch": map[string]any{"type": "string", "description": "Branch name. Defaults to the checked-out branch."},
			},
		},
	},
	{
		Name: "add_note",
		Description: "Record a decision and why in the current branch's memory, before an important step: " +
			"choosing between approaches, abandoning one, or finding a root cause. One or two sentences.",
		InputSchema: textSchema("The decision and the reason for it."),
	},
	{
		Name:        "add_todo",
		Description: "Record follow-up work you won't do now in the current branch's memory.",
		InputSchema: textSchema("The follow-up task."),
	},
}

func serveMCP(in io.Reader, out io.Writer) error {
	sc := bufio.NewScanner(in)
	sc.Buffer(make([]byte, 64*1024), 16*1024*1024)
	enc := json.NewEncoder(out)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		var req rpcRequest
		if err := json.Unmarshal([]byte(line), &req); err != nil {
			enc.Encode(rpcResponse{JSONRPC: "2.0", ID: json.RawMessage("null"), Error: &rpcError{-32700, "parse error"}})
			continue
		}
		if len(req.ID) == 0 {
			continue // notification, no reply expected
		}
		result, rerr := handleMCP(req)
		resp := rpcResponse{JSONRPC: "2.0", ID: req.ID, Result: result, Error: rerr}
		if err := enc.Encode(resp); err != nil {
			return err
		}
	}
	return sc.Err()
}

func handleMCP(req rpcRequest) (any, *rpcError) {
	switch req.Method {
	case "initialize":
		var p struct {
			ProtocolVersion string `json:"protocolVersion"`
		}
		json.Unmarshal(req.Params, &p)
		version := mcpVersions[0]
		for _, v := range mcpVersions {
			if v == p.ProtocolVersion {
				version = v
			}
		}
		return map[string]any{
			"protocolVersion": version,
			"capabilities":    map[string]any{"tools": map[string]any{}},
			"serverInfo":      map[string]any{"name": "branchmem", "version": Version},
			"instructions": "branchmem keeps a memory for each git branch. Read it with get_branch_memory before " +
				"starting work; record decisions with add_note and follow-ups with add_todo.",
		}, nil
	case "ping":
		return map[string]any{}, nil
	case "tools/list":
		return map[string]any{"tools": mcpTools}, nil
	case "tools/call":
		var p struct {
			Name      string            `json:"name"`
			Arguments map[string]string `json:"arguments"`
		}
		if err := json.Unmarshal(req.Params, &p); err != nil {
			return nil, &rpcError{-32602, "invalid params"}
		}
		text, err := callTool(p.Name, p.Arguments)
		if errors.Is(err, errUnknownTool) {
			return nil, &rpcError{-32602, "unknown tool: " + p.Name}
		}
		if err != nil {
			return toolResult(err.Error(), true), nil
		}
		return toolResult(text, false), nil
	}
	return nil, &rpcError{-32601, "method not found: " + req.Method}
}

func toolResult(text string, isErr bool) map[string]any {
	return map[string]any{"content": []map[string]any{{"type": "text", "text": text}}, "isError": isErr}
}

var errUnknownTool = errors.New("unknown tool")

func callTool(name string, args map[string]string) (string, error) {
	switch name {
	case "get_branch_memory", "add_note", "add_todo":
	default:
		return "", errUnknownTool
	}
	s, err := open()
	if err != nil {
		return "", err
	}
	if name == "get_branch_memory" {
		b := strings.TrimSpace(args["branch"])
		if b == "" {
			if b, err = s.branch(); err != nil {
				return "", err
			}
		}
		return memoryText(s.repo, b, ContextLimit), nil
	}
	text := strings.TrimSpace(args["text"])
	if text == "" {
		return "", errors.New("text is required")
	}
	kind := notes.Note
	if name == "add_todo" {
		kind = notes.Todo
	}
	e := store.NewEntry(kind, text)
	b, err := s.addAs(e, true)
	if err != nil {
		return "", err
	}
	if kind == notes.Todo {
		return "Todo added to " + b + ".", nil
	}
	return "Note added to " + b + ".", nil
}
