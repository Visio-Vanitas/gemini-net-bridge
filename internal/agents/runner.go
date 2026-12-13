package agents

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"gemini-net-bridge/internal/bus"
	"gemini-net-bridge/internal/config"
	"gemini-net-bridge/internal/protocol"
)

const DepthEnvVar = "GEMINI_BRIDGE_AGENT_DEPTH"

type RunParams struct {
	Agent          string
	From           string
	Prompt         string
	Cwd            string
	Mode           string // "read-only" (default) or "workspace-write"
	Model          string
	Depth          int
	PersistSession bool
	OpenIDE        bool
	Async          bool
	TimeoutSec     int
}

type AsyncJob struct {
	ID         string             `json:"id"`
	Agent      string             `json:"agent"`
	Status     string             `json:"status"` // "running" | "completed" | "error" | "timeout"
	StartedAt  float64            `json:"started_at"`
	FinishedAt float64            `json:"finished_at,omitempty"`
	Response   *protocol.Response `json:"response,omitempty"`
}

type Runner struct {
	cfg  *config.Config
	mu   sync.RWMutex
	jobs map[string]*AsyncJob
}

func NewRunner(cfg *config.Config) *Runner {
	return &Runner{
		cfg:  cfg,
		jobs: make(map[string]*AsyncJob),
	}
}

