package handlers

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"gemini-net-bridge/internal/protocol"
)

var gitBatchEnv = []string{
	"GIT_TERMINAL_PROMPT=0",
	"GIT_SSH_COMMAND=ssh -o BatchMode=yes -o ConnectTimeout=15",
}

func (r *Router) handleGitClone(ctx context.Context, req *protocol.Request) *protocol.Response {
	repoURL := strings.TrimSpace(req.String("url", ""))
	if err := r.cfg.ValidateGitURL(repoURL); err != nil {
		return denied(req.Action, err.Error())
	}

	dest, err := r.cfg.ValidateLocalPath(req.String("dest", ""))
	if err != nil {
		return denied(req.Action, err.Error())
	}
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		return failed(req.Action, "mkdir parent: "+err.Error())
	}

	args := []string{"clone"}
	if depth := req.Int("depth", 0); depth > 0 {
		args = append(args, "--depth", strconv.Itoa(depth))
	}
	if branch := strings.TrimSpace(req.String("branch", "")); branch != "" {
		if strings.HasPrefix(branch, "-") {
			return denied(req.Action, "invalid branch name")
		}
		args = append(args, "--branch", branch)
	}
	if req.Bool("single_branch", false) {
		args = append(args, "--single-branch")
	}
	if req.Bool("recurse_submodules", false) {
		args = append(args, "--recurse-submodules")
	}
	args = append(args, "--", repoURL, dest)

	out, errOut, code, timedOut := execBinary(ctx, "git", args, execOpts{Env: gitBatchEnv})
	return cmdResult(req.Action, out, errOut, code, timedOut, map[string]any{
		"url":  repoURL,
		"dest": dest,
	})
}

func (r *Router) handleGitPull(ctx context.Context, req *protocol.Request) *protocol.Response {
	repoDir, err := r.existingRepoDir(req)
	if err != nil {
		return denied(req.Action, err.Error())
	}

	args := []string{"pull"}
	if req.Bool("rebase", false) {
		args = append(args, "--rebase")
	} else if req.Bool("ff_only", true) {
		args = append(args, "--ff-only")
	}

	if remote := strings.TrimSpace(req.String("remote", "")); remote != "" {
		if strings.HasPrefix(remote, "-") {
			return denied(req.Action, "invalid remote")
		}
		args = append(args, remote)
		if branch := strings.TrimSpace(req.String("branch", "")); branch != "" {
			if strings.HasPrefix(branch, "-") {
				return denied(req.Action, "invalid branch")
			}
			args = append(args, branch)
		}
	}

	out, errOut, code, timedOut := execBinary(ctx, "git", args, execOpts{Dir: repoDir, Env: gitBatchEnv})
	return cmdResult(req.Action, out, errOut, code, timedOut, map[string]any{"repo_dir": repoDir})
}

func (r *Router) handleGitPush(ctx context.Context, req *protocol.Request) *protocol.Response {
	repoDir, err := r.existingRepoDir(req)
	if err != nil {
		return denied(req.Action, err.Error())
	}

	remote := strings.TrimSpace(req.String("remote", "origin"))
	if remote == "" || strings.HasPrefix(remote, "-") {
		return denied(req.Action, "invalid remote")
	}

	remoteURL, _, uCode, _ := execBinary(ctx, "git", []string{"remote", "get-url", remote}, execOpts{Dir: repoDir, Env: gitBatchEnv})
	if uCode != 0 {
		return failed(req.Action, "unable to resolve git remote URL for "+remote)
	}
	if err := r.cfg.ValidateGitURL(strings.TrimSpace(remoteURL)); err != nil {
		return denied(req.Action, err.Error())
	}

	args := []string{"push"}
	if req.Bool("set_upstream", false) {
		args = append(args, "-u")
	}
	args = append(args, remote)
	if branch := strings.TrimSpace(req.String("branch", "")); branch != "" {
		if strings.HasPrefix(branch, "-") {
			return denied(req.Action, "invalid branch")
		}
		args = append(args, branch)
	}

	out, errOut, code, timedOut := execBinary(ctx, "git", args, execOpts{Dir: repoDir, Env: gitBatchEnv})
	return cmdResult(req.Action, out, errOut, code, timedOut, map[string]any{"repo_dir": repoDir, "remote": remote})
}

func (r *Router) handleGitFetch(ctx context.Context, req *protocol.Request) *protocol.Response {
	repoDir, err := r.existingRepoDir(req)
	if err != nil {
		return denied(req.Action, err.Error())
	}

	args := []string{"fetch"}
	if req.Bool("all", false) {
		args = append(args, "--all")
	}
	if req.Bool("prune", false) {
		args = append(args, "--prune")
	}
	if remote := strings.TrimSpace(req.String("remote", "")); remote != "" {
		if strings.HasPrefix(remote, "-") {
			return denied(req.Action, "invalid remote")
		}
		args = append(args, remote)
	}

	out, errOut, code, timedOut := execBinary(ctx, "git", args, execOpts{Dir: repoDir, Env: gitBatchEnv})
	return cmdResult(req.Action, out, errOut, code, timedOut, map[string]any{"repo_dir": repoDir})
}

func (r *Router) handleGitStatus(ctx context.Context, req *protocol.Request) *protocol.Response {
	repoDir, err := r.existingRepoDir(req)
	if err != nil {
		return denied(req.Action, err.Error())
	}

	out, errOut, code, timedOut := execBinary(ctx, "git", []string{"status", "--short", "--branch"}, execOpts{
		Dir: repoDir,
		Env: gitBatchEnv,
	})
	return cmdResult(req.Action, out, errOut, code, timedOut, map[string]any{"repo_dir": repoDir})
}

func (r *Router) handleGitLsRemote(ctx context.Context, req *protocol.Request) *protocol.Response {
	repoURL := strings.TrimSpace(req.String("url", ""))
	if err := r.cfg.ValidateGitURL(repoURL); err != nil {
		return denied(req.Action, err.Error())
	}

	args := []string{"ls-remote"}
	if req.Bool("heads", false) {
		args = append(args, "--heads")
	}
	if req.Bool("tags", false) {
		args = append(args, "--tags")
	}
	args = append(args, "--", repoURL)
	if ref := strings.TrimSpace(req.String("ref", "")); ref != "" && !strings.HasPrefix(ref, "-") {
		args = append(args, ref)
	}

	out, errOut, code, timedOut := execBinary(ctx, "git", args, execOpts{Env: gitBatchEnv})
	return cmdResult(req.Action, out, errOut, code, timedOut, map[string]any{"url": repoURL})
}

func (r *Router) existingRepoDir(req *protocol.Request) (string, error) {
	raw := req.String("repo_dir", req.String("dest", ""))
	clean, err := r.cfg.ValidateLocalPath(raw)
	if err != nil {
		return "", err
	}
	if _, err := os.Stat(clean); err != nil {
		return "", fmt.Errorf("repository directory not found: %s", clean)
	}
	return clean, nil
}
