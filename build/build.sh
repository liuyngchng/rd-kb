#!/usr/bin/env bash
# rd-kb Docker 镜像构建脚本
# 参考 dp-agt/build/build.sh 的参数解析与版本管理方式。
set -euo pipefail

BUILD_START=$(date +%s)

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
PROJECT_ROOT="$(cd "$SCRIPT_DIR/.." && pwd)"
IMAGE_NAME="${IMAGE_NAME:-rd-kb}"
BINARY="${BINARY:-rd-kb}"

# 版本号固定为 0.1.0（不用 latest，避免 tag 漂移）
TAG_VERSION="0.1.0"

# ── Usage ────────────────────────────────────────────────────────
usage() {
  cat <<'EOF'
用法: ./build.sh [--push] [--windows]

参数:
  --push               构建后推送（需设置 REGISTRY 环境变量）
  --windows            交叉编译 Windows amd64 exe（跳过 Docker 打包）

环境变量:
  IMAGE_NAME           镜像名，默认 rd-kb
  REGISTRY             镜像仓库地址，如 registry.cn-hangzhou.aliyuncs.com/your-ns

示例:
  ./build.sh
  ./build.sh --push
  REGISTRY=registry.cn-hangzhou.aliyuncs.com/ns ./build.sh --push
EOF
}

# ── 参数解析 ────────────────────────────────────────────────────
PUSH=false
WINDOWS=false
for arg in "$@"; do
  case "$arg" in
    --push)     PUSH=true ;;
    --windows)  WINDOWS=true ;;
    -h|--help|help) usage; exit 0 ;;
    -*)         echo "WARNING: 未知参数 '$arg'，已忽略（用 -h 查看用法）" ;;
    *)          echo "WARNING: 忽略位置参数 '$arg'（版本号已固定为 $TAG_VERSION）" ;;
  esac
done

FULL_IMAGE="${IMAGE_NAME}:${TAG_VERSION}"
if [[ -n "${REGISTRY:-}" ]]; then
  FULL_IMAGE="${REGISTRY}/${IMAGE_NAME}:${TAG_VERSION}"
fi

# ── 前置检查 ────────────────────────────────────────────────────
if ! command -v go &>/dev/null; then
  echo "[ERR] go 未安装或不在 PATH 中" >&2
  exit 1
fi
if ! "$WINDOWS" && ! command -v docker &>/dev/null; then
  echo "[ERR] docker 未安装或不在 PATH 中" >&2
  exit 1
fi

# 固定 Go 1.24 工具链
GOTOOLCHAIN=local
export GOTOOLCHAIN

cd "$PROJECT_ROOT"

# ── Step 1: 本地静态编译 ────────────────────────────────────────
# 删除旧二进制，防止残留非静态产物混入
rm -f "$BINARY"

if "$WINDOWS"; then
  BINARY_NAME="${BINARY}.exe"
  echo "[build] 交叉编译 Windows amd64 exe (CGO_ENABLED=0)..."
  CGO_ENABLED=0 GOOS=windows GOARCH=amd64 GOGARBLE=rd-kb \
    go build -o "$BINARY_NAME" .
else
  BINARY_NAME="$BINARY"
  echo "[build] 本地静态编译 (CGO_ENABLED=0)..."
  CGO_ENABLED=0 GOGARBLE=rd-kb \
    go build -o "$BINARY_NAME" .
fi

# 自检：确认静态链接
if ! file "$BINARY_NAME" | grep -q "statically linked"; then
  echo "[ERR] 编译产物不是静态链接，请检查 CGO_ENABLED 设置" >&2
  exit 1
fi
echo "[build] 编译完成: $PROJECT_ROOT/$BINARY_NAME（静态链接）"

# --windows 模式：只编译
if "$WINDOWS"; then
  echo "[build] Windows exe 编译完成，跳过 Docker 打包"
  exit 0
fi

# ── Step 2: 准备 Docker 构建上下文 ──────────────────────────────
BUILD_DIR="$(mktemp -d -t rd-kb_build_XXXXXX)"
trap 'rm -rf "$BUILD_DIR"' EXIT

cp "$PROJECT_ROOT/$BINARY" "$BUILD_DIR/"
cp "$SCRIPT_DIR/Dockerfile" "$BUILD_DIR/"
cp "$PROJECT_ROOT/data/cfg.yml.template" "$BUILD_DIR/cfg.yml.template"

# vdb / upload_doc / log 是运行时生成目录，Dockerfile 已用 mkdir 创建，无需拷贝源目录。

# ── Step 3: 构建镜像 ────────────────────────────────────────────
echo ""
echo "=== Docker build: $FULL_IMAGE ==="
docker build -t "$FULL_IMAGE" "$BUILD_DIR"

# ── Step 4: 可选推送 ────────────────────────────────────────────
if "$PUSH"; then
  if [[ -z "${REGISTRY:-}" ]]; then
    echo "[ERR] 推送需要设置 REGISTRY 环境变量" >&2
    exit 1
  fi
  echo "[push] $FULL_IMAGE"
  docker push "$FULL_IMAGE"
fi

BUILD_ELAPSED=$(( $(date +%s) - BUILD_START ))
echo ""
echo "============================================"
echo " 镜像: $FULL_IMAGE"
printf " 总耗时: %dm %ds\n" $(( BUILD_ELAPSED / 60 )) $(( BUILD_ELAPSED % 60 ))
echo "============================================"
echo ""
echo " 运行容器:"
echo "   docker run -d -p 20004:20004 -v \$(pwd)/data:/opt/rd-kb/data $FULL_IMAGE"
echo ""
echo " 交付（导出镜像 + 部署包）: ./build/delivery.sh"
