package daemon_test

import (
	"context"
	"io"
	"log"
	"strings"
	"testing"
	"time"

	"gemini-net-bridge/internal/client"
	"gemini-net-bridge/internal/config"
	"gemini-net-bridge/internal/daemon"
	"gemini-net-bridge/internal/protocol"
)

func TestDaemonLifecycleAndPolicy(t *testing.T) {
	queueDir := t.TempDir()
	cfg := config.Default()
	cfg.QueueDir = queueDir
	cfg.Workers = 2
	cfg.PollIntervalMs = 20

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	d := daemon.New(cfg, log.New(io.Discard, "", 0))
	errCh := make(chan error, 1)
	go func() { errCh <- d.Run(ctx) }()

	cli := client.New(queueDir)

	var ready bool
	for range 25 {
		if _, ok, err := cli.ReadHeartbeat(); err == nil && ok {
			ready = true
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if !ready {
		t.Fatalf("daemon heartbeat not ready in %s", queueDir)
	}

	ping, err := cli.Call(&protocol.Request{Action: "ping"}, 5*time.Second)
	if err != nil {
		t.Fatalf("ping error: %v", err)
	}
	if ping.Status != "completed" || ping.Stdout != "pong" {
		t.Fatalf("unexpected ping response: %+v", ping)
	}

	unknown, err := cli.Call(&protocol.Request{Action: "exec_shell"}, 5*time.Second)
	if err != nil {
		t.Fatalf("call error: %v", err)
	}
	if unknown.Status != "denied" || unknown.ExitCode != 2 {
		t.Fatalf("expected denied response, got %+v", unknown)
	}

	blockedHTTP, err := cli.Call(&protocol.Request{
		Action: "http_request",
		Params: map[string]any{"url": "https://blocked.example.invalid/data"},
	}, 5*time.Second)
	if err != nil {
		t.Fatalf("http call error: %v", err)
	}
	if blockedHTTP.Status != "denied" || !strings.Contains(blockedHTTP.Stderr, "allowed_http_hosts") {
		t.Fatalf("expected HTTP host denial, got %+v", blockedHTTP)
	}

	blockedPath, err := cli.Call(&protocol.Request{
		Action: "git_clone",
		Params: map[string]any{
			"url":  "https://gitlab.com/org/repo.git",
			"dest": "/etc/forbidden_dir",
		},
	}, 5*time.Second)
	if err != nil {
		t.Fatalf("git call error: %v", err)
	}
	if blockedPath.Status != "denied" || !strings.Contains(blockedPath.Stderr, "allowed_base_dirs") {
		t.Fatalf("expected base-dir denial, got %+v", blockedPath)
	}

	cancel()
	select {
	case err := <-errCh:
		if err != nil {
			t.Fatalf("daemon shutdown error: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatalf("daemon shutdown timed out")
	}
}
