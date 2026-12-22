#!/usr/bin/env bash
# R-10 / §5 性能基线：同一份 seed、同一组关键查询，对比 PostgreSQL 与 MySQL 8
# 的 p50 延迟，默认阈值 1.20（劣化超过 20% 即失败），并输出 EXPLAIN 计划 JSON。
#
# 用法：
#   PERFBENCH_MYSQL_PASSWORD=... PERFBENCH_PG_PASSWORD=... \
#     scripts/verify_perf_baseline.sh
#
# 环境变量（与 cmd/perfbench 一致，另加）：
#   PERF_SEED_ROWS / PERF_ITERATIONS / PERF_THRESHOLD / PERF_ENFORCE
#   PERF_REPORT    报告输出路径（默认 mktemp，脚本结束打印路径）
#
# 两个一次性库由 InitDB 自动创建，跑完由 perfbench 的 PERFBENCH_CLEANUP 删除。
set -euo pipefail

cd "$(dirname "$0")/.."

export GOTOOLCHAIN="${GOTOOLCHAIN:-local}"
export PERFBENCH_MYSQL_HOST="${PERFBENCH_MYSQL_HOST:-127.0.0.1}"
export PERFBENCH_MYSQL_PORT="${PERFBENCH_MYSQL_PORT:-3306}"
export PERFBENCH_MYSQL_USER="${PERFBENCH_MYSQL_USER:-root}"
export PERFBENCH_PG_HOST="${PERFBENCH_PG_HOST:-127.0.0.1}"
export PERFBENCH_PG_PORT="${PERFBENCH_PG_PORT:-5432}"
export PERFBENCH_PG_USER="${PERFBENCH_PG_USER:-anqicms}"
export PERFBENCH_PG_SSLMODE="${PERFBENCH_PG_SSLMODE:-disable}"

stamp="$(date +%s)_$$"
mysql_db="anqicms_perf_mysql_${stamp}"
pg_db="anqicms_perf_pg_${stamp}"
export PERFBENCH_MYSQL_DATABASE="$mysql_db"
export PERFBENCH_PG_DATABASE="$pg_db"
export PERFBENCH_SEED_ROWS="${PERF_SEED_ROWS:-5000}"
export PERFBENCH_ITERATIONS="${PERF_ITERATIONS:-30}"
export PERFBENCH_THRESHOLD="${PERF_THRESHOLD:-1.20}"
export PERFBENCH_ENFORCE="${PERF_ENFORCE:-1}"
export PERFBENCH_CLEANUP=1

report="${PERF_REPORT:-}"
if [ -z "$report" ]; then
  report="$(mktemp -t anqicms-perf-baseline.XXXXXX.json)"
fi
export PERFBENCH_OUT="$report"

echo "==> 性能基线：MySQL ${PERFBENCH_MYSQL_HOST}:${PERFBENCH_MYSQL_PORT}/${mysql_db}" >&2
echo "              PostgreSQL ${PERFBENCH_PG_HOST}:${PERFBENCH_PG_PORT}/${pg_db}" >&2
echo "    seed=${PERFBENCH_SEED_ROWS} iterations=${PERFBENCH_ITERATIONS} threshold=${PERFBENCH_THRESHOLD}" >&2

# icon.go 的 //go:embed system 要求目录非空；全新 checkout 里由 .gitignore 排除。
created_placeholder=0
if [ ! -d system ]; then
  mkdir -p system
  echo ok > system/placeholder.txt
  created_placeholder=1
fi
cleanup_placeholder() {
  if [ "$created_placeholder" = "1" ]; then
    rm -f system/placeholder.txt
    rmdir system 2>/dev/null || true
  fi
}
trap cleanup_placeholder EXIT

set +e
go run ./cmd/perfbench
rc=$?
set -e

echo "==> 报告：$report" >&2
if [ -s "$report" ]; then
  echo "    查询数：$(grep -c '"name"' "$report" || true)" >&2
  echo "    EXPLAIN 计划已写入 JSON（plan 字段）" >&2
fi
if [ "$rc" -ne 0 ]; then
  echo "verify_perf_baseline: 性能基线未通过（退出码 ${rc}）" >&2
  exit "$rc"
fi
if [ "$PERFBENCH_ENFORCE" = "0" ]; then
  echo "⚠ 报告模式（PERF_ENFORCE=0）：已生成基线，但未强制 ${PERFBENCH_THRESHOLD}x 阈值；查看报告中的 regressions" >&2
else
  echo "✔ R-10 性能基线通过：PG 关键查询（扣除往返开销）未劣化超过 ${PERFBENCH_THRESHOLD}x" >&2
fi
