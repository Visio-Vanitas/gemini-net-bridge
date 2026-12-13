package handlers

import (
	"context"
	"strings"

	"gemini-net-bridge/internal/protocol"
)

var allowedGHCommands = map[string]bool{
	"api":     true,
	"auth":    true,
	"issue":   true,
	"pr":      true,
	"release": true,
	"repo":    true,
	"run":     true,
	"search":  true,
	"status":  true,
}

func (r *Router) handleGHCLI(ctx context.Context, req *protocol.Request) *protocol.Response {
	args := req.StringSlice("args")
	if len(args) == 0 {
		return failed(req.Action, "missing required param: args")
	}

	top := strings.TrimSpace(args[0])
	if !allowedGHCommands[top] {
		return denied(req.Action, "gh subcommand not permitted: "+top)
	}
	if top == "auth" && (len(args) < 2 || args[1] != "status") {
		return denied(req.Action, "only 'gh auth status' is permitted")
	}

	var dir string
	if repoDir := strings.TrimSpace(req.String("repo_dir", "")); repoDir != "" {
		clean, err := r.cfg.ValidateLocalPath(repoDir)
		if err != nil {
			return denied(req.Action, err.Error())
		}
		dir = clean
	}

	out, errOut, code, timedOut := execBinary(ctx, "gh", args, execOpts{
		Dir: dir,
		Env: []string{"GH_PROMPT_DISABLED=1", "NO_COLOR=1"},
	})
	return cmdResult(req.Action, out, errOut, code, timedOut, map[string]any{"subcommand": top})
}
