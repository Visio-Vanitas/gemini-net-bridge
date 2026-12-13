package main

import (
	"flag"
	"fmt"
	"os"
)

func runGit(args []string) int {
	if len(args) == 0 {
		fmt.Fprintln(os.Stderr, "usage: gemini-bridge git <clone|pull|fetch|status|ls-remote> [flags]")
		return 1
	}

	op := args[0]
	fs := flag.NewFlagSet("git "+op, flag.ExitOnError)
	queueDir := fs.String("queue", defaultQueueDir(), "IPC queue directory")
	repoURL := fs.String("url", "", "Repository URL")
	dest := fs.String("dest", "", "Destination path (for clone)")
	repoDir := fs.String("repo-dir", "", "Local repository path (for pull/fetch/status)")
	branch := fs.String("branch", "", "Branch or tag")
	remote := fs.String("remote", "", "Remote name")
	ref := fs.String("ref", "", "Ref pattern (for ls-remote)")
	depth := fs.Int("depth", 0, "Shallow clone depth")
	singleBranch := fs.Bool("single-branch", false, "Clone single branch only")
	submodules := fs.Bool("submodules", false, "Recurse submodules on clone")
	rebase := fs.Bool("rebase", false, "Pull with --rebase")
	all := fs.Bool("all", false, "Fetch all remotes")
	prune := fs.Bool("prune", false, "Prune remote-tracking branches")
	heads := fs.Bool("heads", false, "Restrict ls-remote to heads")
	tags := fs.Bool("tags", false, "Restrict ls-remote to tags")
	timeoutSec := fs.Int("timeout", 180, "Timeout in seconds")
	asJSON := fs.Bool("json", false, "Print full JSON response")
	_ = fs.Parse(args[1:])

	params := map[string]any{}
	var action string

	switch op {
	case "clone":
		action = "git_clone"
		params["url"] = *repoURL
		params["dest"] = *dest
		if *branch != "" {
			params["branch"] = *branch
		}
		if *depth > 0 {
			params["depth"] = *depth
		}
		if *singleBranch {
			params["single_branch"] = true
		}
		if *submodules {
			params["recurse_submodules"] = true
		}
	case "pull":
		action = "git_pull"
		params["repo_dir"] = *repoDir
		params["rebase"] = *rebase
		if *remote != "" {
			params["remote"] = *remote
		}
		if *branch != "" {
			params["branch"] = *branch
		}
	case "push":
		action = "git_push"
		params["repo_dir"] = *repoDir
		if *remote != "" {
			params["remote"] = *remote
		}
		if *branch != "" {
			params["branch"] = *branch
		}
	case "fetch":
		action = "git_fetch"
		params["repo_dir"] = *repoDir
		params["all"] = *all
		params["prune"] = *prune
		if *remote != "" {
			params["remote"] = *remote
		}
	case "status":
		action = "git_status"
		params["repo_dir"] = *repoDir
	case "ls-remote":
		action = "git_ls_remote"
		params["url"] = *repoURL
		params["heads"] = *heads
		params["tags"] = *tags
		if *ref != "" {
			params["ref"] = *ref
		}
	default:
		fmt.Fprintf(os.Stderr, "unknown git subcommand %q\n", op)
		return 1
	}

	return submitAndPrint(*queueDir, action, params, *timeoutSec, *asJSON)
}
