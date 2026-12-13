package main

import (
	"flag"
	"fmt"
	"os"
)

func runSSH(args []string) int {
	if len(args) == 0 {
		fmt.Fprintln(os.Stderr, "usage: gemini-bridge ssh <exec|probe|upload> [flags]")
		return 1
	}

	op := args[0]
	fs := flag.NewFlagSet("ssh "+op, flag.ExitOnError)
	queueDir := fs.String("queue", defaultQueueDir(), "IPC queue directory")
	host := fs.String("host", "", "SSH host alias or user@host")
	cmdStr := fs.String("cmd", "", "Remote command (for exec)")
	cwd := fs.String("cwd", "", "Remote working directory (for exec)")
	stdinFile := fs.String("stdin-file", "", "Local file piped to remote stdin")
	localPath := fs.String("local", "", "Local source path (for upload)")
	remotePath := fs.String("remote", "", "Remote destination path (for upload)")
	keyFile := fs.String("identity", "", "Optional SSH private key path")
	port := fs.Int("port", 0, "Optional SSH port")
	timeoutSec := fs.Int("timeout", 120, "Timeout in seconds")
	asJSON := fs.Bool("json", false, "Print full JSON response")
	_ = fs.Parse(args[1:])

	params := map[string]any{}
	if *host != "" {
		params["host"] = *host
	}
	if *port > 0 {
		params["port"] = *port
	}
	if *keyFile != "" {
		params["identity_file"] = *keyFile
	}

	var action string
	switch op {
	case "exec":
		action = "ssh_exec"
		params["command"] = *cmdStr
		if *cwd != "" {
			params["cwd"] = *cwd
		}
		if *stdinFile != "" {
			params["stdin_file"] = *stdinFile
		}
	case "probe":
		action = "ssh_probe"
	case "upload":
		action = "ssh_upload"
		params["local_path"] = *localPath
		params["remote_path"] = *remotePath
	default:
		fmt.Fprintf(os.Stderr, "unknown ssh subcommand %q (expected exec, probe, or upload)\n", op)
		return 1
	}

	return submitAndPrint(*queueDir, action, params, *timeoutSec, *asJSON)
}
