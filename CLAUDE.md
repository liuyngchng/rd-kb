# rd-kb — 项目约束与约定

知识库混合检索服务。从 `kb-chat-flow` 抽取，只保留知识库能力（CRUD、文件入库、dense+sparse 混合检索、rerank）。

## 硬性约束（务必遵守）

- **Go 必须使用 1.24 版本**（`go 1.24.1`，toolchain 1.24.13，`go.env` 固定 `GOTOOLCHAIN=local`）。
  - 禁止 `go get`/`go mod tidy` 升级到 1.25+（会引入 `golang.org/x/sync@v0.20.0` 等要求 go>=1.25 的依赖）。
  - 若误升级：`go get golang.org/x/sync@v0.19.0 golang.org/x/mod@v0.32.0 golang.org/x/tools@v0.41.0`，再手动把 `go.mod` 的 `go 1.25.x` 改回 `go 1.24.1`。
  - 尽量不加依赖；MCP 采用手写 JSON-RPC 2.0（参考 `~/workspace/doc-util/cmd/mcp/main.go`），不引入官方 SDK。
- 项目根目录下工作，不要跑到 `g/` 之类的子目录（那是原项目残留）。
- 向量后端：`local`(SQLite) / `milvus` / `qdrant`；**只有 qdrant 支持混合检索**（dense+sparse+RRF）。
- `/api/v1/vdb/retrieval` 结构化检索**强制要求配置 rerank**，未配置返回 503。

## 关键参考

- Docker 打包：参考 `~/workspace/dp-agt/build/build.sh` 与 `build/Dockerfile`。
- MCP server：参考 `~/workspace/doc-util/cmd/mcp/main.go`（手写 JSON-RPC 2.0 stdio）。
- 原项目源码在 `~/workspace/kb-chat-flow` 的 `multi_agent` 分支（`g/` 目录）。

## 结构

- `main.go` — 入口 + 路由
- `internal/kb` — 知识库管理器（切分/入库/检索/worker）
- `internal/vdb` — 向量存储后端
- `internal/sparse` — 中文分词 + sparse 向量
- `internal/embedding` / `internal/rerank` — 外部 API 客户端
- `internal/store` — 元数据存储（SQLite/MySQL）
- `internal/handler` — HTTP API
