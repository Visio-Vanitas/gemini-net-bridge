# gemini-net-bridge

[English](./README.md) | 简体中文

`gemini-net-bridge` 是一个零外部依赖的轻量 Go 守护进程、CLI 与 stdio MCP 服务端，通过 `/tmp` 下的原子文件队列，打通 macOS 上沙盒化的本地 AI 智能体（`gemini`、`agy` / Antigravity、`codex`、`claude`）之间的双向互调，并提供受控的 SSH、Git、HTTP(S) 与 GitHub CLI (`gh`) 网络能力。

## 设计背景

macOS 上的沙盒化 AI 任务默认限制外部网络连接、跨智能体子进程拉起以及宿主机进程表访问（`/bin/ps`），但不同会话均可读写 `/tmp`。

`gemini-net-bridge` 编译为单个静态二进制 `gemini-bridge`，同时承担三项职责：

- **宿主机守护进程 (`gemini-bridge daemon`)**：在无沙盒用户会话中后台运行，监听 `/tmp/gemini_bridge/inbox`，并发执行白名单内的网络操作与无头 CLI 智能体调用（`codex`、`gemini`、`claude` 或自定义 `agent_profiles`），每 2 秒刷新 `/tmp/gemini_bridge/heartbeat.json`。
- **点对点智能体消息总线 (`gemini-bridge bus`)**：位于 `/tmp/gemini_bridge/bus` 的原子消息邮箱，使驻留在 IDE/GUI 中的活跃会话（如 `agy`、Gemini 桌面任务）与 CLI 智能体（如 `codex`、`claude`）能够异步投递或同步等待（`--wait`）彼此的任务与回执。
- **标准 Stdio MCP 服务端 (`gemini-bridge mcp`)**：同时兼容按行分隔 JSON-RPC 与 `Content-Length` 帧头协议，向接入的智能体原生暴露 `agent_list`、`agent_run`、`agent_poll`、`bus_send`、`bus_recv`、`bus_reply` 及网络桥接工具。

## 目录结构

```text
cmd/gemini-bridge/       命令行入口与各子命令（daemon, agent, bus, mcp, ssh, git, http, gh）
internal/agents/         本机智能体自动发现、无头 CLI 适配器、异步任务池、递归深度熔断
internal/bus/            跨智能体原子消息总线（inbox / claimed / replies / done）
internal/mcp/            零依赖标准 stdio MCP 服务端
internal/protocol/       队列协议结构、原子 JSON 读写、敏感输出脱敏
internal/config/         配置加载与域名/路径/智能体白名单校验
internal/client/         请求提交与自适应退避轮询
internal/handlers/       动作路由及 ssh / git / http / gh / agent / bus 处理器
internal/daemon/         工作协程池、队列扫描与心跳维护
scripts/                 启停脚本与 macOS LaunchAgent 模板
```

## 编译与启动

需要 Go 1.24 或更高版本，仅使用 Go 标准库。

```bash
# 编译并安装共享二进制到 /tmp/gemini_bridge/bin/gemini-bridge
make install

# 运行全部单元测试与竞态检查
make test
```

启动或热更新宿主机守护进程：

```bash
# 注册为 macOS LaunchAgent（登录自启、退出自动拉起）
./scripts/bridge_ctl.sh install-launchd

# 或在当前终端会话中重启并检查状态
./scripts/bridge_ctl.sh restart
./scripts/bridge_ctl.sh status
```

## 多智能体双向互调（`gemini` / `agy` / `codex` / `claude`）

### 1. 直接跨智能体调用无头 CLI（`agent`）

自动扫描本机安装的智能体 CLI（含 Homebrew、`~/.local/bin`、NVM/fnm、Bun、Antigravity 目录）并在宿主机代为执行：

```bash
BIN=/tmp/gemini_bridge/bin/gemini-bridge

# 查看本机已发现的智能体、版本及总线待处理队列
$BIN agent list

# 从 Gemini 或 agy 任务直接调用 Codex 执行只读代码审查（默认 read-only 模式）
$BIN agent run --agent codex --cwd /tmp/repo \
  --prompt "检查 internal/daemon/daemon.go 是否存在并发竞态并给出结论。"

# 显式授权目标智能体修改工作区文件
$BIN agent run --agent codex --mode workspace-write --cwd /tmp/repo \
  --prompt "为 ValidateGitURL 补充表驱动单元测试。"

# 长耗时任务异步执行与轮询（避免触发调用方单次命令超时）
JOB=$($BIN agent run --agent codex --cwd /tmp/repo --async --prompt "重构解析模块并运行全部测试。")
$BIN agent poll --id "$JOB" --wait 30
```

每次派生子智能体时都会自动递增环境变量 `GEMINI_BRIDGE_AGENT_DEPTH`，达到 `max_agent_depth`（默认 `2`）时立即拒绝执行，防止 `A -> B -> A` 递归死循环。

### 2. 面向活跃 IDE/GUI 会话的点对点总线（`bus`）

