package agents_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gemini-net-bridge/internal/agents"
	"gemini-net-bridge/internal/config"
)

func TestRunnerCustomAgentAsyncAndDepthGuard(t *testing.T) {
	tmp := t.TempDir()
	mockBin := filepath.Join(tmp, "mock-agent.sh")
	script := "#!/bin/sh\necho \"ECHO:$1 DEPTH:$GEMINI_BRIDGE_AGENT_DEPTH\"\n"
	if err := os.WriteFile(mockBin, []byte(script), 0o755); err != nil {
		t.Fatalf("write mock script: %v", err)
	}

	cfg := config.Default()
	cfg.QueueDir = tmp
	cfg.AllowedBaseDirs = []string{tmp}
	cfg.AllowedAgents = []string{"mock", "agy"}
	cfg.MaxAgentDepth = 2
	cfg.AgentProfiles = map[string]config.AgentProfile{
		"mock": {
			Binary:     mockBin,
			PromptMode: "arg",
		},
	}

	runner := agents.NewRunner(cfg)

	// 1. Depth guard blocks calls at or above MaxAgentDepth.
	denied := runner.Run(context.Background(), agents.RunParams{
		Agent:  "mock",
		Prompt: "ping",
		Cwd:    tmp,
		Depth:  2,
	})
	if denied.Status != "denied" || !strings.Contains(denied.Stderr, "max_agent_depth") {
		t.Fatalf("expected depth guard denial, got %+v", denied)
	}

	// 2. Async execution and polling.
	started := runner.Run(context.Background(), agents.RunParams{
		Agent:  "mock",
		Prompt: "hello-peer",
		Cwd:    tmp,
		Async:  true,
	})
	if started.Status != "completed" {
		t.Fatalf("async start failed: %+v", started)
	}
	jobID := strings.TrimSpace(started.Stdout)
	polled := runner.Poll(jobID, 5)
	if polled.Status != "completed" || !strings.Contains(polled.Stdout, "ECHO:hello-peer DEPTH:1") {
		t.Fatalf("unexpected async poll result: %+v", polled)
	}

	// 3. Stock agy target routes cleanly into the peer bus inbox without hanging.
	agyResp := runner.Run(context.Background(), agents.RunParams{
		Agent:  "agy",
		From:   "codex",
		Prompt: "check UI state",
		Cwd:    tmp,
	})
	if agyResp.Status != "completed" || agyResp.Data["transport"] != "bus" {
		t.Fatalf("expected agy bus routing, got %+v", agyResp)
	}
}
