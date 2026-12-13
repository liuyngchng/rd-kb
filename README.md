# rd-kb

知识库混合检索服务。提供知识库的完整生命周期管理：创建/删除知识库、上传文档、文本解析与切分、向量化入库，以及 dense + sparse 混合检索（RRF 融合）与可选的 rerank 重排序。

## 特性

- 知识库 CRUD
- 文档上传与后台处理：`txt / md / pdf / docx / xlsx`
- 文本智能切分（段落 → 句子 → 固定步长兜底，支持 overlap）
- 三种向量后端：
  - `local` — 本地 SQLite 向量库（默认，零依赖）
  - `milvus` — 远程 Milvus
  - `qdrant` — 远程 Qdrant（**支持 dense + sparse 混合检索**）
- 混合检索：dense 语义向量 + sparse 关键词向量，RRF 融合
- 可选 rerank 重排序（结构化检索接口强制要求）
- 每用户 API Key + 管理员角色（普通 key 检索，管理员 key 可管理）
- 网页控制台：登录 / 用户管理 / API Key 自助签发 / MCP 配置下载

## 目录结构

```
rd-kb/
├── main.go               # HTTP 服务入口 + 路由（含 /mcp streamable HTTP 端点）
├── cmd/mcp/              # MCP server（stdio，JSON-RPC 2.0）
├── cmd/admin/            # 运维 CLI（签发/吊销/列出用户 API Key）
├── cmd/importer/         # 批量导入 CLI（目录 / 数据库 → 服务端上传）
├── build/                # Docker 打包（Dockerfile + build.sh）
├── data/
│   ├── cfg.yml.template  # 配置模板（提交）
│   ├── cfg.yml           # 本地配置（不提交，从模板复制）
│   └── (cfg.db / vdb / upload_doc / log)  # 运行时数据（不提交）
├── go.mod / go.sum
└── internal/
    ├── config/           # YAML 配置加载
    ├── auth/             # API Key 生成/哈希校验 + 密码 + 会话 + 连接层身份传递
    ├── bootstrap/        # 内置 admin 账户引导（首启生成随机密码）
    ├── mcp/              # MCP 核心（JSON-RPC dispatch，stdio/HTTP 共用）
    ├── embedding/        # Embedding 客户端（OpenAI 兼容）
    ├── rerank/           # Rerank 客户端（OpenAI/Cohere 兼容）
    ├── sparse/           # 中文分词 + sparse 向量生成
    ├── vdb/              # 向量存储后端（local/milvus/qdrant）
    ├── kb/               # 知识库管理器（切分/入库/检索/worker）
    ├── store/            # 元数据存储（SQLite/MySQL，含 users 与 api_keys 表）
    ├── redis/            # 分布式文件处理锁（集群场景，当前未启用）
    ├── model/            # 领域类型
    ├── handler/          # HTTP API（含 API Key 认证 + 网页后台）
    ├── webui/            # 网页后台静态资源（登录页/控制台，embed 进二进制）
    └── logger/           # 日志
```

## 快速开始

### 1. 环境要求

- Go 1.24+
- 一个 OpenAI 兼容的 embedding 接口（必填）
- 一个 OpenAI/Cohere 兼容的 rerank 接口（可选，`/vdb/retrieval` 必填）

### 2. 配置

```bash
cp data/cfg.yml.template data/cfg.yml
```

编辑 `data/cfg.yml`，至少配置：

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
  insecure_skip_verify: false   # 自签证书环境设为 true（等价 curl -k）；公网保持 false
```

### 3. 启动

```bash
go build -o rd-kb .
./rd-kb
```

默认监听 `http://localhost:20004`，`/health` 返回 `{"status":"ok"}`。

SQLite 元数据（`data/cfg.db`）与本地向量数据（`data/vdb/`）会在首次启动时自动创建。

## 网页控制台（用户 / API Key / MCP 配置）

服务自带网页后台，访问 `http://localhost:20004/` 即跳转到登录页。

- **内置 admin 账户**：首次启动自动创建 `admin`，随机初始密码打印在启动日志中，
  需在 **2 小时内**登录并修改密码。若逾期，用 CLI 重置：
  ```bash
  go build -o rd-kb-admin ./cmd/admin
  ./rd-kb-admin user reset -username admin
  ```
