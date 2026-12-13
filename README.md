# gemini-net-bridge

English | [简体中文](./README_zh.md)

`gemini-net-bridge` is a zero-dependency Go daemon, CLI, and stdio MCP server that connects sandboxed AI coding agents on macOS (`gemini`, `agy` / Antigravity, `codex`, `claude`) to each other and to controlled SSH, Git, HTTP(S), and GitHub CLI (`gh`) operations through an atomic file queue in `/tmp`.

## Motivation

Sandboxed local agent tasks on macOS restrict outbound sockets, sibling agent spawning, and process-table inspection (`/bin/ps`), while leaving `/tmp` readable and writable across sessions.

`gemini-net-bridge` compiles to a single static binary (`gemini-bridge`) with three roles:

- **Host daemon (`gemini-bridge daemon`)**: runs unsandboxed in the user session, watches `/tmp/gemini_bridge/inbox`, executes allowlisted network and headless CLI agent jobs (`codex`, `gemini`, `claude`, or custom `agent_profiles`), and updates `/tmp/gemini_bridge/heartbeat.json` every 2 seconds.
- **Peer-to-peer Agent Bus (`gemini-bridge bus`)**: an atomic mailbox under `/tmp/gemini_bridge/bus` so live IDE/GUI sessions (`agy`, Gemini desktop tasks) and CLI agents (`codex`, `claude`) can exchange tasks and replies asynchronously or synchronously (`--wait`).
- **Stdio MCP Server (`gemini-bridge mcp`)**: exposes `agent_list`, `agent_run`, `agent_poll`, `bus_send`, `bus_recv`, `bus_reply`, and network bridge actions over standard MCP stdio (supporting both newline-delimited JSON-RPC and `Content-Length` framing).

## Layout

```text
cmd/gemini-bridge/       CLI entry point and subcommands (daemon, agent, bus, mcp, ssh, git, http, gh)
internal/agents/         Local agent discovery, headless CLI adapters, async jobs, recursion guard
internal/bus/            Atomic peer-to-peer agent mailbox (inbox / claimed / replies / done)
internal/mcp/            Zero-dependency stdio MCP server
internal/protocol/       Wire types, atomic file I/O, credential redaction
internal/config/         JSON config loader and host/path/agent policy checks
internal/client/         Queue submission and adaptive backoff polling
internal/handlers/       Action router and ssh / git / http / gh / agent / bus handlers
internal/daemon/         Worker pool, inbox scanner, heartbeat writer
scripts/                 Control script and macOS LaunchAgent template
```

## Build & Run

Requires Go 1.24+ on macOS (or Linux). No third-party Go modules are used.

```bash
# Build and install binary to /tmp/gemini_bridge/bin/gemini-bridge
make install

# Run unit and race tests
make test
```

Start or restart the host daemon:

```bash
# Persistent macOS LaunchAgent (recommended)
./scripts/bridge_ctl.sh install-launchd

# Or start/restart in the current session
./scripts/bridge_ctl.sh restart
./scripts/bridge_ctl.sh status
```

## Multi-Agent Interoperability (`gemini` / `agy` / `codex` / `claude`)

### 1. Direct CLI Delegation (`agent`)

Discover installed local agent CLIs and delegate tasks across sandboxes:

```bash
BIN=/tmp/gemini_bridge/bin/gemini-bridge

# Probe installed agents (codex, gemini, claude, agy) and bus queue counts
$BIN agent list

# Call Codex non-interactively from a Gemini or Antigravity task (read-only by default)
$BIN agent run --agent codex --cwd /tmp/repo \
  --prompt "Audit internal/daemon/daemon.go for race conditions and summarize findings."

# Allow workspace edits when needed
$BIN agent run --agent codex --mode workspace-write --cwd /tmp/repo \
  --prompt "Add table-driven tests for ValidateGitURL."

# Asynchronous execution for long-running tasks (avoids short tool call timeouts)
JOB=$($BIN agent run --agent codex --cwd /tmp/repo --async --prompt "Refactor parser and run tests.")
$BIN agent poll --id "$JOB" --wait 30
```

`GEMINI_BRIDGE_AGENT_DEPTH` is incremented on every child agent call and enforced against `max_agent_depth` (default `2`) to prevent `Agent A -> Agent B -> Agent A` loops.

### 2. Peer-to-Peer Mailbox for Live IDE Sessions (`bus`)

GUI/IDE-hosted sessions (such as Antigravity `agy` or an active Gemini desktop session) do not expose a headless stdout REPL. They exchange tasks with `codex` / `claude` / each other through the shared bus:

```bash
# Codex sends a task to an active agy session (optionally add --wait --wait-sec 120)
MSG_ID=$($BIN bus send --from codex --to agy --cwd /tmp/repo --prompt "Verify the UI diff on branch feat/bus")

# Active agy session claims pending tasks from its inbox
$BIN bus recv --agent agy --claim

# agy posts the result back so any waiting caller receives it immediately
$BIN bus reply --id "$MSG_ID" --from agy --output "Verified: layout renders cleanly."
```

### 3. Register as an MCP Server (`mcp`)

Register `/tmp/gemini_bridge/bin/gemini-bridge mcp` so Codex, Antigravity (`agy`), Gemini CLI, and Claude Code gain native MCP tools (`agent_list`, `agent_run`, `agent_poll`, `bus_send`, `bus_recv`, `bus_reply`, `bridge_ssh_exec`, `bridge_git_clone`, `bridge_http_request`, `bridge_gh_cli`):

```bash
# Register in OpenAI Codex CLI
codex mcp add gemini-bridge -- /tmp/gemini_bridge/bin/gemini-bridge mcp --agent codex
```

For Antigravity (`agy`), Gemini CLI, or Claude Code `mcpServers` JSON configuration:

```json
{
  "mcpServers": {
    "gemini-bridge": {
      "command": "/tmp/gemini_bridge/bin/gemini-bridge",
      "args": ["mcp", "--agent", "agy"]
    }
  }
}
```

## Network Operations (`ssh` / `git` / `http` / `gh`)

```bash
BIN=/tmp/gemini_bridge/bin/gemini-bridge

# Health check without ps
$BIN status

# SSH
$BIN ssh probe --host my-server
$BIN ssh exec --host my-server --cwd /srv/app --cmd "uname -a && uptime"
$BIN ssh upload --host my-server --local /tmp/archive.tar.gz --remote /tmp/archive.tar.gz

# Git
$BIN git clone --url https://github.com/org/repo.git --dest /tmp/repo --depth 1
$BIN git pull --repo-dir /tmp/repo
$BIN git ls-remote --url https://github.com/org/repo.git --heads

# HTTP(S) with local GET cache
$BIN http --url https://api.github.com/repos/leanprover/lean4 --ttl 300
$BIN http --url https://raw.githubusercontent.com/org/repo/main/README.md --out /tmp/README.md

# GitHub CLI
$BIN gh -- pr list --repo org/repo --limit 5
```

## Configuration

Copy `config.example.json` to `~/.config/gemini-bridge/config.json` and run `./scripts/bridge_ctl.sh restart` to customize policy or register custom CLI agents under `agent_profiles`:

| Field | Default | Description |
| --- | --- | --- |
| `queue_dir` | `/tmp/gemini_bridge` | Primary IPC and bus root directory |
| `workers` | `6` | Max concurrent daemon jobs |
| `allowed_agents` | `codex`, `gemini`, `claude`, `agy` | Agents permitted for `agent run` |
| `max_agent_depth` | `2` | Maximum nested cross-agent call depth |
| `agent_profiles` | `{}` | Custom CLI agent definitions (`binary`, `args`, `write_args`, `model_flag`, `cwd_flag`, `prompt_mode`, `env`) |
| `allowed_http_hosts` | GitHub, arXiv, PyPI, Go proxy | Hostnames or `*.domain` patterns allowed for `http` |
| `allowed_git_hosts` | GitHub, GitLab, Bitbucket, Codeberg, Gitee, Hugging Face | Allowed Git remote hosts |
| `allowed_base_dirs` | `~`, `/tmp`, `/private/tmp`, `/Volumes` | Local directory prefixes allowed for agent `cwd`, file I/O, and `git clone` |

## Security Model

- **No arbitrary local shell action**: fixed action dispatch (`exec.CommandContext` argument arrays only, never `sh -c`).
- **Read-only agent default & loop protection**: `agent run` defaults to `read-only` sandbox/plan mode unless `--mode workspace-write` is explicitly passed, confines `--cwd` to `allowed_base_dirs`, and enforces `max_agent_depth`.
- **Non-interactive execution**: SSH (`BatchMode=yes`), Git (`GIT_TERMINAL_PROMPT=0`), `gh` (`GH_PROMPT_DISABLED=1`), and headless agent CLIs run strictly without TTY prompts.
- **Output redaction**: Bearer/Basic headers, GitHub tokens, URL passwords, private key blocks, and `token=` / `api_key=` values are masked before writing results.

## License

[MIT](./LICENSE)
