package client

import (
	"fmt"
	"os"
	"path/filepath"
	"time"

	"gemini-net-bridge/internal/protocol"
)

type Client struct {
	QueueDir string
}

func New(queueDir string) *Client {
	if queueDir == "" {
		queueDir = protocol.DefaultQueueDir
	}
	return &Client{QueueDir: queueDir}
}

func (c *Client) ReadHeartbeat() (*protocol.Heartbeat, bool, error) {
	var hb protocol.Heartbeat
	if err := protocol.ReadJSON(filepath.Join(c.QueueDir, "heartbeat.json"), &hb); err != nil {
		return nil, false, err
	}
	age := protocol.UnixNow() - hb.UpdatedAt
	return &hb, age >= -5 && age <= 10, nil
}

func (c *Client) Call(req *protocol.Request, timeout time.Duration) (*protocol.Response, error) {
	if req.ID == "" {
		req.ID = protocol.NewRequestID(req.Action)
	}
	if req.CreatedAt == 0 {
		req.CreatedAt = protocol.UnixNow()
	}
	if timeout <= 0 {
		timeout = 120 * time.Second
	}
	if req.TimeoutSec <= 0 {
		req.TimeoutSec = int(timeout.Seconds())
	}

	inboxDir := filepath.Join(c.QueueDir, "inbox")
	outboxDir := filepath.Join(c.QueueDir, "outbox")
	if err := os.MkdirAll(inboxDir, 0o755); err != nil {
		return nil, fmt.Errorf("create inbox: %w", err)
	}
	if err := os.MkdirAll(outboxDir, 0o755); err != nil {
		return nil, fmt.Errorf("create outbox: %w", err)
	}

	reqPath := filepath.Join(inboxDir, req.ID+".json")
	outPath := filepath.Join(outboxDir, req.ID+".result.json")
	if err := protocol.WriteJSONAtomic(reqPath, req); err != nil {
		return nil, fmt.Errorf("submit request: %w", err)
	}

	deadline := time.Now().Add(timeout)
	backoff := 25 * time.Millisecond

	for {
		var resp protocol.Response
		if err := protocol.ReadJSON(outPath, &resp); err == nil {
			return &resp, nil
		}
		if time.Now().After(deadline) {
			return nil, fmt.Errorf("timed out after %s waiting for %s (is gemini-bridge daemon running?)", timeout, outPath)
		}
		time.Sleep(backoff)
		if backoff < 150*time.Millisecond {
			backoff += 15 * time.Millisecond
		}
	}
}
