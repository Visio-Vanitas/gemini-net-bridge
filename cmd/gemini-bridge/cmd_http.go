package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"strings"
)

func runHTTP(args []string) int {
	fs := flag.NewFlagSet("http", flag.ExitOnError)
	queueDir := fs.String("queue", defaultQueueDir(), "IPC queue directory")
	rawURL := fs.String("url", "", "Target HTTP(S) URL")
	method := fs.String("method", "GET", "HTTP method")
	body := fs.String("body", "", "Request body")
	outFile := fs.String("out", "", "Save response body to local file")
	ttlSec := fs.Int("ttl", 300, "GET disk cache TTL in seconds")
	noCache := fs.Bool("no-cache", false, "Disable GET disk cache")
	timeoutSec := fs.Int("timeout", 60, "Timeout in seconds")
	asJSON := fs.Bool("json", false, "Print full JSON response")
	var hdrs listFlag
	fs.Var(&hdrs, "header", "Request header in Key:Value form (repeatable)")
	_ = fs.Parse(args)

	headers := map[string]string{}
	for _, h := range hdrs {
		if k, v, ok := strings.Cut(h, ":"); ok {
			headers[strings.TrimSpace(k)] = strings.TrimSpace(v)
		}
	}

	params := map[string]any{
		"url":      *rawURL,
		"method":   *method,
		"ttl_sec":  *ttlSec,
		"no_cache": *noCache,
	}
	if *body != "" {
		params["body"] = *body
	}
	if *outFile != "" {
		params["out_file"] = *outFile
	}
	if len(headers) > 0 {
		params["headers"] = headers
	}

	return submitAndPrint(*queueDir, "http_request", params, *timeoutSec, *asJSON)
}

func runGH(args []string) int {
	fs := flag.NewFlagSet("gh", flag.ExitOnError)
	queueDir := fs.String("queue", defaultQueueDir(), "IPC queue directory")
	repoDir := fs.String("repo-dir", "", "Optional working repository directory")
	timeoutSec := fs.Int("timeout", 60, "Timeout in seconds")
	asJSON := fs.Bool("json", false, "Print full JSON response")
	_ = fs.Parse(args)

	ghArgs := fs.Args()
	if len(ghArgs) == 0 {
		fmt.Fprintln(os.Stderr, "usage: gemini-bridge gh [--repo-dir DIR] -- <gh subcommand args...>")
		return 1
	}

	params := map[string]any{"args": ghArgs}
	if *repoDir != "" {
		params["repo_dir"] = *repoDir
	}
	return submitAndPrint(*queueDir, "gh_cli", params, *timeoutSec, *asJSON)
}

func runRaw(args []string) int {
	fs := flag.NewFlagSet("raw", flag.ExitOnError)
	queueDir := fs.String("queue", defaultQueueDir(), "IPC queue directory")
	action := fs.String("action", "", "Action name")
	paramsJSON := fs.String("params", "{}", "JSON object payload")
	timeoutSec := fs.Int("timeout", 120, "Timeout in seconds")
	asJSON := fs.Bool("json", true, "Print full JSON response")
	_ = fs.Parse(args)

	if strings.TrimSpace(*action) == "" {
		fmt.Fprintln(os.Stderr, "missing --action")
		return 1
	}
	var params map[string]any
	if err := json.Unmarshal([]byte(*paramsJSON), &params); err != nil {
		fmt.Fprintf(os.Stderr, "invalid --params JSON: %v\n", err)
		return 1
	}
	return submitAndPrint(*queueDir, *action, params, *timeoutSec, *asJSON)
}
