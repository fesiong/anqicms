#!/usr/bin/env bash
# ci_dual_engine_smoke.sh — 双引擎真实链路冒烟（CI 矩阵用，可本地重复跑）。
#
# 流程（在临时数据库上从零开始，不依赖已有 config.json）：
#   1. 构建 ./main 并用空配置启动（未安装状态）
#   2. POST /install 建站（driver=mysql 或 postgres，由 ENGINE 决定）
#   3. 重启服务并等待 /__startup 就绪
#   4. apilive -mode all -ns "" -expose "*" -open（全端点 + 全意图，并持久化 MCP 配置）
#   5. 重启服务加载 MCP 配置，apilive -wire 做真实 JSON-RPC 冒烟
#
# 环境变量：
#   ENGINE=mysql|postgres（默认 mysql）
#   MYSQL_HOST/MYSQL_PORT/MYSQL_USER/MYSQL_PASSWORD 或 PG_HOST/PG_PORT/PG_USER/PG_PASSWORD
#   SMOKE_PORT（默认 18099）  SMOKE_DB_PREFIX（默认 anqicms_ci）
#   SMOKE_ADMIN_USER / SMOKE_ADMIN_PASS   PG_SSLMODE（默认 disable）
#
# 注意：脚本会临时在仓库根目录生成 config.json / data/installed.lock / 可执行文件，
# 退出时恢复原状（原本存在的 config.json 会备份还原）。
set -euo pipefail

repo_root="$(git rev-parse --show-toplevel)"
cd "$repo_root"

engine="${ENGINE:-mysql}"
case "$engine" in
  mysql)
    DB_HOST="${DB_HOST:-${MYSQL_HOST:-127.0.0.1}}"
    DB_PORT="${DB_PORT:-${MYSQL_PORT:-3306}}"
    DB_USER="${DB_USER:-${MYSQL_USER:-root}}"
    DB_PASSWORD="${DB_PASSWORD:-${MYSQL_PASSWORD:-${MYSQL_ROOT_PASSWORD:-}}}"
    SSL_MODE=""
    ;;
  postgres)
    DB_HOST="${DB_HOST:-${PG_HOST:-127.0.0.1}}"
    DB_PORT="${DB_PORT:-${PG_PORT:-5432}}"
    DB_USER="${DB_USER:-${PG_USER:-postgres}}"
    DB_PASSWORD="${DB_PASSWORD:-${PG_PASSWORD:-}}"
    SSL_MODE="${PG_SSLMODE:-disable}"
    ;;
  *)
    echo "ci_dual_engine_smoke: ENGINE 必须是 mysql 或 postgres（当前：${engine}）" >&2
    exit 2
    ;;
esac

PORT="${SMOKE_PORT:-18099}"
# CI 矩阵按 phase 拆成 four jobs（mysql/postgres × all/wire）。wire 也需要先跑
# 一次 -open 把 MCP 配置写进库，才能对真实端点发 JSON-RPC。
PHASE="${SMOKE_PHASE:-both}"
case "$PHASE" in
  all|wire|both) ;;
  *) echo "ci_dual_engine_smoke: SMOKE_PHASE 必须是 all / wire / both（当前：${PHASE}）" >&2; exit 2 ;;
esac
ADMIN_USER="${SMOKE_ADMIN_USER:-admin}"
# 一次性临时管理员口令：默认运行时随机生成，不把固定密码提交进仓库。
ADMIN_PASS="${SMOKE_ADMIN_PASS:-$(openssl rand -hex 12)}"
DB_PREFIX="${SMOKE_DB_PREFIX:-anqicms_ci}"
DB_NAME="${DB_PREFIX}_${engine}_$(date +%s)_$$"
GOTOOLCHAIN="${GOTOOLCHAIN:-local}"
export GOTOOLCHAIN

# 服务端只从 config.json 读连接配置（安装页会写好 driver/sslmode），
# 避免外层 CI 注入的 MYSQL_*/PG_* 在首次启动（未安装态）被 main.applyEnvDBConfig 抢先接管。
unset MYSQL_HOST MYSQL_PORT MYSQL_USER MYSQL_PASSWORD MYSQL_ROOT_PASSWORD MYSQL_DATABASE
unset DATABASE_DRIVER DATABASE_URL PG_HOST PG_PORT PG_USER PG_PASSWORD PG_DATABASE

tmp_dir="$(mktemp -d "${TMPDIR:-/tmp}/anqicms-ci-smoke.XXXXXX")"
log="$tmp_dir/server.log"
server_bin="$repo_root/anqicms_ci_smoke_$$"
server_pid=""
had_config=0
had_lock=0
created_system=0

if [ -f "$repo_root/config.json" ]; then
  had_config=1
  cp "$repo_root/config.json" "$tmp_dir/config.json.bak"
fi
if [ -f "$repo_root/data/installed.lock" ]; then
  had_lock=1
  cp "$repo_root/data/installed.lock" "$tmp_dir/installed.lock.bak"
fi

stop_server() {
  if [ -n "$server_pid" ]; then
    kill "$server_pid" >/dev/null 2>&1 || true
    wait "$server_pid" >/dev/null 2>&1 || true
    server_pid=""
  fi
}

