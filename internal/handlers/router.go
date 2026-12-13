package handlers

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"sort"
	"strings"
	"time"

	"gemini-net-bridge/internal/agents"
	"gemini-net-bridge/internal/config"
	"gemini-net-bridge/internal/protocol"
)

type HandlerFunc func(ctx context.Context, req *protocol.Request) *protocol.Response

type Router struct {
	cfg      *config.Config
	runner   *agents.Runner
	handlers map[string]HandlerFunc
}

func NewRouter(cfg *config.Config) *Router {
	r := &Router{
		cfg:      cfg,
		runner:   agents.NewRunner(cfg),
		handlers: make(map[string]HandlerFunc),
	}

	r.handlers["ping"] = r.handlePing
	r.handlers["ssh_exec"] = r.handleSSHExec
	r.handlers["ssh_probe"] = r.handleSSHProbe
	r.handlers["ssh_upload"] = r.handleSSHUpload
	r.handlers["git_clone"] = r.handleGitClone
	r.handlers["git_pull"] = r.handleGitPull
	r.handlers["git_push"] = r.handleGitPush
	r.handlers["git_fetch"] = r.handleGitFetch
	r.handlers["git_status"] = r.handleGitStatus
	r.handlers["git_ls_remote"] = r.handleGitLsRemote
	r.handlers["http_request"] = r.handleHTTPRequest
	r.handlers["gh_cli"] = r.handleGHCLI
	r.handlers["agent_list"] = r.handleAgentList
	r.handlers["agent_run"] = r.handleAgentRun
	r.handlers["agent_poll"] = r.handleAgentPoll
	r.handlers["bus_send"] = r.handleBusSend
	r.handlers["bus_recv"] = r.handleBusRecv
	r.handlers["bus_reply"] = r.handleBusReply

	return r
}

func (r *Router) SupportedActions() []string {
	out := make([]string, 0, len(r.handlers))
	for name := range r.handlers {
		out = append(out, name)
	}
	sort.Strings(out)
	return out
}

func (r *Router) Execute(parentCtx context.Context, req *protocol.Request) *protocol.Response {
	start := time.Now()
	action := strings.TrimSpace(req.Action)

	fn, ok := r.handlers[action]
	if !ok {
		return finalize(req, denied(action, fmt.Sprintf(
			"unsupported action %q (supported: %s)",
			action, strings.Join(r.SupportedActions(), ", "),
		)), start)
	}

	timeout := time.Duration(r.cfg.EffectiveTimeout(req.TimeoutSec)) * time.Second
	ctx, cancel := context.WithTimeout(parentCtx, timeout)
	defer cancel()

	resp := fn(ctx, req)
	if resp == nil {
		resp = failed(action, "empty handler response")
	}
	return finalize(req, resp, start)
}

func (r *Router) handlePing(_ context.Context, req *protocol.Request) *protocol.Response {
	return &protocol.Response{
		Action:   req.Action,
		Status:   "completed",
		ExitCode: 0,
		Stdout:   "pong",
		Data: map[string]any{
			"version":   protocol.Version,
			"queue_dir": r.cfg.QueueDir,
			"actions":   r.SupportedActions(),
		},
	}
}

func finalize(req *protocol.Request, resp *protocol.Response, start time.Time) *protocol.Response {
	resp.ID = req.ID
	if resp.Action == "" {
		resp.Action = req.Action
	}
	resp.Stdout = protocol.TruncateTail(protocol.RedactSecrets(resp.Stdout), protocol.MaxOutputBytes)
	resp.Stderr = protocol.TruncateTail(protocol.RedactSecrets(resp.Stderr), protocol.MaxOutputBytes)
	resp.ElapsedSec = float64(time.Since(start).Milliseconds()) / 1e3
	resp.Timestamp = protocol.UnixNow()
	return resp
}

func denied(action, msg string) *protocol.Response {
	return &protocol.Response{Action: action, Status: "denied", ExitCode: 2, Stderr: msg}
}

func failed(action, msg string) *protocol.Response {
	return &protocol.Response{Action: action, Status: "error", ExitCode: 1, Stderr: msg}
}

type execOpts struct {
	Dir   string
	Env   []string
	Stdin []byte
}

func execBinary(ctx context.Context, bin string, args []string, opts execOpts) (stdout, stderr string, code int, timedOut bool) {
	cmd := exec.CommandContext(ctx, bin, args...)
	if opts.Dir != "" {
		cmd.Dir = opts.Dir
	}
	if len(opts.Env) > 0 {
		cmd.Env = append(os.Environ(), opts.Env...)
	}
	if len(opts.Stdin) > 0 {
		cmd.Stdin = bytes.NewReader(opts.Stdin)
	}

	var outBuf, errBuf bytes.Buffer
	cmd.Stdout = &outBuf
	cmd.Stderr = &errBuf

	err := cmd.Run()
	if err == nil {
		return outBuf.String(), errBuf.String(), 0, false
	}
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return outBuf.String(), errBuf.String() + "\ncommand timed out", 124, true
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		return outBuf.String(), errBuf.String(), exitErr.ExitCode(), false
	}
	return outBuf.String(), errBuf.String() + "\n" + err.Error(), 1, false
}

func cmdResult(action, stdout, stderr string, code int, timedOut bool, data map[string]any) *protocol.Response {
	status := "completed"
	switch {
	case timedOut:
		status = "timeout"
	case code != 0:
		status = "error"
	}
	return &protocol.Response{
		Action:   action,
		Status:   status,
		ExitCode: code,
		Stdout:   stdout,
		Stderr:   stderr,
		Data:     data,
	}
}

func posixQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "'\"'\"'") + "'"
}