`agy`（Antigravity）或桌面端活跃会话属于窗口化宿主而非无头 REPL，可通过共享总线与 `codex`、`claude` 或其他会话双向派单与回传结果（总线直接读写 `/tmp/gemini_bridge/bus`，无需提权）：

```bash
# Codex 向活跃的 agy 会话投递任务（可加 --wait --wait-sec 120 同步等待回执）
MSG_ID=$($BIN bus send --from codex --to agy --cwd /tmp/repo --prompt "请核验当前分支的界面渲染变更")

# 活跃的 agy 会话原子认领自己收件箱中的待办任务
$BIN bus recv --agent agy --claim

# agy 完成处理后写回结果，等待端立即收到输出
$BIN bus reply --id "$MSG_ID" --from agy --output "已核验通过，组件状态正常。"
```

### 3. 一键接入 MCP（`mcp`）

将 `/tmp/gemini_bridge/bin/gemini-bridge mcp` 注册为 MCP Server 后，Codex、Antigravity (`agy`)、Gemini CLI 与 Claude Code 均可直接通过原生工具互调与访问网络：

```bash
# 在 OpenAI Codex CLI 中一行注册
codex mcp add gemini-bridge -- /tmp/gemini_bridge/bin/gemini-bridge mcp --agent codex
```

在 Antigravity (`agy`)、Gemini CLI 或 Claude Code 的 `mcpServers` 配置中加入：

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

## 网络桥接示例（`ssh` / `git` / `http` / `gh`）

```bash
BIN=/tmp/gemini_bridge/bin/gemini-bridge

# 检查守护进程在线状态（不依赖 ps）
$BIN status

# SSH 探活、远端执行与文件上传
$BIN ssh probe --host my-server
$BIN ssh exec --host my-server --cwd /srv/app --cmd "uname -a && uptime"
$BIN ssh upload --host my-server --local /tmp/archive.tar.gz --remote /tmp/archive.tar.gz

# Git 克隆、拉取与远端分支查询
$BIN git clone --url https://github.com/org/repo.git --dest /tmp/repo --depth 1
$BIN git pull --repo-dir /tmp/repo
$BIN git ls-remote --url https://github.com/org/repo.git --heads

# HTTP(S) 请求（支持 GET 本地磁盘缓存与文件下载）
$BIN http --url https://api.github.com/repos/leanprover/lean4 --ttl 300
$BIN http --url https://raw.githubusercontent.com/org/repo/main/README.md --out /tmp/README.md

# GitHub CLI
$BIN gh -- pr list --repo org/repo --limit 5
```

## 配置项

将 `config.example.json` 复制至 `~/.config/gemini-bridge/config.json` 并执行 `./scripts/bridge_ctl.sh restart`，即可调整白名单或在 `agent_profiles` 中接入任意自定义本地智能体 CLI：

| 字段 | 默认值 | 说明 |
| --- | --- | --- |
| `queue_dir` | `/tmp/gemini_bridge` | 主 IPC 队列与消息总线根目录 |
| `workers` | `6` | 守护进程并发协程数 |
| `allowed_agents` | `codex`, `gemini`, `claude`, `agy` | 允许通过 `agent run` 调用的智能体白名单 |
| `max_agent_depth` | `2` | 跨智能体嵌套调用的最大深度上限 |
| `agent_profiles` | `{}` | 自定义 CLI 智能体适配参数（`binary`、`args`、`write_args`、`model_flag`、`cwd_flag`、`prompt_mode`、`env`） |
| `allowed_http_hosts` | GitHub、arXiv、PyPI、Go Proxy | `http` 允许访问的主机名或 `*.domain` 通配符 |
| `allowed_git_hosts` | GitHub、GitLab、Bitbucket、Codeberg、Gitee、Hugging Face | 允许访问的 Git 远端主机 |
| `allowed_base_dirs` | `~`、`/tmp`、`/private/tmp`、`/Volumes` | 智能体工作目录 `cwd`、文件读写与 `git clone` 允许的本地路径前缀 |

## 安全边界

- **无任意本地 Shell 接口**：所有外部二进制均以参数数组调用 `exec.CommandContext`，不经过 `sh -c` 拼接。
- **默认只读与递归熔断**：`agent run` 默认以只读（`read-only` / `plan`）模式启动目标智能体，仅在显式传入 `--mode workspace-write` 时放开写权限；工作目录受 `allowed_base_dirs` 限制，嵌套深度受 `max_agent_depth` 硬性限制。
- **强制非交互执行**：SSH (`BatchMode=yes`)、Git (`GIT_TERMINAL_PROMPT=0`)、`gh` (`GH_PROMPT_DISABLED=1`) 与无头智能体均禁用交互终端提示。
- **输出自动脱敏**：写回结果前自动遮盖 Bearer/Basic 头、GitHub Token、URL 密码、私钥块及 `token=` / `api_key=` 字段。

## 许可证

[MIT](./LICENSE)
