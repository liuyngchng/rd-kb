#!/usr/bin/env bash
# rd-kb — 宿主机部署脚本
#
# 前置条件：已 docker load 导入镜像 rd-kb:0.1.0
#
# 用法: ./deploy.sh [--port=<端口>]
#   默认端口 20004，可用 --port 或 RD_KB_PORT 环境变量覆盖。
#
# 数据目录（cfg.yml、SQLite、向量库、上传文件、日志）挂载到脚本同级的 data/ 下，
# 容器删除后数据保留。
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "$0")/.." && pwd)"
VERSION="0.1.0"
IMAGE="rd-kb:${VERSION}"
CONTAINER="${CONTAINER:-rd-kb}"
PORT="${RD_KB_PORT:-20004}"

usage() {
  cat <<'EOF'
用法: ./deploy.sh [--port=<端口>]

参数:
  --port=<端口>   宿主机映射端口，默认 20004
  -h | --help     显示帮助

环境变量:
  RD_KB_PORT      宿主机端口（优先级低于 --port）
  CONTAINER       容器名，默认 rd-kb

示例:
  ./deploy.sh
  ./deploy.sh --port=20004
  RD_KB_PORT=20005 ./deploy.sh
EOF
}

# 参数解析
while [[ $# -gt 0 ]]; do
  case "$1" in
    --port=*)  PORT="${1#*=}" ;;
    --port)    PORT="${2:-}"; shift ;;
    -h|--help|help) usage; exit 0 ;;
    *)         echo "WARNING: 忽略未知参数 '$1'" ;;
  esac
  shift
done

# 确保镜像存在
if ! docker image inspect "$IMAGE" &>/dev/null; then
  echo "错误：镜像 $IMAGE 不存在，请先 docker load 导入镜像" >&2
  exit 1
fi

# 准备数据目录（cfg.yml、cfg.db、vdb、upload_doc、log）
DATA_DIR="$SCRIPT_DIR/data"
mkdir -p "$DATA_DIR/vdb" "$DATA_DIR/upload_doc" "$DATA_DIR/log"

# 首次部署时若 cfg.yml 不存在，从模板复制
if [[ ! -f "$DATA_DIR/cfg.yml" ]]; then
  cp "$SCRIPT_DIR/cfg.yml.template" "$DATA_DIR/cfg.yml"
  echo "[deploy] 已从模板创建 $DATA_DIR/cfg.yml，请编辑后再启动"
fi

# 停止并删除旧容器（幂等）
docker stop "$CONTAINER" 2>/dev/null || true
docker rm "$CONTAINER" 2>/dev/null || true

echo "[deploy] 创建容器 $CONTAINER (端口 $PORT)"
docker run -dit --name "$CONTAINER" \
  --restart unless-stopped \
  -p "$PORT:20004" \
  -v "$DATA_DIR/cfg.yml:/opt/rd-kb/cfg.yml" \
  -v "$DATA_DIR/cfg.db:/opt/rd-kb/cfg.db" \
  -v "$DATA_DIR/vdb:/opt/rd-kb/vdb" \
  -v "$DATA_DIR/upload_doc:/opt/rd-kb/upload_doc" \
  -v "$DATA_DIR/log:/opt/rd-kb/log" \
  "$IMAGE"

echo ""
echo "容器 $CONTAINER 已启动"
docker ps | grep "$CONTAINER" || true
echo ""
echo "健康检查: curl http://localhost:$PORT/health"
echo "查看日志: docker logs -f $CONTAINER"
