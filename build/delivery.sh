#!/usr/bin/env bash
# rd-kb — 交付脚本：导出 Docker 镜像归档 + 打包部署文件
#
# 用法: ./build/delivery.sh
#
# 前置条件：已执行 ./build/build.sh 构建出对应版本的镜像。
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "$0")/.." && pwd)"
VERSION="0.1.0"
IMAGE_NAME="${IMAGE_NAME:-rd-kb}"
FULL_TAG="${IMAGE_NAME}:${VERSION}"

# 校验镜像存在
if ! docker image inspect "$FULL_TAG" &>/dev/null; then
  echo "ERROR: 镜像 $FULL_TAG 不存在，请先执行 ./build/build.sh" >&2
  exit 1
fi

EXPORT_TS="$(date +%Y%m%d%H%M%S)"

# ---- 导出镜像：docker save → gzip，可直接 docker load -i ---- #
TAR_BASENAME="${IMAGE_NAME}.${VERSION}.${EXPORT_TS}"
TAR_FILE="$SCRIPT_DIR/${TAR_BASENAME}.tar"
TAR_GZ_FILE="${TAR_FILE}.gz"

echo ""
echo "=== 导出 Docker 镜像 ==="
echo "[export] 清理历史镜像归档 (${IMAGE_NAME}.${VERSION}.*.tar / .tar.gz)"
find "$SCRIPT_DIR" -maxdepth 1 -type f \
  \( -name "${IMAGE_NAME}.${VERSION}.*.tar.gz" -o -name "${IMAGE_NAME}.${VERSION}.*.tar" \) \
  -delete -print || true

echo "[export] docker save ${FULL_TAG} -> ${TAR_FILE}"
docker save "${FULL_TAG}" -o "$TAR_FILE"
ls -lh "$TAR_FILE"

echo "[export] gzip 压缩"
gzip -f "$TAR_FILE"
ls -lh "$TAR_GZ_FILE"

# ---- 打包部署文件（部署脚本 + 配置模板） ---- #
DEPLOY_BASENAME="${IMAGE_NAME}-deploy-config.${VERSION}.${EXPORT_TS}"
DEPLOY_FILE="$SCRIPT_DIR/${DEPLOY_BASENAME}.tar.gz"

echo ""
echo "=== 打包部署文件 ==="
echo "[deploy-pkg] 清理历史部署包 (${IMAGE_NAME}-deploy-config.*.tar.gz)"
find "$SCRIPT_DIR" -maxdepth 1 -type f -name "${IMAGE_NAME}-deploy-config.*.tar.gz" -delete -print || true

echo "[deploy-pkg] tar -czf -> ${DEPLOY_FILE}"
tar -czf "$DEPLOY_FILE" \
  -C "$SCRIPT_DIR" \
  build/deploy.sh \
  build/deploy-host.sh \
  data/cfg.yml.template
ls -lh "$DEPLOY_FILE"

echo ""
echo "============================================"
echo " 交付完成: ${FULL_TAG}"
echo " 镜像归档: ${TAR_GZ_FILE}"
echo " 部署包:   ${DEPLOY_FILE}"
echo "============================================"
echo ""
echo " 目标机器交付步骤:"
echo "   1. 拷贝 ${TAR_GZ_FILE} 和 ${DEPLOY_FILE} 到目标机器"
echo "   2. docker load -i $(basename "$TAR_GZ_FILE")"
echo "   3. tar xzf $(basename "$DEPLOY_FILE")"
echo "   4. cd build && ./deploy.sh"