- **无自助注册**：普通用户由 admin 在「用户管理」页创建，创建后即可登录。
- 登录后用户可：创建/吊销自己的 `sk-` API Key、粘贴 Key 生成并下载 MCP 配置（`mcpServers` JSON）、修改密码。
- 管理员额外可：创建用户、调整角色、删除用户。
- 网页会话走 HttpOnly Cookie，与 MCP 用的 `sk-` key 完全分离，吊销 key 不影响网页登录。

## 云端部署（Qdrant + MySQL + S3）

云端多用户场景推荐配置：向量走 Qdrant、元数据走 MySQL、文件走对象存储（S3/MinIO），
避免容器重启丢数据，并支持水平扩展。

```yaml
store:
  backend: "mysql"
mysql:
  dsn: "user:pass@tcp(db-host:3306)/rd_kb?charset=utf8mb4&parseTime=True&loc=Local"

vector:
  backend: "qdrant"
qdrant:
  host: "your-qdrant-host"
  port: 6334          # gRPC 端口
  api_key: "..."
  use_tls: true
  insecure_skip_verify: false   # 自签证书环境设为 true（等价 curl -k）；公网保持 false

oss:
  type: "minio"       # minio / s3 / aliyun
  endpoint: "your-oss-endpoint"
  access_key: "..."
  secret_key: "..."
  bucket: "rd-kb"

auth:
  encryption_key: "<openssl rand -hex 32 生成>"   # API Key 明文加密密钥
```

用 `rd-kb-admin`（或直接连同一 MySQL）签发每个用户的 key；桌面智能体通过 `/mcp` 端点 + Bearer key 接入。

## API

知识库为**统一共享池**：所有认证用户可检索全部知识库，不存在公开/私有、归属过滤。
身份（uid）由 API Key 绑定到连接层，用于审计。

### API Key 认证

所有 `/api/v1/*` 与 `/mcp` 请求**必须携带 API Key**，否则返回 401。

API Key 通过网页控制台（登录后自助签发）或 `rd-kb-admin keygen` 创建，形如 `sk-xxxx`，
存于数据库 `api_keys` 表（明文 AES 加密存储，哈希用于校验）。身份（uid）与角色（普通/管理员）
由 key 绑定到连接层。

请求时二选一携带：

```bash
# 方式一：Authorization Bearer（推荐）
curl -H 'Authorization: Bearer <key>' ...

# 方式二：X-API-Key 头
curl -H 'X-API-Key: <key>' ...
```

**管理员角色**：普通 key 只能检索；建库/删库/上传/删文件需要管理员 key（`rd-kb-admin keygen -admin`）。

### 知识库管理

| 方法 | 路径 | 说明 | 权限 |
|------|------|------|------|
| `GET` | `/api/v1/vdb` | 所有知识库列表 | 所有认证用户 |
| `POST` | `/api/v1/vdb` | 创建知识库 | 管理员 |
| `DELETE` | `/api/v1/vdb?id=` | 删除知识库 | 管理员 |

创建知识库：

```bash
curl -X POST http://localhost:20004/api/v1/vdb \
  -H 'Content-Type: application/json' \
  -H 'Authorization: Bearer <admin-key>' \
  -d '{"name":"产品文档"}'
```

### 文件管理

| 方法 | 路径 | 说明 | 权限 |
|------|------|------|------|
| `GET` | `/api/v1/vdb/files?id=` | 知识库文件列表 | 所有认证用户 |
| `POST` | `/api/v1/vdb/upload?id=` | 上传文件（multipart `file`） | 管理员 |
| `GET` | `/api/v1/vdb/file/progress?file_id=` | 处理进度 | 所有认证用户 |
| `GET` | `/api/v1/vdb/file/chunks?file_id=` | 文件分块 | 所有认证用户 |
| `GET` | `/api/v1/vdb/file/download?file_id=` | 下载文件 | 所有认证用户 |
| `DELETE` | `/api/v1/vdb/file?file_id=` | 删除文件 | 管理员 |

上传文件（后台异步处理入库）：

```bash
curl -X POST "http://localhost:20004/api/v1/vdb/upload?id=1" \
  -H 'Authorization: Bearer <admin-key>' \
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
  -H 'Authorization: Bearer <key>' \
  -d '{"query":"燃气费怎么算","vdb_ids":[1,2]}'
```

