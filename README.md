# gemini-net-bridge

English | [简体中文](./README_zh.md)

`gemini-net-bridge` is a small, zero-dependency Go daemon and CLI that lets sandboxed AI coding agents on macOS perform controlled SSH, Git, HTTP(S), and GitHub CLI (`gh`) operations through an atomic file queue in `/tmp`.

## Motivation

Sandboxed local agent tasks on macOS typically restrict outbound network sockets and process inspection (`/bin/ps`) unless interactive network elevation is granted per command, while still allowing reads and writes under `/tmp`.

`gemini-net-bridge` splits execution across a single static binary (`gemini-bridge`):

- **Host daemon (`gemini-bridge daemon`)**: runs unsandboxed in the user session (via `launchd` or a terminal), watches `/tmp/gemini_bridge/inbox`, executes allowlisted operations concurrently, and writes periodic heartbeats to `/tmp/gemini_bridge/heartbeat.json`.
- **Sandbox client (`gemini-bridge status|ssh|git|http|gh|raw`)**: installed at `/tmp/gemini_bridge/bin/gemini-bridge`, submits JSON requests atomically, and polls `/tmp/gemini_bridge/outbox` without requiring network privileges inside the sandbox.

## How It Works

1. The client writes a request via temporary file + `fsync` + `rename` into `<queue>/inbox/<id>.json`.
2. The daemon claims each request with an atomic `rename` to `<queue>/processing/<id>.json` and dispatches it to a bounded worker pool.
3. On completion, the worker writes `<queue>/outbox/<id>.result.json` atomically and archives the request under `<queue>/processed/`.
4. Every 2 seconds, the daemon updates `<queue>/heartbeat.json` so sandboxed tasks can verify liveness without calling `ps`.

## Layout

```text
cmd/gemini-bridge/       CLI entry point and subcommand flag parsers
internal/protocol/       Wire types, atomic file I/O, credential redaction
internal/config/         JSON config loader and host/path policy checks
internal/client/         Queue submission and adaptive backoff polling
internal/handlers/       Action router and ssh / git / http / gh handlers
internal/daemon/         Worker pool, inbox scanner, heartbeat writer
scripts/                 Control script and macOS LaunchAgent template
```

## Build & Run

Requires Go 1.24+ on macOS (or Linux). No third-party Go modules are used.

```bash
# Build and copy binary to /tmp/gemini_bridge/bin/gemini-bridge
make install

# Run tests
make test
```

Start the host daemon in the background:

```bash
# Option 1: persistent macOS LaunchAgent (starts at login)
./scripts/bridge_ctl.sh install-launchd

# Option 2: background process for the current session
./scripts/bridge_ctl.sh start

# Check daemon status
./scripts/bridge_ctl.sh status
```

## CLI Usage

From inside any sandboxed task (or regular shell):

```bash
BIN=/tmp/gemini_bridge/bin/gemini-bridge

# Liveness check (reads heartbeat.json)
$BIN status

# SSH connectivity probe, remote command, and file upload
$BIN ssh probe --host my-server
$BIN ssh exec --host my-server --cwd /srv/app --cmd "uname -a && uptime"
$BIN ssh exec --host my-server --stdin-file /tmp/job.sh --cmd "bash -s"
$BIN ssh upload --host my-server --local /tmp/archive.tar.gz --remote /tmp/archive.tar.gz

# Git operations (non-interactive)
$BIN git clone --url https://github.com/org/repo.git --dest /tmp/repo --depth 1
$BIN git pull --repo-dir /tmp/repo
$BIN git fetch --repo-dir /tmp/repo --all --prune
$BIN git status --repo-dir /tmp/repo
$BIN git ls-remote --url https://github.com/org/repo.git --heads

# HTTP(S) requests (with local GET cache and file download)
$BIN http --url https://api.github.com/repos/leanprover/lean4 --ttl 300
$BIN http --url https://raw.githubusercontent.com/org/repo/main/README.md --out /tmp/README.md

# GitHub CLI
$BIN gh -- pr list --repo org/repo --limit 5

# Raw JSON RPC call
$BIN raw --action ping
```

Pass `--json` to any subcommand to inspect the full response envelope (`status`, `exit_code`, `stdout`, `stderr`, `data`, `cached`, `elapsed_sec`).

## Configuration

The daemon loads `~/.config/gemini-bridge/config.json` automatically if present (or `$GEMINI_BRIDGE_CONFIG` / `--config PATH`). Copy `config.example.json` as a starting point:

```bash
mkdir -p ~/.config/gemini-bridge
cp config.example.json ~/.config/gemini-bridge/config.json
./scripts/bridge_ctl.sh restart
```

Key settings:

| Field | Default | Description |
| --- | --- | --- |
| `queue_dir` | `/tmp/gemini_bridge` | Primary IPC directory |
| `extra_queues` | `[]` | Additional queue directories to watch concurrently |
| `workers` | `6` | Max concurrent jobs |
| `allowed_http_hosts` | GitHub, arXiv, PyPI, Go proxy | Hostnames or `*.domain` patterns allowed for `http` (including redirects) |
| `allow_http_wildcard` | `false` | Allow any HTTP(S) host when `true` |
| `allowed_git_hosts` | GitHub, GitLab, Bitbucket, Codeberg, Gitee, Hugging Face | Allowed Git remote hosts |
| `allow_any_ssh_host` | `true` | Permit any valid SSH host/alias (`false` enforces `allowed_ssh_hosts`) |
| `allowed_base_dirs` | `~`, `/tmp`, `/private/tmp`, `/Volumes` | Local directory prefixes allowed for file reads/writes and `git clone` |

## Security Model

- **No arbitrary local shell action**: the daemon dispatches a fixed action map (`ping`, `ssh_*`, `git_*`, `http_request`, `gh_cli`) and invokes binaries directly via `exec.CommandContext` without local shell interpolation.
- **Non-interactive execution**: SSH runs with `BatchMode=yes` and bounded `ConnectTimeout`; Git runs with `GIT_TERMINAL_PROMPT=0`; `gh` runs with `GH_PROMPT_DISABLED=1` and restricts `gh auth` to read-only `gh auth status`.
- **Host & path confinement**: HTTP requests (and every redirect hop), Git remotes, and local file paths are checked against config allowlists before execution.
- **Output redaction**: Bearer/Basic headers, GitHub tokens, URL passwords, private key blocks, and common `token=` / `api_key=` patterns are masked before writing results to `outbox/`.

## License

[MIT](./LICENSE)
