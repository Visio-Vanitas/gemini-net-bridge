package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"time"

	"gemini-net-bridge/internal/agents"
	"gemini-net-bridge/internal/bus"
	"gemini-net-bridge/internal/mcp"
)

func runAgent(args []string) int {
	if len(args) == 0 {
		fmt.Fprintln(os.Stderr, "usage: gemini-bridge agent <list|run|poll> [flags]")
		return 1
	}

	op := args[0]
	fs := flag.NewFlagSet("agent "+op, flag.ExitOnError)
	queueDir := fs.String("queue", defaultQueueDir(), "IPC queue directory")
	target := fs.String("agent", "", "Target agent (codex, gemini, claude, agy)")
	from := fs.String("from", "", "Caller agent label")
	prompt := fs.String("prompt", "", "Task prompt for target agent")
	cwd := fs.String("cwd", "", "Working directory")
	mode := fs.String("mode", "read-only", "Sandbox mode: read-only or workspace-write")
	model := fs.String("model", "", "Optional model override")
	async := fs.Bool("async", false, "Run in background and return job_id immediately")
	persist := fs.Bool("persist-session", false, "Persist target CLI session history")
	openIDE := fs.Bool("open-ide", false, "Open workspace in IDE when routing to agy")
	jobID := fs.String("id", "", "Async job_id (for poll)")
	waitSec := fs.Int("wait", 0, "Seconds to block waiting on poll (0-120)")
	timeoutSec := fs.Int("timeout", 240, "Timeout in seconds")
	asJSON := fs.Bool("json", false, "Print full JSON response")
	_ = fs.Parse(args[1:])

	switch op {
	case "list":
		return submitAndPrint(*queueDir, "agent_list", nil, 15, *asJSON)

	case "run":
		params := map[string]any{
			"agent":           *target,
			"prompt":          *prompt,
			"mode":            *mode,
			"depth":           agents.CurrentEnvDepth(),
			"async":           *async,
			"persist_session": *persist,
			"open_ide":        *openIDE,
		}
		if *from != "" {
			params["from"] = *from
		}
		if *cwd != "" {
			params["cwd"] = *cwd
		}
		if *model != "" {
			params["model"] = *model
		}
		return submitAndPrint(*queueDir, "agent_run", params, *timeoutSec, *asJSON)

	case "poll":
		params := map[string]any{
			"job_id":   *jobID,
			"wait_sec": *waitSec,
		}
		return submitAndPrint(*queueDir, "agent_poll", params, *waitSec+15, *asJSON)

	default:
		fmt.Fprintf(os.Stderr, "unknown agent subcommand %q (expected list, run, or poll)\n", op)
		return 1
	}
}

func runBus(args []string) int {
	if len(args) == 0 {
		fmt.Fprintln(os.Stderr, "usage: gemini-bridge bus <send|recv|reply|status> [flags]")
		return 1
	}

	op := args[0]
	fs := flag.NewFlagSet("bus "+op, flag.ExitOnError)
	queueDir := fs.String("queue", defaultQueueDir(), "IPC queue directory")
	to := fs.String("to", "", "Recipient agent name (e.g. agy, gemini, codex)")
	from := fs.String("from", "peer", "Sender agent name")
	agentName := fs.String("agent", "", "Inbox owner name (for recv)")
	prompt := fs.String("prompt", "", "Task prompt (for send)")
	cwd := fs.String("cwd", "", "Optional workspace directory")
	msgID := fs.String("id", "", "Message ID (for reply)")
	output := fs.String("output", "", "Reply text (for reply)")
	status := fs.String("status", "completed", "Reply status: completed or error")
	claim := fs.Bool("claim", true, "Atomically claim messages on recv")
	limit := fs.Int("limit", 10, "Maximum messages to receive")
	wait := fs.Bool("wait", false, "Wait synchronously for peer reply")
	waitSec := fs.Int("wait-sec", 60, "Timeout in seconds when --wait is set")
	asJSON := fs.Bool("json", false, "Print JSON output")
	var files listFlag
	fs.Var(&files, "file", "Context file path (repeatable)")
	_ = fs.Parse(args[1:])

	// Direct local queue operations under <queue>/bus work inside any sandbox
	// immediately, without requiring a host daemon round-trip.
	b := bus.New(*queueDir)

	switch op {
	case "send":
		msg, err := b.Send(bus.SendRequest{
			From:   *from,
			To:     *to,
			Cwd:    *cwd,
			Prompt: *prompt,
			Files:  files,
			Depth:  agents.CurrentEnvDepth(),
		})
		if err != nil {
			fmt.Fprintf(os.Stderr, "bus send: %v\n", err)
			return 1
		}
		if *wait {
			rep, err := b.WaitReply(msg.ID, time.Duration(*waitSec)*time.Second)
			if err != nil {
				fmt.Fprintf(os.Stderr, "bus wait: %v\n", err)
				return 124
			}
			if *asJSON {
				raw, _ := json.MarshalIndent(rep, "", "  ")
				fmt.Println(string(raw))
			} else {
				fmt.Println(rep.Output)
			}
			if rep.Status != "completed" {
				return 1
			}
			return 0
		}
		if *asJSON {
			raw, _ := json.MarshalIndent(msg, "", "  ")
			fmt.Println(string(raw))
		} else {
			fmt.Println(msg.ID)
		}
		return 0

	case "recv":
		msgs, err := b.Recv(*agentName, *claim, *limit)
		if err != nil {
			fmt.Fprintf(os.Stderr, "bus recv: %v\n", err)
			return 1
		}
		raw, _ := json.MarshalIndent(msgs, "", "  ")
		fmt.Println(string(raw))
		return 0

	case "reply":
		rep, err := b.WriteReply(*msgID, *from, *status, *output)
		if err != nil {
			fmt.Fprintf(os.Stderr, "bus reply: %v\n", err)
			return 1
		}
		if *asJSON {
			raw, _ := json.MarshalIndent(rep, "", "  ")
			fmt.Println(string(raw))
		} else {
			fmt.Println(rep.MessageID)
		}
		return 0

	case "status":
		sum := b.Summary()
		raw, _ := json.MarshalIndent(sum, "", "  ")
		fmt.Println(string(raw))
		return 0

	default:
		fmt.Fprintf(os.Stderr, "unknown bus subcommand %q (expected send, recv, reply, or status)\n", op)
		return 1
	}
}

func runMCP(args []string) int {
	fs := flag.NewFlagSet("mcp", flag.ExitOnError)
	queueDir := fs.String("queue", defaultQueueDir(), "IPC queue directory")
	selfAgent := fs.String("agent", "", "Default caller agent identity for bus messages")
	_ = fs.Parse(args)

	srv := &mcp.Server{
		QueueDir:  *queueDir,
		SelfAgent: *selfAgent,
	}
	if err := srv.Serve(os.Stdin, os.Stdout); err != nil {
		fmt.Fprintf(os.Stderr, "mcp server error: %v\n", err)
		return 1
	}
	return 0
}
