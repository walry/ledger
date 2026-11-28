#!/usr/bin/env bash
# 本地开发一键启动脚本。
#
#   ./scripts/dev.sh            启动 Postgres + 后端 API（默认热重载）
#   ./scripts/dev.sh --web      额外启动前端 Vite 开发服务器
#   ./scripts/dev.sh --no-db    不启动 Postgres（使用外部数据库）
#   ./scripts/dev.sh --no-reload  关闭后端热重载，直接 go run
#
# 环境变量从仓库根目录的 .env 读取（已导出的同名变量优先，便于临时覆盖），
# 未设置 DATABASE_DSN 时按 POSTGRES_* 自动拼出本机 DSN。
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT_DIR"

WITH_WEB=0
WITH_DB=1
RELOAD=1
for arg in "$@"; do
  case "$arg" in
    --web) WITH_WEB=1 ;;
    --no-db) WITH_DB=0 ;;
    --no-reload) RELOAD=0 ;;
    -h|--help)
      cat <<'EOF'
用法: ./scripts/dev.sh [--web] [--no-db] [--no-reload]

  (无参数)    启动 Postgres + 后端 API（air 热重载）
  --web       同时启动前端 Vite 开发服务器（http://localhost:5173）
  --no-db     不启动 Postgres，使用 DATABASE_DSN 指定的外部数据库
  --no-reload 关闭后端热重载（直接 go run）
EOF
      exit 0 ;;
    *) echo "未知参数: $arg（可用 --web / --no-db / --no-reload / --help）" >&2; exit 2 ;;
  esac
done

log() { printf '\033[36m[dev]\033[0m %s\n' "$*"; }
die() { printf '\033[31m[dev]\033[0m %s\n' "$*" >&2; exit 1; }

# ---------- 加载 .env ----------
if [[ ! -f .env ]]; then
  cp .env.example .env
  log "未找到 .env，已从 .env.example 复制，请按需修改后重新执行。"
fi

while IFS= read -r line || [[ -n "$line" ]]; do
  line="${line%$'\r'}"
  [[ "$line" =~ ^[[:space:]]*(#|$) ]] && continue
  [[ "$line" != *=* ]] && continue
  key="${line%%=*}"
  value="${line#*=}"
  key="${key#"${key%%[![:space:]]*}"}"
  key="${key%"${key##*[![:space:]]}"}"
  [[ "$key" =~ ^[A-Za-z_][A-Za-z0-9_]*$ ]] || continue
  # 已显式设置的变量不覆盖；仅剥离成对的引号。
  if eval "[[ -z \"\${$key+x}\" ]]"; then
    value="${value%\"}"; value="${value#\"}"
    value="${value%\'}"; value="${value#\'}"
    export "$key=$value"
  fi
done < .env

# ---------- 本地开发默认值 ----------
export HTTP_ADDR="${HTTP_ADDR:-:8080}"
export AUTO_MIGRATE="${AUTO_MIGRATE:-true}"
export UPLOAD_DIR="${UPLOAD_DIR:-$ROOT_DIR/.dev/uploads}"

POSTGRES_USER="${POSTGRES_USER:-ledger}"
POSTGRES_PASSWORD="${POSTGRES_PASSWORD:-ledger}"
POSTGRES_DB="${POSTGRES_DB:-ledger}"
POSTGRES_PORT="${POSTGRES_PORT:-5432}"

if [[ -z "${DATABASE_DSN:-}" ]]; then
  export DATABASE_DSN="postgres://${POSTGRES_USER}:${POSTGRES_PASSWORD}@127.0.0.1:${POSTGRES_PORT}/${POSTGRES_DB}?sslmode=disable"
fi

API_PORT="${HTTP_ADDR##*:}"

# ---------- 启动数据库 ----------
if [[ "$WITH_DB" -eq 1 ]]; then
  command -v docker >/dev/null || die "需要 docker（或用 --no-db 连接外部数据库）。"
  log "启动 Postgres 容器…"
  docker compose up -d db >/dev/null
  log "等待数据库就绪（端口 ${POSTGRES_PORT}）…"
  for _ in $(seq 1 60); do
    if docker compose exec -T db pg_isready -U "$POSTGRES_USER" -d "$POSTGRES_DB" >/dev/null 2>&1; then
      break
    fi
    sleep 1
  done
  docker compose exec -T db pg_isready -U "$POSTGRES_USER" -d "$POSTGRES_DB" >/dev/null 2>&1 \
    || die "数据库 60s 内未就绪，请查看：docker compose logs db"
  log "数据库已就绪。"
fi

# ---------- 启动前端（可选，后台运行） ----------
WEB_PID=""
cleanup() {
  if [[ -n "$WEB_PID" ]] && kill -0 "$WEB_PID" 2>/dev/null; then
    log "停止前端开发服务器…"
    kill "$WEB_PID" 2>/dev/null || true
    wait "$WEB_PID" 2>/dev/null || true
  fi
}
trap cleanup EXIT INT TERM

if [[ "$WITH_WEB" -eq 1 ]]; then
  command -v npm >/dev/null || die "需要 npm 才能启动前端。"
  [[ -d frontend/node_modules ]] || (cd frontend && log "安装前端依赖…" && npm install)
  export VITE_PROXY_TARGET="${VITE_PROXY_TARGET:-http://127.0.0.1:${API_PORT}}"
  log "启动前端 Vite（http://localhost:5173，/api → ${VITE_PROXY_TARGET}）…"
  (cd frontend && npm run dev) &
  WEB_PID=$!
fi

# ---------- 后端（前台） ----------
log "后端监听 ${HTTP_ADDR}，健康检查 http://127.0.0.1:${API_PORT}/healthz"
log "数据库 DSN: ${DATABASE_DSN}"

find_air() {
  if command -v air >/dev/null 2>&1; then
    command -v air
    return 0
  fi
  # 交叉编译安装时会落在 bin/<goos>_<goarch>/ 下。
  local candidate
  for candidate in \
    "$(go env GOPATH)/bin/air" \
    "$(go env GOPATH)/bin/$(go env GOOS)_$(go env GOARCH)/air"; do
    if [[ -x "$candidate" ]]; then
      echo "$candidate"
      return 0
    fi
  done
  return 1
}

AIR_BIN=""
if [[ "$RELOAD" -eq 1 ]]; then
  if ! AIR_BIN="$(find_air)"; then
    log "未检测到 air，安装到 $(go env GOPATH)/bin（仅首次需要）…"
    go install github.com/air-verse/air@latest >/dev/null 2>&1 || true
    AIR_BIN="$(find_air)" || AIR_BIN=""
  fi
fi

if [[ -n "$AIR_BIN" ]]; then
  log "热重载已启用（air，监听 Go 源码；Ctrl-C 退出）"
  "$AIR_BIN" -c .air.toml
else
  [[ "$RELOAD" -eq 1 ]] && log "air 安装失败，回退为 go run（无热重载）。手动安装：go install github.com/air-verse/air@latest"
  go run ./cmd/api
fi
