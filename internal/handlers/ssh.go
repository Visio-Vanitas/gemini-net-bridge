package handlers

import (
	"context"
	"encoding/base64"
	"fmt"
	"os"
	"strconv"
	"strings"

	"gemini-net-bridge/internal/protocol"
)

func (r *Router) resolveSSHHost(req *protocol.Request) (string, error) {
	host := strings.TrimSpace(req.String("host", r.cfg.DefaultSSHHost))
	if host == "" {
		return "", fmt.Errorf("missing required param: host")
	}
	if err := r.cfg.ValidateSSHHost(host); err != nil {
		return "", err
	}
	return host, nil
}

func sshArgs(req *protocol.Request, host string) ([]string, error) {
	connectTimeout := req.Int("connect_timeout", 10)
	if connectTimeout < 2 {
		connectTimeout = 2
	} else if connectTimeout > 60 {
		connectTimeout = 60
	}

	args := []string{
		"-o", "BatchMode=yes",
		"-o", fmt.Sprintf("ConnectTimeout=%d", connectTimeout),
		"-o", "ServerAliveInterval=15",
		"-o", "ServerAliveCountMax=3",
	}

	if port := req.Int("port", 0); port > 0 {
		if port > 65535 {
			return nil, fmt.Errorf("invalid port: %d", port)
		}
		args = append(args, "-p", strconv.Itoa(port))
	}

	if keyPath := strings.TrimSpace(req.String("identity_file", "")); keyPath != "" {
		if strings.HasPrefix(keyPath, "-") {
			return nil, fmt.Errorf("invalid identity_file")
		}
		args = append(args, "-i", keyPath)
	}

	return append(args, host), nil
}

func (r *Router) handleSSHExec(ctx context.Context, req *protocol.Request) *protocol.Response {
	host, err := r.resolveSSHHost(req)
	if err != nil {
		return denied(req.Action, err.Error())
	}

	remoteCmd := strings.TrimSpace(req.String("command", ""))
	if remoteCmd == "" {
		return failed(req.Action, "missing required param: command")
	}
	if cwd := strings.TrimSpace(req.String("cwd", "")); cwd != "" {
		remoteCmd = fmt.Sprintf("cd %s && %s", posixQuote(cwd), remoteCmd)
	}

	var stdin []byte
	if stdinFile := strings.TrimSpace(req.String("stdin_file", "")); stdinFile != "" {
		clean, err := r.cfg.ValidateLocalPath(stdinFile)
		if err != nil {
			return denied(req.Action, err.Error())
		}
		stdin, err = os.ReadFile(clean)
		if err != nil {
			return failed(req.Action, "read stdin_file: "+err.Error())
		}
	}

	args, err := sshArgs(req, host)
	if err != nil {
		return failed(req.Action, err.Error())
	}
	args = append(args, remoteCmd)

	out, errOut, code, timedOut := execBinary(ctx, "ssh", args, execOpts{Stdin: stdin})
	return cmdResult(req.Action, out, errOut, code, timedOut, map[string]any{"host": host})
}

func (r *Router) handleSSHProbe(ctx context.Context, req *protocol.Request) *protocol.Response {
	host, err := r.resolveSSHHost(req)
	if err != nil {
		return denied(req.Action, err.Error())
	}

	args, err := sshArgs(req, host)
	if err != nil {
		return failed(req.Action, err.Error())
	}
	args = append(args, "echo HOST=$(hostname); echo USER=$(whoami); echo UNAME=$(uname -srm); echo PWD=$(pwd)")

	out, errOut, code, timedOut := execBinary(ctx, "ssh", args, execOpts{})
	return cmdResult(req.Action, out, errOut, code, timedOut, map[string]any{
		"host":      host,
		"reachable": code == 0 && !timedOut,
	})
}

func (r *Router) handleSSHUpload(ctx context.Context, req *protocol.Request) *protocol.Response {
	host, err := r.resolveSSHHost(req)
	if err != nil {
		return denied(req.Action, err.Error())
	}

	localPath := strings.TrimSpace(req.String("local_path", ""))
	remotePath := strings.TrimSpace(req.String("remote_path", ""))
	if localPath == "" || remotePath == "" {
		return failed(req.Action, "local_path and remote_path are required")
	}

	cleanLocal, err := r.cfg.ValidateLocalPath(localPath)
	if err != nil {
		return denied(req.Action, err.Error())
	}
	raw, err := os.ReadFile(cleanLocal)
	if err != nil {
		return failed(req.Action, "read local_path: "+err.Error())
	}

	args, err := sshArgs(req, host)
	if err != nil {
		return failed(req.Action, err.Error())
	}
	qRemote := posixQuote(remotePath)
	args = append(args, fmt.Sprintf("mkdir -p $(dirname %s) && base64 -d > %s", qRemote, qRemote))

	encoded := []byte(base64.StdEncoding.EncodeToString(raw))
	out, errOut, code, timedOut := execBinary(ctx, "ssh", args, execOpts{Stdin: encoded})
	return cmdResult(req.Action, out, errOut, code, timedOut, map[string]any{
		"host":        host,
		"local_path":  cleanLocal,
		"remote_path": remotePath,
		"bytes":       len(raw),
	})
}
