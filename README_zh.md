# gemini-net-bridge

[English](./README.md) | 简体中文

`gemini-net-bridge` 是一个零外部依赖的轻量 Go 守护进程与命令行工具，通过 `/tmp` 下的原子文件队列，为 macOS 上运行在沙盒中的本地 AI 任务提供受控的 SSH、Git、HTTP(S) 与 GitHub CLI (`gh`) 网络能力。

## 设计背景

macOS 上的沙盒化 AI 任务默认无法直接发起外部网络连接，也无法通过 `/bin/ps` 检查宿主机进程，但默认允许读写 `/tmp` 目录。

`gemini-net-bridge` 编译为单个静态二进制 `gemini-bridge`，同时承担两端角色：

- **宿主机端 (`gemini-bridge daemon`)**：在无沙盒的用户会话中后台运行（支持 `launchd` 登录自启），监听 `/tmp/gemini_bridge/inbox` 请求队列，在白名单约束下并发执行任务，并定时更新 `/tmp/gemini_bridge/heartbeat.json`。
- **沙盒客户端 (`gemini-bridge status|ssh|git|http|gh|raw`)**：部署在 `/tmp/gemini_bridge/bin/gemini-bridge`，任何沙盒任务无需申请网络提权即可提交请求并轮询 `/tmp/gemini_bridge/outbox` 获取结果。

## 工作流

1. 客户端先将请求写入同目录隐藏临时文件，`fsync` 后通过 `rename` 原子落盘至 `<queue>/inbox/<id>.json`。
2. 守护进程扫描到新文件后，先 `rename` 到 `<queue>/processing/<id>.json` 再投递给协程池，避免重复拾取与读半包文件。
3. 执行完成后，结果原子写入 `<queue>/outbox/<id>.result.json`，原请求归档至 `<queue>/processed/`。
4. 守护进程每 2 秒刷新一次 `<queue>/heartbeat.json`，客户端直接通过心跳时间戳判断在线状态，不依赖 `ps`。

## 目录结构

```text
cmd/gemini-bridge/       命令行入口与各子命令参数解析
internal/protocol/       队列协议结构、原子 JSON 读写、敏感输出脱敏
internal/config/         配置加载与域名/本地路径白名单校验
internal/client/         请求提交与自适应退避轮询
internal/handlers/       动作路由及 ssh / git / http / gh 处理器
internal/daemon/         工作协程池、队列扫描与心跳维护
scripts/                 启停脚本与 macOS LaunchAgent 模板
```

## 编译与启动

需要 Go 1.24 或更高版本，仅依赖 Go 标准库。

```bash
# 编译并安装客户端二进制到 /tmp/gemini_bridge/bin/gemini-bridge
make install

# 运行单元测试与竞态检查
make test
```

在宿主机终端启动守护进程：

```bash
# 方式一：注册为 macOS LaunchAgent（登录自启、退出自动拉起）
./scripts/bridge_ctl.sh install-launchd

# 方式二：仅在当前会话后台运行
./scripts/bridge_ctl.sh start

# 查看状态
./scripts/bridge_ctl.sh status
```

## 命令行示例

在沙盒任务或普通终端中均可直接调用：

```bash
BIN=/tmp/gemini_bridge/bin/gemini-bridge

# 检查守护进程状态
$BIN status

# SSH 连通性探测、远端执行与文件上传
$BIN ssh probe --host my-server
$BIN ssh exec --host my-server --cwd /srv/app --cmd "uname -a && uptime"
$BIN ssh exec --host my-server --stdin-file /tmp/job.sh --cmd "bash -s"
$BIN ssh upload --host my-server --local /tmp/archive.tar.gz --remote /tmp/archive.tar.gz

# Git 操作（非交互模式）
$BIN git clone --url https://github.com/org/repo.git --dest /tmp/repo --depth 1
$BIN git pull --repo-dir /tmp/repo
$BIN git fetch --repo-dir /tmp/repo --all --prune
$BIN git status --repo-dir /tmp/repo
$BIN git ls-remote --url https://github.com/org/repo.git --heads

# HTTP(S) 请求（支持 GET 本地磁盘缓存与文件下载）
$BIN http --url https://api.github.com/repos/leanprover/lean4 --ttl 300
$BIN http --url https://raw.githubusercontent.com/org/repo/main/README.md --out /tmp/README.md

# GitHub CLI
$BIN gh -- pr list --repo org/repo --limit 5

# 原始动作调用
$BIN raw --action ping
```

任意子命令附加 `--json` 可输出完整结构化响应（`status`、`exit_code`、`stdout`、`stderr`、`data`、`cached`、`elapsed_sec`）。

## 配置说明

守护进程默认按 `--config`、`$GEMINI_BRIDGE_CONFIG`、`~/.config/gemini-bridge/config.json` 的顺序查找配置文件；未提供配置文件时使用内置默认值。

```bash
mkdir -p ~/.config/gemini-bridge
cp config.example.json ~/.config/gemini-bridge/config.json
./scripts/bridge_ctl.sh restart
```

主要字段：

| 字段 | 默认值 | 说明 |
| --- | --- | --- |
| `queue_dir` | `/tmp/gemini_bridge` | 主 IPC 队列目录 |
| `extra_queues` | `[]` | 额外同时监听的队列目录列表 |
| `workers` | `6` | 并发执行协程数 |
| `allowed_http_hosts` | GitHub、arXiv、PyPI、Go Proxy | `http` 允许访问的主机名或 `*.domain` 通配符（含重定向目标校验） |
| `allow_http_wildcard` | `false` | 设为 `true` 时不限制 HTTP(S) 目标域名 |
| `allowed_git_hosts` | GitHub、GitLab、Bitbucket、Codeberg、Gitee、Hugging Face | 允许访问的 Git 远端主机 |
| `allow_any_ssh_host` | `true` | 允许任意合法 SSH 主机别名（设为 `false` 时仅放行 `allowed_ssh_hosts`） |
| `allowed_base_dirs` | `~`、`/tmp`、`/private/tmp`、`/Volumes` | 允许读写本地文件与 `git clone` 落盘的根目录前缀 |

## 安全边界

- **无任意本地 Shell 接口**：仅响应固定动作表（`ping`、`ssh_*`、`git_*`、`http_request`、`gh_cli`），所有外部工具均通过参数数组直接调用 `exec.CommandContext`，不经过本地 `sh -c` 拼接。
- **强制非交互执行**：SSH 默认携带 `BatchMode=yes` 与连接超时；Git 注入 `GIT_TERMINAL_PROMPT=0`；`gh` 禁用交互提示且仅允许 `gh auth status` 只读状态检查，避免后台进程挂起或导出凭证。
- **域名与路径约束**：HTTP 请求（包括每次 3xx 重定向跳转）、Git 远端地址与本地落地路径均在执行前校验白名单。
- **输出自动脱敏**：写回 `outbox/` 前自动遮盖 Bearer/Basic 头、GitHub Token、URL 内嵌密码、私钥块及常见 `token=` / `api_key=` 字段。

## 许可证

[MIT](./LICENSE)