结构化检索（chunk 级结果）：

```bash
curl -X POST http://localhost:20004/api/v1/vdb/retrieval \
  -H 'Content-Type: application/json' \
  -H 'Authorization: Bearer <key>' \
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

- `vdb_ids` / `vdb_id`：二选一；都为空则检索所有知识库（统一共享池）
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

提供两种 MCP 接入方式，供 Claude Desktop / Cline / workbuddy 等智能体客户端接入：

### 方式一：streamable HTTP（推荐，适合云端中心化服务）

主服务在 `/mcp` 暴露 MCP streamable HTTP 端点（与 `/api/v1/*` 共用 API Key 认证）。
适合 workbuddy 这类「多台桌面机连一个云端知识库」的场景——客户端只需填一个 URL + token。

先用 `rd-kb-admin keygen` 为每个用户签发独立 API Key（普通 key 只能检索；管理员加 `-admin`）：

```bash
go build -o rd-kb-admin ./cmd/admin
./rd-kb-admin keygen -uid alice -name workbuddy-alice
# 输出 api_key 字段（明文仅显示一次）
```

注册到 MCP 客户端（streamable HTTP 配置示例）：

```json
{
  "mcpServers": {
    "rd-kb": {
      "type": "http",
      "url": "https://your-host/mcp",
      "headers": { "Authorization": "Bearer <alice 的 api_key>" }
    }
  }
}
```

> 字段名 `type`/`url`/`headers` 是 MCP 通用约定，workbuddy 具体入口以其文档为准；核心是 **URL + Authorization Bearer key**。

### 方式二：stdio（本地进程）

```bash
go build -o rd-kb-mcp ./cmd/mcp
```

注册到 Claude Desktop（`claude_desktop_config.json`）：

```json
{
  "mcpServers": {
    "rd-kb": {
      "command": "/path/to/rd-kb-mcp",
      "env": { "RD_KB_CFG": "/path/to/cfg.yml", "RD_KB_UID": "alice" }
    }
  }
}
```

### 暴露的工具

| 工具 | 说明 |
|------|------|
| `kb_list` | 列出所有知识库（id + name，统一共享池） |
| `kb_search` | 检索并返回拼接后的上下文（供 LLM 直接引用） |
| `kb_retrieval` | 结构化检索（chunk 级，含分数/归属，需配置 rerank） |

> 身份（uid）在**连接层**绑定（HTTP 由 API Key 解析，stdio 由 `RD_KB_UID` 环境变量确定），
> 工具参数不再接受 `uid`，避免模型自报他人身份越权。
> 知识库为共享池，所有认证用户看到的列表一致；`uid` 仅用于审计。

日志写 stderr，stdout 仅输出 JSON-RPC 消息。stdio 配置路径通过 `RD_KB_CFG` 指定（默认 `data/cfg.yml`）。

## 批量导入

批量导入通过 `cmd/importer` 完成（独立 CLI，作为 HTTP 客户端调服务端上传接口，服务端异步入库）。

```bash
go build -o rd-kb-importer ./cmd/importer

# 目录导入：递归扫描 txt/md/pdf/docx/xlsx
./rd-kb-importer import-dir -dir ./docs -vdb 1 -base http://localhost:20004 -key <api-key>

# 数据库导入：每行一条文档，主键列做标题，其余列 "列名: 值" 拼接
./rd-kb-importer import-db -dsn "user:pw@tcp(host:3306)/db" \
  -sql "SELECT id, title, content FROM docs" -title id \
  -vdb 1 -base http://localhost:20004 -key <api-key>
```

- `-key` 传服务端 API Key（必填，上传需管理员 key）。
- `import-db` 目前默认 MySQL 数据源（复用 `go-sql-driver/mysql`），其他库在 `cmd/importer/main.go` 换驱动即可。

## 配置说明

| 配置段 | 字段 | 说明 |
|--------|------|------|
| `server` | `port` | 监听端口，默认 20004 |
| `server` | `debug` | 是否开启 debug 日志 |
| `auth` | `encryption_key` | API Key 明文加密密钥（64 位 hex，`openssl rand -hex 32`） |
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
