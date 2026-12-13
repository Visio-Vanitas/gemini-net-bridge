package mcp

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"

	"gemini-net-bridge/internal/bus"
	"gemini-net-bridge/internal/client"
	"gemini-net-bridge/internal/protocol"
)

type Server struct {
	QueueDir  string
	SelfAgent string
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

type toolCallParams struct {
	Name      string         `json:"name"`
	Arguments map[string]any `json:"arguments"`
}

func (s *Server) Serve(in io.Reader, out io.Writer) error {
	reader := bufio.NewReader(in)
	useContentLength := false

	for {
		payload, framed, err := readMessage(reader)
		if err != nil {
			if err == io.EOF {
				return nil
			}
			return err
		}
		useContentLength = framed

		var req rpcRequest
		if err := json.Unmarshal(payload, &req); err != nil {
			continue
		}
		if len(req.ID) == 0 || string(req.ID) == "null" {
			continue
		}

		resp := s.handle(&req)
		if err := writeMessage(out, resp, useContentLength); err != nil {
			return err
		}
	}
}

func readMessage(r *bufio.Reader) ([]byte, bool, error) {
	for {
		b, err := r.Peek(1)
		if err != nil {
			return nil, false, err
		}
		if b[0] == '\r' || b[0] == '\n' || b[0] == ' ' || b[0] == '\t' {
			_, _ = r.ReadByte()
			continue
		}
		if b[0] == '{' {
			line, err := r.ReadBytes('\n')
			if err != nil && len(line) == 0 {
				return nil, false, err
			}
			return line, false, nil
		}

		contentLen := -1
		for {
			hdr, err := r.ReadString('\n')
			if err != nil {
				return nil, true, err
			}
			hdr = strings.TrimRight(hdr, "\r\n")
			if hdr == "" {
				break
			}
			if k, v, ok := strings.Cut(hdr, ":"); ok && strings.EqualFold(strings.TrimSpace(k), "Content-Length") {
				if n, err := strconv.Atoi(strings.TrimSpace(v)); err == nil {
					contentLen = n
				}
			}
		}
		if contentLen < 0 {
			return nil, true, fmt.Errorf("missing Content-Length header")
		}
		body := make([]byte, contentLen)
		if _, err := io.ReadFull(r, body); err != nil {
			return nil, true, err
		}
		return body, true, nil
	}
}

func writeMessage(w io.Writer, resp rpcResponse, framed bool) error {
	raw, err := json.Marshal(resp)
	if err != nil {
		return err
	}
	if framed {
		if _, err := fmt.Fprintf(w, "Content-Length: %d\r\n\r\n", len(raw)); err != nil {
			return err
		}
		_, err = w.Write(raw)
		return err
	}
	raw = append(raw, '\n')
	_, err = w.Write(raw)
	return err
}

func (s *Server) handle(req *rpcRequest) rpcResponse {
	switch req.Method {
	case "initialize":
		return rpcResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result: map[string]any{
				"protocolVersion": "2024-11-05",
				"capabilities":    map[string]any{"tools": map[string]any{}},
				"serverInfo": map[string]any{
					"name":    "gemini-net-bridge",
					"version": protocol.Version,
				},
			},
		}
	case "ping":
		return rpcResponse{JSONRPC: "2.0", ID: req.ID, Result: map[string]any{}}
	case "tools/list":
		return rpcResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result:  map[string]any{"tools": toolCatalog()},
		}
	case "tools/call":
		var p toolCallParams
		if err := json.Unmarshal(req.Params, &p); err != nil {
			return rpcResponse{
				JSONRPC: "2.0",
				ID:      req.ID,
				Error:   &rpcError{Code: -32602, Message: "invalid tools/call params"},
			}
		}
		text, isErr := s.callTool(p.Name, p.Arguments)
		return rpcResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result: map[string]any{
				"content": []map[string]any{{"type": "text", "text": text}},
				"isError": isErr,
			},
		}
	default:
		return rpcResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Error:   &rpcError{Code: -32601, Message: "method not found: " + req.Method},
		}
	}
}

