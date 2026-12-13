package handlers

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"gemini-net-bridge/internal/agents"
	"gemini-net-bridge/internal/bus"
	"gemini-net-bridge/internal/protocol"
)

func (r *Router) handleAgentList(_ context.Context, req *protocol.Request) *protocol.Response {
	found := agents.Discover(r.cfg)
	queues := bus.New(r.cfg.QueueDir).Summary()

	var lines []string
	for _, a := range found {
		state := "missing"
		if a.Installed {
			state = "installed"
		}
		lines = append(lines, fmt.Sprintf("%-8s %-12s %-9s %s %s", a.Name, a.Transport, state, a.Binary, a.Version))
	}

	return &protocol.Response{
		Action:   req.Action,
		Status:   "completed",
		ExitCode: 0,
		Stdout:   strings.Join(lines, "\n"),
		Data: map[string]any{
			"agents":          found,
			"bus_queues":      queues,
			"max_agent_depth": r.cfg.MaxAgentDepth,
		},
	}
}

func (r *Router) handleAgentRun(ctx context.Context, req *protocol.Request) *protocol.Response {
	return r.runner.Run(ctx, agents.RunParams{
		Agent:          req.String("agent", ""),
		From:           req.String("from", ""),
		Prompt:         req.String("prompt", ""),
		Cwd:            req.String("cwd", ""),
		Mode:           req.String("mode", "read-only"),
		Model:          req.String("model", ""),
		Depth:          req.Int("depth", 0),
		PersistSession: req.Bool("persist_session", false),
		OpenIDE:        req.Bool("open_ide", false),
		Async:          req.Bool("async", false),
		TimeoutSec:     req.TimeoutSec,
	})
}

func (r *Router) handleAgentPoll(_ context.Context, req *protocol.Request) *protocol.Response {
	return r.runner.Poll(req.String("job_id", ""), req.Int("wait_sec", 0))
}

func (r *Router) handleBusSend(_ context.Context, req *protocol.Request) *protocol.Response {
	b := bus.New(r.cfg.QueueDir)
	cwd := strings.TrimSpace(req.String("cwd", ""))
	if cwd != "" {
		clean, err := r.cfg.ValidateLocalPath(cwd)
		if err != nil {
			return denied(req.Action, err.Error())
		}
		cwd = clean
	}

	msg, err := b.Send(bus.SendRequest{
		From:   req.String("from", "peer"),
		To:     req.String("to", ""),
		Cwd:    cwd,
		Prompt: req.String("prompt", ""),
		Files:  req.StringSlice("files"),
		Depth:  req.Int("depth", 0),
	})
	if err != nil {
		return failed(req.Action, err.Error())
	}

	if req.Bool("wait", false) {
		waitSec := req.Int("wait_sec", 60)
		rep, err := b.WaitReply(msg.ID, time.Duration(waitSec)*time.Second)
		if err != nil {
			return &protocol.Response{
				Action:   req.Action,
				Status:   "timeout",
				ExitCode: 124,
				Stderr:   err.Error(),
				Data:     map[string]any{"message_id": msg.ID},
			}
		}
		code := 0
		if rep.Status != "completed" {
			code = 1
		}
		return &protocol.Response{
			Action:   req.Action,
			Status:   rep.Status,
			ExitCode: code,
			Stdout:   rep.Output,
			Data: map[string]any{
				"message_id": msg.ID,
				"replied_by": rep.From,
			},
		}
	}

	return &protocol.Response{
		Action:   req.Action,
		Status:   "completed",
		ExitCode: 0,
		Stdout:   msg.ID,
		Data: map[string]any{
			"message_id": msg.ID,
			"to":         msg.To,
		},
	}
}

func (r *Router) handleBusRecv(_ context.Context, req *protocol.Request) *protocol.Response {
	b := bus.New(r.cfg.QueueDir)
	msgs, err := b.Recv(req.String("agent", ""), req.Bool("claim", true), req.Int("limit", 10))
	if err != nil {
		return failed(req.Action, err.Error())
	}
	raw, _ := json.MarshalIndent(msgs, "", "  ")
	return &protocol.Response{
		Action:   req.Action,
		Status:   "completed",
		ExitCode: 0,
		Stdout:   string(raw),
		Data: map[string]any{
			"count":    len(msgs),
			"messages": msgs,
		},
	}
}

func (r *Router) handleBusReply(_ context.Context, req *protocol.Request) *protocol.Response {
	b := bus.New(r.cfg.QueueDir)
	rep, err := b.WriteReply(
		req.String("message_id", ""),
		req.String("from", "peer"),
		req.String("status", "completed"),
		req.String("output", ""),
	)
	if err != nil {
		return failed(req.Action, err.Error())
	}
	return &protocol.Response{
		Action:   req.Action,
		Status:   "completed",
		ExitCode: 0,
		Stdout:   rep.MessageID,
		Data:     map[string]any{"reply": rep},
	}
}
