# ============================================================
# rd-kb 运行时镜像 (Alpine)
# 二进制在宿主机静态编译（CGO_ENABLED=0），此处只打包运行。
# 纯 Go 静态链接，无 cgo，不依赖 fasttext（已从原项目移除）。
# ============================================================
FROM alpine:3.21

# 国内 Alpine 镜像源（加速 apk 安装）
RUN echo "https://mirrors.aliyun.com/alpine/v3.21/main" > /etc/apk/repositories && \
    echo "https://mirrors.aliyun.com/alpine/v3.21/community" >> /etc/apk/repositories

# ca-certificates: HTTPS 访问 embedding/rerank 接口；tzdata: 时区
RUN apk add --no-cache ca-certificates tzdata \
    && cp /usr/share/zoneinfo/Asia/Shanghai /etc/localtime \
    && echo "Asia/Shanghai" > /etc/timezone

ENV LANG=C.UTF-8 \
    LC_ALL=C.UTF-8 \
    TZ=Asia/Shanghai

WORKDIR /opt/rd-kb

# 静态二进制 + 配置模板 + 自签名证书（证书内置，不进 data，避免被挂载覆盖）
COPY rd-kb .
COPY cfg.yml.template ./data/cfg.yml.template
COPY certs/ ./certs/

# 运行时数据目录：SQLite 元数据 cfg.db、本地向量库 vdb、上传文件 upload_doc、日志 log
RUN mkdir -p data/log data/upload_doc data/vdb

EXPOSE 20004

CMD ["./rd-kb"]