func (s *Server) callTool(name string, args map[string]any) (string, bool) {
	if args == nil {
		args = map[string]any{}
	}

	b := bus.New(s.QueueDir)
	switch name {
	case "bus_send":
		from := strArg(args, "from", s.SelfAgent)
		msg, err := b.Send(bus.SendRequest{
			From:   from,
			To:     strArg(args, "to", ""),
			Cwd:    strArg(args, "cwd", ""),
			Prompt: strArg(args, "prompt", ""),
		})
		if err != nil {
			return err.Error(), true
		}
		if boolArg(args, "wait", false) {
			waitSec := intArg(args, "wait_sec", 60)
			rep, err := b.WaitReply(msg.ID, time.Duration(waitSec)*time.Second)
			if err != nil {
				return fmt.Sprintf("queued %s, wait timed out: %v", msg.ID, err), true
			}
			return rep.Output, rep.Status != "completed"
		}
		return fmt.Sprintf("sent message_id=%s to=%s", msg.ID, msg.To), false

	case "bus_recv":
		target := strArg(args, "agent", s.SelfAgent)
		msgs, err := b.Recv(target, boolArg(args, "claim", true), intArg(args, "limit", 10))
		if err != nil {
			return err.Error(), true
		}
		raw, _ := json.MarshalIndent(msgs, "", "  ")
		return string(raw), false

	case "bus_reply":
		rep, err := b.WriteReply(
			strArg(args, "message_id", ""),
			strArg(args, "from", s.SelfAgent),
			strArg(args, "status", "completed"),
			strArg(args, "output", ""),
		)
		if err != nil {
			return err.Error(), true
		}
		return "replied to " + rep.MessageID, false
	}

	actionMap := map[string]string{
		"agent_list":          "agent_list",
		"agent_run":           "agent_run",
		"agent_poll":          "agent_poll",
		"bridge_ssh_exec":     "ssh_exec",
		"bridge_git_clone":    "git_clone",
		"bridge_http_request": "http_request",
		"bridge_gh_cli":       "gh_cli",
	}
	action, ok := actionMap[name]
	if !ok {
		return "unknown tool: " + name, true
	}

	timeoutSec := intArg(args, "timeout_sec", 180)
	if action == "agent_run" && strArg(args, "from", "") == "" && s.SelfAgent != "" {
		args["from"] = s.SelfAgent
	}

	resp, err := client.New(s.QueueDir).Call(&protocol.Request{
		Action:     action,
		TimeoutSec: timeoutSec,
		Params:     args,
	}, time.Duration(timeoutSec+5)*time.Second)
	if err != nil {
		return err.Error(), true
	}

	out := strings.TrimSpace(resp.Stdout)
	if resp.Stderr != "" {
		if out != "" {
			out += "\n\n[stderr]\n" + strings.TrimSpace(resp.Stderr)
		} else {
			out = strings.TrimSpace(resp.Stderr)
		}
	}
	if out == "" {
		raw, _ := json.MarshalIndent(resp, "", "  ")
		out = string(raw)
	}
	return out, resp.ExitCode != 0
}

func strArg(m map[string]any, k, def string) string {
	if v, ok := m[k]; ok && v != nil {
		if s, ok := v.(string); ok && s != "" {
			return s
		}
	}
	return def
}

func intArg(m map[string]any, k string, def int) int {
	if v, ok := m[k]; ok && v != nil {
		switch n := v.(type) {
		case float64:
			return int(n)
		case int:
			return n
		}
	}
	return def
}

func boolArg(m map[string]any, k string, def bool) bool {
	if v, ok := m[k]; ok && v != nil {
		if b, ok := v.(bool); ok {
			return b
		}
	}
	return def
}

