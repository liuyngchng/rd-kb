# rd-kb

知识库混合检索服务。提供知识库的完整生命周期管理：创建/删除知识库、上传文档、文本解析与切分、向量化入库，以及 dense + sparse 混合检索（RRF 融合）与可选的 rerank 重排序。

从原项目 `kb-chat-flow` 中抽取，**只保留知识库相关能力**，去掉了意图分类、工作流编排、客服业务、用户/会话等无关逻辑。

## 特性

- 知识库 CRUD（私有 / 公开 / 默认库）
- 文档上传与后台处理：`txt / md / pdf / docx / xlsx`
- 文本智能切分（段落 → 句子 → 固定步长兜底，支持 overlap）
- 三种向量后端：
  - `local` — 本地 SQLite 向量库（默认，零依赖）
  - `milvus` — 远程 Milvus
  - `qdrant` — 远程 Qdrant（**支持 dense + sparse 混合检索**）
- 混合检索：dense 语义向量 + sparse 关键词向量，RRF 融合
- 可选 rerank 重排序（结构化检索接口强制要求）

## 目录结构

```
rd-kb/
├── main.go               # HTTP 服务入口 + 路由
├── cmd/mcp/              # MCP server（stdio，JSON-RPC 2.0）
├── build/                # Docker 打包（Dockerfile + build.sh）
├── cfg.yml.template      # 配置模板
├── go.mod / go.sum
└── internal/
    ├── config/           # YAML 配置加载
    ├── embedding/        # Embedding 客户端（OpenAI 兼容）
    ├── rerank/           # Rerank 客户端（OpenAI/Cohere 兼容）
    ├── sparse/           # 中文分词 + sparse 向量生成
    ├── vdb/              # 向量存储后端（local/milvus/qdrant）
    ├── kb/               # 知识库管理器（切分/入库/检索/worker）
    ├── store/            # 元数据存储（SQLite/MySQL）
    ├── redis/            # 分布式文件处理锁（集群场景，当前未启用）
    ├── model/            # 领域类型
    ├── handler/          # HTTP API（含 API Key 认证）
    └── logger/           # 日志
```

## 快速开始

### 1. 环境要求

- Go 1.24+
- 一个 OpenAI 兼容的 embedding 接口（必填）
- 一个 OpenAI/Cohere 兼容的 rerank 接口（可选，`/vdb/retrieval` 必填）

### 2. 配置

```bash
cp cfg.yml.template cfg.yml
```

编辑 `cfg.yml`，至少配置：

```yaml
api:
  embedding_api_uri: "http://your-embedding-host/v1"   # OpenAI 兼容
  embedding_api_key: "..."
  embedding_model_name: "..."
  # 需要结构化检索时再配置 rerank
  rerank_api_uri: "http://your-rerank-host/v1"
  rerank_api_key: "..."
  rerank_model_name: "..."
```

向量后端默认 `local`（本地 SQLite），如需混合检索改为 `qdrant`：

```yaml
vector:
  backend: "qdrant"

qdrant:
  host: "localhost"
  port: 6334          # gRPC 端口
  api_key: ""
  use_tls: false
```

### 3. 启动

```bash
go build -o rd-kb .
./rd-kb
```

默认监听 `http://localhost:20004`，`/health` 返回 `{"status":"ok"}`。

SQLite 元数据（`cfg.db`）与本地向量数据（`./vdb/`）会在首次启动时自动创建。

## API

所有接口以 `X-UID` 请求头标识调用方（缺省为 `default`）。向量后端为 Qdrant 时，检索自动走 dense + sparse 混合检索；local / milvus 走纯 dense。

### API Key 认证（云端第三方接入）

`cfg.yml` 的 `auth.api_key` 配置后，所有 `/api/v1/*` 接口需携带密钥（留空则免认证，适合本地/内网）：

```yaml
auth:
  api_key: "your-secret-key"
```

请求时二选一：

