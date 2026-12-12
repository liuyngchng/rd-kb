#!/usr/bin/env bash
# rd-kb — 宿主机部署脚本（host 网络模式）
#
# 与 deploy.sh（端口映射模式）的差异：
#   - 使用 --network host，容器与宿主机共享网络栈，端口无需 -p 映射；
#     容器内监听哪个端口，宿主机就直接监听哪个端口。
#   - 端口由 cfg.yml 的 server.port 决定（默认 20004）。
#   - 不创建端口映射，适合需要直接绑定宿主机 IP 的场景。
#
# 说明：host 模式仅在 Linux 上生效，Docker Desktop (Windows/macOS) 不支持。
#
# 前置条件：已 docker load 导入镜像 rd-kb:0.1.0
#
# 用法: ./deploy-host.sh
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "$0")/.." && pwd)"
VERSION="0.1.0"
IMAGE="rd-kb:${VERSION}"
CONTAINER="${CONTAINER:-rd-kb-host}"

usage() {
  cat <<'EOF'
用法: ./deploy-host.sh

说明:
  host 网络模式部署，容器与宿主机共享网络栈。
  端口由 data/cfg.yml 的 server.port 决定（默认 20004）。

环境变量:
  CONTAINER   容器名，默认 rd-kb-host

示例:
  ./deploy-host.sh
EOF
}

# 确保镜像存在
if ! docker image inspect "$IMAGE" &>/dev/null; then
  echo "错误：镜像 $IMAGE 不存在，请先 docker load 导入镜像" >&2
  exit 1
fi

# 准备数据目录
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

echo "[deploy] 创建容器 $CONTAINER (--network host)"
docker run -dit --name "$CONTAINER" \
  --restart unless-stopped \
  --network host \
  -v "$DATA_DIR/cfg.yml:/opt/rd-kb/cfg.yml" \
  -v "$DATA_DIR/cfg.db:/opt/rd-kb/cfg.db" \
  -v "$DATA_DIR/vdb:/opt/rd-kb/vdb" \
  -v "$DATA_DIR/upload_doc:/opt/rd-kb/upload_doc" \
  -v "$DATA_DIR/log:/opt/rd-kb/log" \
  "$IMAGE"

echo ""
echo "容器 $CONTAINER 已启动（host 网络模式）"
docker ps | grep "$CONTAINER" || true
echo ""
echo "访问地址（端口由 data/cfg.yml 的 server.port 决定，默认 20004）:"
echo "  curl http://localhost:20004/health"
echo "查看日志: docker logs -f $CONTAINER"
