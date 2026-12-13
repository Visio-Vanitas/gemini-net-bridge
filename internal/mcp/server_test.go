package mcp_test

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"gemini-net-bridge/internal/mcp"
)

func TestMCPInitializeListAndBusCall(t *testing.T) {
	srv := &mcp.Server{
		QueueDir:  t.TempDir(),
		SelfAgent: "codex",
	}

	input := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized","params":{}}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/list","params":{}}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"bus_send","arguments":{"to":"agy","prompt":"hello from mcp"}}}`,
		`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"bus_recv","arguments":{"agent":"agy","claim":true}}}`,
	}, "\n") + "\n"

	var out bytes.Buffer
	if err := srv.Serve(strings.NewReader(input), &out); err != nil {
		t.Fatalf("serve error: %v", err)
	}

	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 4 {
		t.Fatalf("expected 4 JSON-RPC responses (notification ignored), got %d:\n%s", len(lines), out.String())
	}

	var listResp map[string]any
	if err := json.Unmarshal([]byte(lines[1]), &listResp); err != nil {
		t.Fatalf("unmarshal tools/list: %v", err)
	}
	if !strings.Contains(lines[1], `"agent_run"`) || !strings.Contains(lines[1], `"bus_send"`) {
		t.Fatalf("expected agent_run and bus_send in tools/list: %s", lines[1])
	}
	if !strings.Contains(lines[3], "hello from mcp") {
		t.Fatalf("expected bus_recv to return queued prompt: %s", lines[3])
	}
}
