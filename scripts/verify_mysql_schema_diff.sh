#!/usr/bin/env bash
# verify_mysql_schema_diff.sh — R1 零漂移校验（MySQL 默认引擎）。
#
# 做法：在基线提交（默认 main）的临时 worktree 里用同一条迁移链路
# （AutoMigrateDB(force=true) + InitModelData()）建一个全新库，导出
# information_schema.COLUMNS / STATISTICS / TABLES 与归一化后的 SHOW CREATE TABLE；
# 再对当前工作区（含未提交改动）做同样的事，两份 JSON 必须零差异。
#
# 用法：
#   MYSQL_HOST=127.0.0.1 MYSQL_PORT=3306 MYSQL_USER=root MYSQL_PASSWORD=secret \
#     scripts/verify_mysql_schema_diff.sh [base-ref]
#
# 不传 base-ref 时取 HEAD 与 main 的 merge-base（只对比本分支引入的变化）；
# 也可传 refs/heads/main 等显式基线（注意仓库里有 main/ 目录，勿直接写裸 main）。
#
# 环境变量：
#   BASE_REF（参数优先）  MYSQL_HOST/MYSQL_PORT/MYSQL_USER/MYSQL_PASSWORD
#   MYSQL_ROOT_PASSWORD（MYSQL_PASSWORD 为空时回退）
#   DB_PREFIX（临时库名前缀，默认 anqicms_r1）
#   GOTOOLCHAIN（默认 local，避免临时 worktree 触发工具链下载）
set -euo pipefail

repo_root="$(git rev-parse --show-toplevel)"
cd "$repo_root"

base_ref="${1:-${BASE_REF:-}}"
if [ -z "$base_ref" ]; then
  # 默认取当前 HEAD 与 main 的 merge-base：只对比「本分支引入」的结构变化。
  # （直接用名字 main 会与仓库里的 main/ 目录产生 ref/path 歧义，故优先全名 refs/heads/main。）
  main_ref=""
  for cand in refs/heads/main refs/remotes/origin/main; do
    if git rev-parse --verify --quiet "$cand^{commit}" >/dev/null; then
      main_ref="$cand"
      break
    fi
  done
  if [ -z "$main_ref" ]; then
    echo "verify_mysql_schema_diff: 找不到 main 分支，请显式传入基线 ref" >&2
    exit 2
  fi
  base_ref="$(git merge-base HEAD "$main_ref")"
fi
if ! git rev-parse --verify --quiet "$base_ref^{commit}" >/dev/null; then
  echo "verify_mysql_schema_diff: 基线 ref '$base_ref' 不存在" >&2
  exit 2
fi

MYSQL_HOST="${MYSQL_HOST:-127.0.0.1}"
MYSQL_PORT="${MYSQL_PORT:-3306}"
MYSQL_USER="${MYSQL_USER:-root}"
MYSQL_PASSWORD="${MYSQL_PASSWORD:-${MYSQL_ROOT_PASSWORD:-}}"
DB_PREFIX="${DB_PREFIX:-anqicms_r1}"
export GOTOOLCHAIN="${GOTOOLCHAIN:-local}"

tmp_dir="$(mktemp -d "${TMPDIR:-/tmp}/anqicms-r1diff.XXXXXX")"
base_wt="$tmp_dir/base"
created_system_root=""
created_system_base=""

cleanup() {
  git -C "$repo_root" worktree remove --force "$base_wt" >/dev/null 2>&1 || rm -rf "$base_wt"
  git -C "$repo_root" worktree prune >/dev/null 2>&1 || true
  rm -rf "$tmp_dir"
  if [ -n "$created_system_root" ]; then rm -rf "$repo_root/system"; fi
  if [ -n "$created_system_base" ]; then rm -rf "$base_wt/system"; fi
}
trap cleanup EXIT

# 仓库的 system/ 是 embed 占位目录（被 .gitignore 忽略），全新 checkout 里可能不存在；
# 临时建一个占位文件让 `go run ./cmd/schemadump` 能编译，脚本退出时若由本脚本创建则清理。
if [ ! -d "$repo_root/system" ]; then
  mkdir -p "$repo_root/system"
  echo "placeholder" > "$repo_root/system/placeholder.txt"
  created_system_root=1
fi

git -C "$repo_root" worktree add --detach --quiet "$base_wt" "$base_ref"
mkdir -p "$base_wt/cmd/schemadump"
cp "$repo_root/cmd/schemadump/main.go" "$base_wt/cmd/schemadump/main.go"
if [ ! -d "$base_wt/system" ]; then
  mkdir -p "$base_wt/system"
  echo "placeholder" > "$base_wt/system/placeholder.txt"
  created_system_base=1
fi

run_dump() {
  local dir="$1" db="$2" out="$3" label="$4"
  echo "==> [$label] 迁移并导出结构（库 ${db}）" >&2
  (
    cd "$dir"
    go run ./cmd/schemadump \
      -fresh \
      -host "$MYSQL_HOST" \
      -port "$MYSQL_PORT" \
      -user "$MYSQL_USER" \
      -password "$MYSQL_PASSWORD" \
      -database "$db" \
      -out "$out"
  )
}

run_dump "$base_wt" "${DB_PREFIX}_base" "$tmp_dir/base.json" "base:$base_ref"
run_dump "$repo_root" "${DB_PREFIX}_head" "$tmp_dir/head.json" "head:working-tree"

if cmp -s "$tmp_dir/base.json" "$tmp_dir/head.json"; then
  echo "✔ R1 零漂移：MySQL 结构快照与基线 ${base_ref} 完全一致"
  exit 0
fi

echo "✘ R1 漂移：当前工作区的 MySQL 结构快照与基线 $base_ref 不一致：" >&2
diff -u "$tmp_dir/base.json" "$tmp_dir/head.json" >&2 || true
echo "提示：如在 CI 中运行，可直接查看上面 diff 定位新增/变更的列、索引或表选项。" >&2
exit 1
