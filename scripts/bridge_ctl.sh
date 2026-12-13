#!/usr/bin/env bash
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
BIN_LOCAL="$ROOT_DIR/bin/gemini-bridge"
QUEUE_DIR="${GEMINI_BRIDGE_QUEUE:-/tmp/gemini_bridge}"
SHARED_BIN="$QUEUE_DIR/bin/gemini-bridge"
PID_FILE="$QUEUE_DIR/daemon.pid"
LOG_FILE="$QUEUE_DIR/daemon.log"
PLIST_DEST="$HOME/Library/LaunchAgents/com.local.gemini-bridge.plist"
PLIST_TMPL="$ROOT_DIR/scripts/com.local.gemini-bridge.plist.tmpl"

build_bin() {
  mkdir -p "$ROOT_DIR/bin" "$QUEUE_DIR/bin"
  (cd "$ROOT_DIR" && go build -trimpath -ldflags="-s -w" -o "$BIN_LOCAL" ./cmd/gemini-bridge)
  rm -f "$SHARED_BIN"
  cp "$BIN_LOCAL" "$SHARED_BIN"
  chmod +x "$BIN_LOCAL" "$SHARED_BIN"
  echo "built: $SHARED_BIN"
}

start_daemon() {
  [[ -x "$SHARED_BIN" ]] || build_bin
  mkdir -p "$QUEUE_DIR"
  if [[ -f "$PID_FILE" ]] && kill -0 "$(cat "$PID_FILE")" 2>/dev/null; then
    echo "daemon already running (pid=$(cat "$PID_FILE"))"
    return 0
  fi
  nohup "$SHARED_BIN" daemon --queue "$QUEUE_DIR" >> "$LOG_FILE" 2>&1 &
  echo $! > "$PID_FILE"
  sleep 0.3
  "$SHARED_BIN" status --queue "$QUEUE_DIR"
}

stop_daemon() {
  if [[ -f "$PID_FILE" ]]; then
    local pid
    pid="$(cat "$PID_FILE")"
    if kill -0 "$pid" 2>/dev/null; then
      kill "$pid"
      echo "stopped pid=$pid"
    fi
    rm -f "$PID_FILE"
  else
    echo "no pid file at $PID_FILE"
  fi
}

show_status() {
  if [[ -x "$SHARED_BIN" ]]; then
    "$SHARED_BIN" status --queue "$QUEUE_DIR"
  elif [[ -x "$BIN_LOCAL" ]]; then
    "$BIN_LOCAL" status --queue "$QUEUE_DIR"
  else
    echo "binary not found; run: $0 build" >&2
    exit 1
  fi
}

install_launchd() {
  build_bin
  mkdir -p "$HOME/Library/LaunchAgents" "$QUEUE_DIR"
  sed \
    -e "s|__BIN_PATH__|$SHARED_BIN|g" \
    -e "s|__QUEUE_DIR__|$QUEUE_DIR|g" \
    -e "s|__HOME__|$HOME|g" \
    "$PLIST_TMPL" > "$PLIST_DEST"
  launchctl unload "$PLIST_DEST" 2>/dev/null || true
  launchctl load -w "$PLIST_DEST"
  sleep 0.4
  "$SHARED_BIN" status --queue "$QUEUE_DIR"
}

uninstall_launchd() {
  if [[ -f "$PLIST_DEST" ]]; then
    launchctl unload "$PLIST_DEST" 2>/dev/null || true
    rm -f "$PLIST_DEST"
    echo "unloaded $PLIST_DEST"
  fi
}

case "${1:-}" in
  build)             build_bin ;;
  start)             start_daemon ;;
  stop)              stop_daemon ;;
  restart)           stop_daemon; start_daemon ;;
  status)            show_status ;;
  install-launchd)   install_launchd ;;
  uninstall-launchd) uninstall_launchd ;;
  *)
    echo "usage: $0 {build|start|stop|restart|status|install-launchd|uninstall-launchd}" >&2
    exit 1
    ;;
esac