```bash
# 方式一：Authorization Bearer
curl -H 'Authorization: Bearer your-secret-key' ...

# 方式二：X-API-Key 头
curl -H 'X-API-Key: your-secret-key' ...
```

### 知识库管理

| 方法 | 路径 | 说明 |
|------|------|------|
| `GET` | `/api/v1/vdb` | 我的知识库列表 |
| `GET` | `/api/v1/vdb/pub` | 公开知识库列表 |
| `POST` | `/api/v1/vdb` | 创建知识库 |
| `DELETE` | `/api/v1/vdb?id=` | 删除知识库 |
| `PUT` | `/api/v1/vdb/default?id=` | 设为默认库 |

创建知识库：

```bash
curl -X POST http://localhost:20004/api/v1/vdb \
  -H 'Content-Type: application/json' \
  -H 'X-UID: alice' \
  -d '{"name":"产品文档","is_public":false}'
```

### 文件管理

| 方法 | 路径 | 说明 |
|------|------|------|
| `GET` | `/api/v1/vdb/files?id=` | 知识库文件列表 |
| `POST` | `/api/v1/vdb/upload?id=` | 上传文件（multipart `file`） |
| `GET` | `/api/v1/vdb/file/progress?file_id=` | 处理进度 |
| `GET` | `/api/v1/vdb/file/chunks?file_id=` | 文件分块 |
| `GET` | `/api/v1/vdb/file/download?file_id=` | 下载文件 |
| `DELETE` | `/api/v1/vdb/file?file_id=` | 删除文件 |

上传文件（后台异步处理入库）：

```bash
curl -X POST "http://localhost:20004/api/v1/vdb/upload?id=1" \
  -H 'X-UID: alice' \
  -F 'file=@/path/to/doc.pdf'
```

### 检索

| 方法 | 路径 | 说明 |
|------|------|------|
| `POST` | `/api/v1/vdb/search` | 文本检索，返回拼接后的上下文 |
| `POST` | `/api/v1/vdb/retrieval` | 结构化检索，返回 chunk 列表（含分数/归属），**强制 rerank** |

搜索（拼接上下文）：

```bash
curl -X POST http://localhost:20004/api/v1/vdb/search \
  -H 'Content-Type: application/json' \
  -H 'X-UID: alice' \
  -d '{"query":"燃气费怎么算","vdb_ids":[1,2]}'
```

结构化检索（chunk 级结果）：

```bash
curl -X POST http://localhost:20004/api/v1/vdb/retrieval \
  -H 'Content-Type: application/json' \
  -H 'X-UID: alice' \
  -d '{"query":"燃气费怎么算","vdb_ids":[1],"top_k":5,"score_threshold":0.1}'
```

结构化检索响应示例：

```json
{
  "data": [
    {
      "id": "doc.pdf_chunk_3",
      "content": "……",
      "metadata": {"source": "/abs/path/doc.pdf"},
      "score": 0.82,
      "vdb_id": 1,
      "vdb_name": "产品文档",
      "score_type": "rerank"
    }
  ]
}
```

请求体字段说明：

- `vdb_ids` / `vdb_id`：二选一；都为空则检索所有可访问知识库
- `top_k`：可选，覆盖默认值（默认 3）
- `score_threshold`：可选，覆盖默认值（默认 0.1）

## 混合检索说明

只有 `qdrant` 后端支持混合检索。其 collection 会创建两个 named vector：

- `dense` — 语义向量（HNSW 余弦）
- `sparse` — 关键词向量（倒排索引，由中文分词 + TF 词频生成）

检索时先分别召回，再用 **RRF（Reciprocal Rank Fusion）** 融合排序。

> ⚠️ 如果 Qdrant 中已存在**旧版纯 dense schema** 的 collection，`EnsureCollection` 会直接报错，提示删除后重建，数据会重新入库。

`local` 与 `milvus` 后端暂不支持混合检索，走纯 dense 余弦相似度检索。