func toolCatalog() []map[string]any {
	return []map[string]any{
		{
			"name":        "agent_list",
			"description": "List local coding agents (codex, gemini, claude, agy) discovered on this Mac and pending bus queue counts.",
			"inputSchema": map[string]any{"type": "object", "properties": map[string]any{}},
		},
		{
			"name":        "agent_run",
			"description": "Delegate a coding or review task to another local agent CLI (codex, gemini, claude) or queue it for agy.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"agent":       map[string]any{"type": "string", "description": "Target agent: codex, gemini, claude, or agy"},
					"prompt":      map[string]any{"type": "string", "description": "Task instructions for the target agent"},
					"cwd":         map[string]any{"type": "string", "description": "Working directory path"},
					"mode":        map[string]any{"type": "string", "description": "read-only (default) or workspace-write"},
					"model":       map[string]any{"type": "string", "description": "Optional model override"},
					"async":       map[string]any{"type": "boolean", "description": "Return a job_id immediately and run in background"},
					"timeout_sec": map[string]any{"type": "integer", "description": "Execution timeout in seconds"},
				},
				"required": []string{"agent", "prompt"},
			},
		},
		{
			"name":        "agent_poll",
			"description": "Check status or wait for completion of an asynchronous agent_run job.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"job_id":   map[string]any{"type": "string"},
					"wait_sec": map[string]any{"type": "integer", "description": "Seconds to block waiting for completion (0-120)"},
				},
				"required": []string{"job_id"},
			},
		},
		{
			"name":        "bus_send",
			"description": "Send a peer-to-peer task message to an active agent session (agy, gemini, codex, claude) via the shared local mailbox.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"to":       map[string]any{"type": "string", "description": "Recipient agent name (e.g. agy, gemini, codex)"},
					"from":     map[string]any{"type": "string", "description": "Sender agent name"},
					"prompt":   map[string]any{"type": "string", "description": "Message or task body"},
					"cwd":      map[string]any{"type": "string", "description": "Optional workspace path"},
					"wait":     map[string]any{"type": "boolean", "description": "Wait synchronously for a bus_reply"},
					"wait_sec": map[string]any{"type": "integer", "description": "Max seconds to wait when wait=true"},
				},
				"required": []string{"to", "prompt"},
			},
		},
		{
			"name":        "bus_recv",
			"description": "Receive and optionally claim pending tasks addressed to an agent on the shared mailbox.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"agent": map[string]any{"type": "string", "description": "Agent inbox to read (e.g. agy, gemini, codex)"},
					"claim": map[string]any{"type": "boolean", "description": "Atomically claim messages (default true)"},
					"limit": map[string]any{"type": "integer", "description": "Max messages to fetch"},
				},
			},
		},
		{
			"name":        "bus_reply",
			"description": "Post a completion reply for a claimed bus message so a waiting peer receives the result.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"message_id": map[string]any{"type": "string"},
					"from":       map[string]any{"type": "string"},
					"status":     map[string]any{"type": "string", "description": "completed or error"},
					"output":     map[string]any{"type": "string"},
				},
				"required": []string{"message_id", "output"},
			},
		},
		{
			"name":        "bridge_ssh_exec",
			"description": "Execute a non-interactive remote command over SSH through gemini-net-bridge.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"host":    map[string]any{"type": "string"},
					"command": map[string]any{"type": "string"},
					"cwd":     map[string]any{"type": "string"},
				},
				"required": []string{"host", "command"},
			},
		},
		{
			"name":        "bridge_git_clone",
			"description": "Clone an allowlisted Git repository into an allowlisted local directory.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"url":   map[string]any{"type": "string"},
					"dest":  map[string]any{"type": "string"},
					"depth": map[string]any{"type": "integer"},
				},
				"required": []string{"url", "dest"},
			},
		},
		{
			"name":        "bridge_http_request",
			"description": "Perform an allowlisted HTTP(S) request with optional GET disk cache.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"url":    map[string]any{"type": "string"},
					"method": map[string]any{"type": "string"},
				},
				"required": []string{"url"},
			},
		},
		{
			"name":        "bridge_gh_cli",
			"description": "Run an allowlisted GitHub CLI (gh) subcommand.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"args":     map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
					"repo_dir": map[string]any{"type": "string"},
				},
				"required": []string{"args"},
			},
		},
	}
}