cleanup() {
  stop_server
  rm -f "$server_bin"
  if [ "$created_system" = "1" ]; then
    rm -f "$repo_root/system/placeholder.txt"
    rmdir "$repo_root/system" >/dev/null 2>&1 || true
  fi
  if [ "$had_config" = "1" ] && [ -f "$tmp_dir/config.json.bak" ]; then
    cp "$tmp_dir/config.json.bak" "$repo_root/config.json"
  else
    rm -f "$repo_root/config.json"
  fi
  if [ "$had_lock" = "1" ] && [ -f "$tmp_dir/installed.lock.bak" ]; then
    cp "$tmp_dir/installed.lock.bak" "$repo_root/data/installed.lock"
  else
    rm -f "$repo_root/data/installed.lock"
  fi
  rm -rf "$tmp_dir"
}
trap cleanup EXIT

wait_http() {
  local url="$1" label="$2" tries="${3:-240}"
  local i
  for i in $(seq 1 "$tries"); do
    if ! kill -0 "$server_pid" >/dev/null 2>&1; then
      echo "ci_dual_engine_smoke: 服务进程提前退出（等待 ${label}）" >&2
      tail -80 "$log" >&2 || true
      exit 1
    fi
    if curl -fsS -o /dev/null --max-time 2 "$url" 2>/dev/null; then
      return 0
    fi
    sleep 0.5
  done
  echo "ci_dual_engine_smoke: 等待 $label 超时（${url}）" >&2
  tail -80 "$log" >&2 || true
  exit 1
}

start_server() {
  stop_server
  "$server_bin" -port "$PORT" >>"$log" 2>&1 &
  server_pid=$!
}

# icon.go 的 //go:embed system 要求目录内有至少一个文件；全新 checkout 里
# system/ 被 .gitignore 排除，不补占位文件会直接编译失败。
if [ ! -f "$repo_root/system/placeholder.txt" ]; then
  mkdir -p "$repo_root/system"
  echo "placeholder" > "$repo_root/system/placeholder.txt"
  created_system=1
fi

port_busy="$( (command -v lsof >/dev/null 2>&1 && lsof -ti "tcp:$PORT" -sTCP:LISTEN) || true)"
if [ -n "$port_busy" ]; then
  echo "ci_dual_engine_smoke: 端口 $PORT 已被占用（pid ${port_busy}），请用 SMOKE_PORT 换一个端口" >&2
  exit 2
fi

echo "==> [$engine] 构建主程序"
go build -o "$server_bin" ./main

echo "==> [$engine] 启动未安装态服务（端口 ${PORT}）"
start_server
wait_http "http://127.0.0.1:$PORT/install" "/install"

echo "==> [$engine] POST /install 安装站点（库 ${DB_NAME}）"
install_args=(
  --data-urlencode "database=$DB_NAME"
  --data-urlencode "user=$DB_USER"
  --data-urlencode "password=$DB_PASSWORD"
  --data-urlencode "host=$DB_HOST"
  --data-urlencode "port=$DB_PORT"
  --data-urlencode "driver=$engine"
  --data-urlencode "admin_user=$ADMIN_USER"
  --data-urlencode "admin_password=$ADMIN_PASS"
  --data-urlencode "base_url=http://127.0.0.1:$PORT"
)
if [ -n "$SSL_MODE" ]; then
  install_args+=(--data-urlencode "sslmode=$SSL_MODE")
fi
install_resp="$(curl -sS --max-time 240 -X POST "http://127.0.0.1:$PORT/install" "${install_args[@]}")"
echo "$install_resp"
if ! printf '%s' "$install_resp" | grep -q '"code":0'; then
  echo "ci_dual_engine_smoke: /install 失败" >&2
  tail -80 "$log" >&2 || true
  exit 1
fi

echo "==> [$engine] 重启服务并等待就绪"
sleep 1
start_server
wait_http "http://127.0.0.1:$PORT/__startup" "/__startup ready"

echo "==> [$engine] apilive -mode all（全端点 + 全意图，持久化 MCP 配置供 -wire 使用）"
set +e
go run ./cmd/apilive -mode all -ns "" -expose "*" -open >"$tmp_dir/apilive-all.log" 2>&1
all_rc=$?
set -e
tail -40 "$tmp_dir/apilive-all.log"
if [ "$all_rc" -ne 0 ]; then
  echo "ci_dual_engine_smoke: apilive -mode all 退出码 $all_rc" >&2
  cat "$tmp_dir/apilive-all.log" >&2
  exit 1
fi
if grep -q '✘' "$tmp_dir/apilive-all.log"; then
  echo "ci_dual_engine_smoke: apilive -mode all 输出包含失败标记 ✘" >&2
  grep -n '✘' "$tmp_dir/apilive-all.log" >&2 || true
  exit 1
fi

if [ "$PHASE" != "all" ]; then
  echo "==> [$engine] 重启服务加载 MCP 配置并运行 apilive -wire"
  sleep 1
  start_server
  wait_http "http://127.0.0.1:$PORT/__startup" "/__startup ready (MCP)"
  set +e
  go run ./cmd/apilive -wire >"$tmp_dir/apilive-wire.log" 2>&1
  wire_rc=$?
  set -e
  tail -30 "$tmp_dir/apilive-wire.log"
  if [ "$wire_rc" -ne 0 ] || ! grep -q '✔ 线上 MCP 协议层冒烟测试完成' "$tmp_dir/apilive-wire.log" || grep -q '✘' "$tmp_dir/apilive-wire.log"; then
    echo "ci_dual_engine_smoke: apilive -wire 失败（退出码 ${wire_rc}）" >&2
    cat "$tmp_dir/apilive-wire.log" >&2
    exit 1
  fi
fi

# 关闭闸门：数据库名写入摘要，便于 CI 日志定位一次性库。
echo "✔ [$engine] 双引擎冒烟通过（phase=${PHASE}，一次性库 ${DB_NAME}）"