func CurrentEnvDepth() int {
	v := strings.TrimSpace(os.Getenv(DepthEnvVar))
	if v == "" {
		return 0
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 0 {
		return 0
	}
	return n
}

func (r *Runner) Run(ctx context.Context, p RunParams) *protocol.Response {
	target := strings.ToLower(strings.TrimSpace(p.Agent))
	if !r.cfg.IsAgentAllowed(target) {
		return &protocol.Response{
			Action:   "agent_run",
			Status:   "denied",
			ExitCode: 2,
			Stderr:   fmt.Sprintf("agent %q is not in allowed_agents", target),
		}
	}
	if strings.TrimSpace(p.Prompt) == "" {
		return &protocol.Response{
			Action:   "agent_run",
			Status:   "error",
			ExitCode: 1,
			Stderr:   "missing required param: prompt",
		}
	}

	depth := p.Depth
	if envD := CurrentEnvDepth(); envD > depth {
		depth = envD
	}
	if depth >= r.cfg.MaxAgentDepth {
		return &protocol.Response{
			Action:   "agent_run",
			Status:   "denied",
			ExitCode: 2,
			Stderr:   fmt.Sprintf("agent call depth %d exceeds max_agent_depth (%d)", depth, r.cfg.MaxAgentDepth),
		}
	}

	var cwd string
	if strings.TrimSpace(p.Cwd) != "" {
		clean, err := r.cfg.ValidateLocalPath(p.Cwd)
		if err != nil {
			return &protocol.Response{Action: "agent_run", Status: "denied", ExitCode: 2, Stderr: err.Error()}
		}
		cwd = clean
	} else {
		cwd = os.TempDir()
	}

	mode := strings.ToLower(strings.TrimSpace(p.Mode))
	if mode == "" {
		mode = "read-only"
	}
	if mode != "read-only" && mode != "workspace-write" {
		return &protocol.Response{
			Action:   "agent_run",
			Status:   "denied",
			ExitCode: 2,
			Stderr:   "mode must be 'read-only' or 'workspace-write'",
		}
	}

	if p.Async {
		return r.startAsync(target, cwd, mode, depth+1, p)
	}
	return r.executeSync(ctx, target, cwd, mode, depth+1, p)
}

func (r *Runner) startAsync(target, cwd, mode string, nextDepth int, p RunParams) *protocol.Response {
	jobID := protocol.NewRequestID("agent_" + target)
	entry := &AsyncJob{
		ID:        jobID,
		Agent:     target,
		Status:    "running",
		StartedAt: protocol.UnixNow(),
	}

	r.mu.Lock()
	r.jobs[jobID] = entry
	r.mu.Unlock()

	timeout := time.Duration(r.cfg.EffectiveTimeout(p.TimeoutSec)) * time.Second
	go func() {
		bgCtx, cancel := context.WithTimeout(context.Background(), timeout)
		defer cancel()

		resp := r.executeSync(bgCtx, target, cwd, mode, nextDepth, p)
		r.mu.Lock()
		entry.Status = resp.Status
		entry.FinishedAt = protocol.UnixNow()
		entry.Response = resp
		r.mu.Unlock()
	}()

	return &protocol.Response{
		Action:   "agent_run",
		Status:   "completed",
		ExitCode: 0,
		Stdout:   jobID,
		Data: map[string]any{
			"job_id": jobID,
			"agent":  target,
			"status": "running",
			"async":  true,
		},
	}
}

func (r *Runner) Poll(jobID string, waitSec int) *protocol.Response {
	id := strings.TrimSpace(jobID)
	if id == "" {
		return &protocol.Response{Action: "agent_poll", Status: "error", ExitCode: 1, Stderr: "missing job_id"}
	}

	if waitSec < 0 {
		waitSec = 0
	} else if waitSec > 120 {
		waitSec = 120
	}
	deadline := time.Now().Add(time.Duration(waitSec) * time.Second)

	for {
		r.mu.RLock()
		entry, ok := r.jobs[id]
		var status string
		var doneResp *protocol.Response
		var startedAt, finishedAt float64
		var agentName string
		if ok {
			status = entry.Status
			doneResp = entry.Response
			startedAt = entry.StartedAt
			finishedAt = entry.FinishedAt
			agentName = entry.Agent
		}
		r.mu.RUnlock()

		if !ok {
			return &protocol.Response{
				Action:   "agent_poll",
				Status:   "error",
				ExitCode: 1,
				Stderr:   "unknown job_id: " + id,
			}
		}
		if status != "running" && doneResp != nil {
			cp := *doneResp
			cp.Action = "agent_poll"
			if cp.Data == nil {
				cp.Data = map[string]any{}
			}
			cp.Data["job_id"] = id
			cp.Data["job_status"] = status
			cp.Data["started_at"] = startedAt
			cp.Data["finished_at"] = finishedAt
			return &cp
		}
		if time.Now().After(deadline) {
			return &protocol.Response{
				Action:   "agent_poll",
				Status:   "completed",
				ExitCode: 0,
				Stdout:   "running",
				Data: map[string]any{
					"job_id":     id,
					"agent":      agentName,
					"job_status": "running",
					"started_at": startedAt,
				},
			}
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func (r *Runner) executeSync(ctx context.Context, target, cwd, mode string, nextDepth int, p RunParams) *protocol.Response {
	// If target is "agy" and no custom headless profile is configured, route via the peer bus
	// because the stock agy CLI launches an IDE window rather than a non-interactive agent REPL.
	if target == "agy" {
		if _, hasCustom := r.cfg.AgentProfiles["agy"]; !hasCustom {
			return r.routeViaBus(target, cwd, nextDepth, p)
		}
	}

	bin := ResolveBinary(target, r.cfg, nil)
	if bin == "" {
		return &protocol.Response{
			Action:   "agent_run",
			Status:   "error",
			ExitCode: 127,
			Stderr:   fmt.Sprintf("agent binary %q not found on host; check 'gemini-bridge agent list' or configure agent_profiles", target),
		}
	}

	args, stdinData, outMsgFile, cleanup, err := r.buildInvocation(target, bin, cwd, mode, p)
	if err != nil {
		return &protocol.Response{Action: "agent_run", Status: "error", ExitCode: 1, Stderr: err.Error()}
	}
	if cleanup != nil {
		defer cleanup()
	}

	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Dir = cwd
	cmd.Env = append(os.Environ(),
		fmt.Sprintf("%s=%d", DepthEnvVar, nextDepth),
		"NO_COLOR=1",
		"CI=1",
	)
	if prof, ok := r.cfg.AgentProfiles[target]; ok {
		for k, v := range prof.Env {
			cmd.Env = append(cmd.Env, k+"="+v)
		}
	}
	if len(stdinData) > 0 {
		cmd.Stdin = bytes.NewReader(stdinData)
	}

	var outBuf, errBuf bytes.Buffer
	cmd.Stdout = &outBuf
	cmd.Stderr = &errBuf

	runErr := cmd.Run()
	rawOut := outBuf.String()
	errOut := errBuf.String()

	// Codex writes its clean final assistant reply to --output-last-message when configured.
	finalOut := rawOut
	if outMsgFile != "" {
		if msgBytes, err := os.ReadFile(outMsgFile); err == nil && len(bytes.TrimSpace(msgBytes)) > 0 {
			finalOut = string(msgBytes)
		}
	}

	data := map[string]any{
		"agent":  target,
		"binary": bin,
		"cwd":    cwd,
		"mode":   mode,
		"depth":  nextDepth,
	}

	if runErr == nil {
		return &protocol.Response{
			Action:   "agent_run",
			Status:   "completed",
			ExitCode: 0,
			Stdout:   finalOut,
			Stderr:   errOut,
			Data:     data,
		}
	}
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return &protocol.Response{
			Action:   "agent_run",
			Status:   "timeout",
			ExitCode: 124,
			Stdout:   finalOut,
			Stderr:   errOut + "\nagent execution timed out",
			Data:     data,
		}
	}
	code := 1
	var exitErr *exec.ExitError
	if errors.As(runErr, &exitErr) {
		code = exitErr.ExitCode()
	} else {
		errOut = errOut + "\n" + runErr.Error()
	}
	return &protocol.Response{
		Action:   "agent_run",
		Status:   "error",
		ExitCode: code,
		Stdout:   finalOut,
		Stderr:   errOut,
		Data:     data,
	}
}

func (r *Runner) routeViaBus(target, cwd string, nextDepth int, p RunParams) *protocol.Response {
	b := bus.New(r.cfg.QueueDir)
	from := strings.TrimSpace(p.From)
	if from == "" {
		from = "peer"
	}
	msg, err := b.Send(bus.SendRequest{
		From:   from,
		To:     target,
		Cwd:    cwd,
		Prompt: p.Prompt,
		Depth:  nextDepth,
	})
	if err != nil {
		return &protocol.Response{Action: "agent_run", Status: "error", ExitCode: 1, Stderr: err.Error()}
	}

	if p.OpenIDE {
		if bin := ResolveBinary("agy", r.cfg, nil); bin != "" {
			_ = exec.Command(bin, cwd).Start()
		}
	}

	return &protocol.Response{
		Action:   "agent_run",
		Status:   "completed",
		ExitCode: 0,
		Stdout:   fmt.Sprintf("queued task %s in %s bus inbox (retrieve with: gemini-bridge bus recv --agent %s --claim)", msg.ID, target, target),
		Data: map[string]any{
			"agent":      target,
			"transport":  "bus",
			"message_id": msg.ID,
			"cwd":        cwd,
		},
	}
}

func (r *Runner) buildInvocation(target, bin, cwd, mode string, p RunParams) (args []string, stdin []byte, outFile string, cleanup func(), err error) {
	if prof, ok := r.cfg.AgentProfiles[target]; ok {
		args = append(args, prof.Args...)
		if mode == "workspace-write" && len(prof.WriteArgs) > 0 {
			args = append(args, prof.WriteArgs...)
		}
		if p.Model != "" && prof.ModelFlag != "" {
			args = append(args, prof.ModelFlag, p.Model)
		}
		if cwd != "" && prof.CwdFlag != "" {
			args = append(args, prof.CwdFlag, cwd)
		}
		if strings.EqualFold(prof.PromptMode, "stdin") {
			stdin = []byte(p.Prompt)
		} else {
			args = append(args, p.Prompt)
		}
		return args, stdin, "", nil, nil
	}

	switch target {
	case "codex":
		tmpDir, mkErr := os.MkdirTemp("", "gemini_bridge_codex_*")
		if mkErr != nil {
			return nil, nil, "", nil, mkErr
		}
		outFile = filepath.Join(tmpDir, "last_message.txt")
		cleanup = func() { _ = os.RemoveAll(tmpDir) }

		args = []string{
			"exec",
			"--color", "never",
			"--skip-git-repo-check",
			"-s", mode,
			"-C", cwd,
			"-o", outFile,
		}
		if !p.PersistSession {
			args = append(args, "--ephemeral")
		}
		if p.Model != "" {
			args = append(args, "-m", p.Model)
		}
		args = append(args, "-")
		stdin = []byte(p.Prompt)
		return args, stdin, outFile, cleanup, nil

	case "gemini":
		args = []string{"-p", p.Prompt}
		if p.Model != "" {
			args = append(args, "-m", p.Model)
		}
		if mode == "workspace-write" {
			args = append(args, "--yolo")
		}
		return args, nil, "", nil, nil

	case "claude":
		permMode := "plan"
		if mode == "workspace-write" {
			permMode = "acceptEdits"
		}
		args = []string{
			"-p", p.Prompt,
			"--output-format", "text",
			"--permission-mode", permMode,
		}
		if p.Model != "" {
			args = append(args, "--model", p.Model)
		}
		return args, nil, "", nil, nil

	default:
		return nil, nil, "", nil, fmt.Errorf("no built-in adapter for %q; define it under agent_profiles in config.json", target)
	}
}