## Docker 打包

```bash
./build/build.sh           # 构建镜像 rd-kb:0.1.0
./build/build.sh --push    # 构建并推送（需设置 REGISTRY）
./build/build.sh --windows # 仅交叉编译 Windows exe
./build/delivery.sh        # 导出镜像归档 + 部署包（交付用）
./build/deploy.sh          # 宿主机部署（docker load 后执行）
```

镜像为 Alpine 运行时（静态二进制，无 cgo）。版本号固定 `0.1.0`（不用 `latest`）。

**build.sh** 只构建镜像；**delivery.sh** 生成两个交付产物：
- `rd-kb.0.1.0.<时间戳>.tar.gz` — 镜像归档（`docker save` + gzip，可直接 `docker load -i`）
- `rd-kb-deploy-config.0.1.0.<时间戳>.tar.gz` — 部署包（`deploy.sh` + `cfg.yml.template`）

目标机器交付步骤：

```bash
# 1. 拷贝两个 tar.gz 到目标机器
# 2. 导入镜像
docker load -i rd-kb.0.1.0.<时间戳>.tar.gz
# 3. 解压部署包并部署
tar xzf rd-kb-deploy-config.0.1.0.<时间戳>.tar.gz
cd build && ./deploy.sh
```

`deploy.sh` 会把数据目录挂载到脚本同级的 `data/`（`cfg.yml`、`cfg.db`、`vdb`、`upload_doc`、`log`），容器删除后数据保留。

## MCP server

提供 stdio 方式的 MCP server，供 Claude Desktop / Cline 等智能体客户端接入。

```bash
go build -o rd-kb-mcp ./cmd/mcp
```

注册到 Claude Desktop（`claude_desktop_config.json`）：

```json
{
  "mcpServers": {
    "rd-kb": {
      "command": "/path/to/rd-kb-mcp",
      "env": { "RD_KB_CFG": "/path/to/cfg.yml" }
    }
  }
}
```

暴露三个工具：

| 工具 | 说明 |
|------|------|
| `kb_list` | 列出可访问知识库（id + name） |
| `kb_search` | 检索并返回拼接后的上下文（供 LLM 直接引用） |
| `kb_retrieval` | 结构化检索（chunk 级，含分数/归属，需配置 rerank） |

日志写 stderr，stdout 仅输出 JSON-RPC 消息。配置路径通过环境变量 `RD_KB_CFG` 指定（默认 `cfg.yml`）。

## 配置说明

| 配置段 | 字段 | 说明 |
|--------|------|------|
| `server` | `port` | 监听端口，默认 20004 |
| `server` | `debug` | 是否开启 debug 日志 |
| `auth` | `api_key` | API Key，留空免认证，配置后强制校验 |
| `store` | `backend` | `sqlite`（默认）/ `mysql` |
| `api` | `embedding_*` | embedding 接口（必填） |
| `api` | `rerank_*` | rerank 接口（`/vdb/retrieval` 必填） |
| `vector` | `backend` | `local` / `milvus` / `qdrant` |
| `kb` | `chunk_size` | 切分大小，默认 300 |
| `kb` | `chunk_overlap` | 切分重叠，默认 80 |
| `kb` | `top_k` | 检索条数，默认 3 |
| `kb` | `score_threshold` | 相似度阈值，默认 0.1 |
| `kb` | `rerank_enabled` | 是否启用 rerank（`/vdb/search` 用） |
| `kb` | `rerank_retrieve_n` | rerank 预检索条数 |

## 开发

```bash
go build ./...                    # 编译（含 HTTP server 与 MCP server）
go build -o rd-kb-mcp ./cmd/mcp   # 单独编译 MCP server
go vet ./...                      # 静态检查
go test ./...                     # 测试
```

> **Go 版本约束**：必须使用 Go 1.24（详见 `CLAUDE.md`），勿用 `go mod tidy` 升级到 1.25+。
