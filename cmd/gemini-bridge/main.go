package main

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"time"

	"gemini-net-bridge/internal/client"
	"gemini-net-bridge/internal/protocol"
)

type listFlag []string

func (l *listFlag) String() string { return strings.Join(*l, ",") }
func (l *listFlag) Set(v string) error {
	*l = append(*l, v)
	return nil
}

func main() {
	if len(os.Args) < 2 {
		printUsage()
		os.Exit(1)
	}

	cmd, args := os.Args[1], os.Args[2:]
	switch cmd {
	case "daemon":
		os.Exit(runDaemon(args))
	case "status":
		os.Exit(runStatus(args))
	case "agent":
		os.Exit(runAgent(args))
	case "bus":
		os.Exit(runBus(args))
	case "mcp":
		os.Exit(runMCP(args))
	case "ssh":
		os.Exit(runSSH(args))
	case "git":
		os.Exit(runGit(args))
	case "http":
		os.Exit(runHTTP(args))
	case "gh":
		os.Exit(runGH(args))
	case "raw":
		os.Exit(runRaw(args))
	case "version", "-v", "--version":
		fmt.Println("gemini-bridge", protocol.Version)
	case "help", "-h", "--help":
		printUsage()
	default:
		fmt.Fprintf(os.Stderr, "unknown command: %s\n\n", cmd)
		printUsage()
		os.Exit(1)
	}
}

func printUsage() {
	fmt.Printf(`gemini-bridge %s

Usage:
  gemini-bridge daemon [--config PATH] [--queue DIR] [--workers N]
  gemini-bridge status [--queue DIR] [--json]
  gemini-bridge agent  <list|run|poll> [flags]
  gemini-bridge bus    <send|recv|reply|status> [flags]
  gemini-bridge mcp    [--queue DIR] [--agent NAME]
  gemini-bridge ssh    <exec|probe|upload> [flags]
  gemini-bridge git    <clone|pull|fetch|status|ls-remote> [flags]
  gemini-bridge http   --url URL [--method GET] [--header K:V] [--body STR] [--out FILE]
  gemini-bridge gh     [--repo-dir DIR] [--timeout SEC] -- <gh args...>
  gemini-bridge raw    --action NAME [--params JSON] [--queue DIR] [--timeout SEC]
`, protocol.Version)
}

func defaultQueueDir() string {
	if q := strings.TrimSpace(os.Getenv("GEMINI_BRIDGE_QUEUE")); q != "" {
		return q
	}
	return protocol.DefaultQueueDir
}

func submitAndPrint(queueDir, action string, params map[string]any, timeoutSec int, asJSON bool) int {
	c := client.New(queueDir)
	resp, err := c.Call(&protocol.Request{
		Action:     action,
		TimeoutSec: timeoutSec,
		Params:     params,
	}, time.Duration(timeoutSec+5)*time.Second)
	if err != nil {
		fmt.Fprintf(os.Stderr, "gemini-bridge: %v\n", err)
		return 1
	}

	if asJSON {
		b, _ := json.MarshalIndent(resp, "", "  ")
		fmt.Println(string(b))
		return resp.ExitCode
	}

	if resp.Stdout != "" {
		fmt.Print(resp.Stdout)
		if !strings.HasSuffix(resp.Stdout, "\n") {
			fmt.Println()
		}
	}
	if resp.Stderr != "" {
		fmt.Fprint(os.Stderr, resp.Stderr)
		if !strings.HasSuffix(resp.Stderr, "\n") {
			fmt.Fprintln(os.Stderr)
		}
	}
	return resp.ExitCode
}
