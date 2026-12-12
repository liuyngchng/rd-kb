// Command mcp 将 rd-kb 知识库检索能力暴露为 Model Context Protocol (MCP)
// server（stdio，JSON-RPC 2.0）。可注册到 Claude Desktop / Cline 等 MCP 客户端，
// 让 LLM 直接检索知识库。
//
// 构建:
//
//	go build -o rd-kb-mcp ./cmd/mcp
//
// 注册到 MCP 客户端（claude_desktop_config.json）:
//
//	{
//	  "mcpServers": {
//	    "rd-kb": {
//	      "command": "/path/to/rd-kb-mcp",
//	      "env": { "RD_KB_CFG": "/path/to/cfg.yml" }
//	    }
//	  }
//	}
//
// 日志写到 stderr，stdout 仅输出 JSON-RPC 消息。
//
// 暴露工具:
//   - kb_list     列出知识库
//   - kb_search   检索（返回拼接后的上下文，供 LLM 直接引用）
//   - kb_retrieval 结构化检索（chunk 级，含分数/归属，需配置 rerank）
package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"rd-kb/internal/config"
	"rd-kb/internal/kb"
	"rd-kb/internal/model"
	"rd-kb/internal/store"
)

const serverVersion = "1.0.0"
const mcpProtocolVersion = "2024-11-05"

func main() {
	slog.SetDefault(slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slogLevel()})))

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	cfg, mgr, cleanup, err := initKB()
	if err != nil {
		slog.Error("init failed", "error", err)
		os.Exit(1)
	}
	defer cleanup()

	slog.Info("rd-kb mcp server starting", "protocolVersion", mcpProtocolVersion, "version", serverVersion)

	if err := serve(ctx, os.Stdin, os.Stdout, cfg, mgr); err != nil && !errors.Is(err, io.EOF) {
		slog.Error("mcp server fatal", "error", err)
		os.Exit(1)
	}
	slog.Info("rd-kb mcp server stopped")
}

func slogLevel() slog.Level {
	switch os.Getenv("LOG_LEVEL") {
	case "debug":
		return slog.LevelDebug
	case "warn":
		return slog.LevelWarn
	case "error":
		return slog.LevelError
	default:
		return slog.LevelInfo
	}
}

// initKB 加载配置并构建 kb.Manager。配置文件路径由环境变量 RD_KB_CFG 指定，默认 cfg.yml。
func initKB() (*model.Config, *kb.Manager, func(), error) {
	cfgPath := os.Getenv("RD_KB_CFG")
	if cfgPath == "" {
		cfgPath = "cfg.yml"
	}
	cfg, err := config.Load(cfgPath)
	if err != nil {
		return nil, nil, nil, err
	}

	var metaStore store.MetaStore
	switch cfg.Store.Backend {
	case "mysql":
		ms, err := store.NewMySQLStore(cfg.MySQL.DSN)
		if err != nil {
			return nil, nil, nil, err
		}
		metaStore = ms
	default:
		ss, err := store.NewSQLiteStore("cfg.db")
		if err != nil {
			return nil, nil, nil, err
		}
		metaStore = ss
	}

	mgr := kb.NewManager(cfg, metaStore)

	cleanup := func() {
		mgr.StopFileWorker()
		metaStore.Close()
	}
	return cfg, mgr, cleanup, nil
}

// ── JSON-RPC 2.0 wire types ───────────────────────────────────────────────

type rpcRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type rpcResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

// ── Serve loop ─────────────────────────────────────────────────────────────

func serve(ctx context.Context, in io.Reader, out io.Writer, cfg *model.Config, mgr *kb.Manager) error {
	enc := json.NewEncoder(out)
	enc.SetEscapeHTML(false)

	scanner := bufio.NewScanner(in)
	scanner.Buffer(make([]byte, 64*1024), 256*1024*1024)

	for scanner.Scan() {
		select {
		case <-ctx.Done():
			return nil
		default:
		}

		line := scanner.Bytes()
		if len(strings.TrimSpace(string(line))) == 0 {
			continue
		}

		var req rpcRequest
		if err := json.Unmarshal(line, &req); err != nil {
			writeResponse(enc, rpcResponse{
				JSONRPC: "2.0",
				Error:   &rpcError{Code: -32700, Message: "parse error: " + err.Error()},
			})
			continue
		}

		resp, isNotification := dispatch(ctx, req, cfg, mgr)
		if isNotification {
			continue
		}
		resp.JSONRPC = "2.0"
		writeResponse(enc, resp)
	}

	if err := scanner.Err(); err != nil {
		return fmt.Errorf("read stdin: %w", err)
	}
	return nil
}

func writeResponse(enc *json.Encoder, resp rpcResponse) {
	if err := enc.Encode(resp); err != nil {
		slog.Warn("write response failed", "error", err)
	}
}

func dispatch(ctx context.Context, req rpcRequest, cfg *model.Config, mgr *kb.Manager) (rpcResponse, bool) {
	isNotification := len(req.ID) == 0 || string(req.ID) == "null"

	switch req.Method {
	case "initialize":
		return handleInitialize(req), false
	case "notifications/initialized":
		return rpcResponse{}, true
	case "ping":
		return rpcResponse{ID: req.ID, Result: struct{}{}}, false
	case "tools/list":
		return rpcResponse{ID: req.ID, Result: listTools()}, false
	case "tools/call":
		return handleToolsCall(ctx, req, cfg, mgr), false
	default:
		if isNotification {
			return rpcResponse{}, true
		}
		return rpcResponse{
			ID:    req.ID,
			Error: &rpcError{Code: -32601, Message: "method not found: " + req.Method},
		}, false
	}
}

// ── initialize ─────────────────────────────────────────────────────────────

type serverInfo struct {
	Name    string `json:"name"`
	Version string `json:"version"`
}

type capabilities struct {
	Tools struct {
		ListChanged bool `json:"listChanged"`
	} `json:"tools"`
}

func handleInitialize(req rpcRequest) rpcResponse {
	cap := capabilities{}
	cap.Tools.ListChanged = false
	return rpcResponse{
		ID: req.ID,
		Result: struct {
			ProtocolVersion string       `json:"protocolVersion"`
			Capabilities    capabilities `json:"capabilities"`
			ServerInfo      serverInfo   `json:"serverInfo"`
		}{
			ProtocolVersion: mcpProtocolVersion,
			Capabilities:    cap,
			ServerInfo:      serverInfo{Name: "rd-kb", Version: serverVersion},
		},
	}
}

// ── tools/list ─────────────────────────────────────────────────────────────

type inputSchema struct {
	Type       string         `json:"type"`
	Properties map[string]any `json:"properties"`
	Required   []string       `json:"required,omitempty"`
}

type toolDef struct {
	Name        string      `json:"name"`
	Description string      `json:"description"`
	InputSchema inputSchema `json:"inputSchema"`
}

func listTools() map[string]any {
	tools := []toolDef{
		{
			Name:        "kb_list",
			Description: "列出当前用户（X-UID）可访问的知识库，返回 id 与 name，供后续检索时选择 vdb_id / vdb_ids。",
			InputSchema: inputSchema{
				Type: "object",
				Properties: map[string]any{
					"uid": map[string]any{"type": "string", "description": "可选，调用方标识，默认 default"},
				},
			},
		},
		{
			Name:        "kb_search",
			Description: "在知识库中检索并返回拼接后的文本上下文，供 LLM 直接引用回答。query 为查询文本；vdb_ids 指定知识库（可多个），为空则检索所有可访问知识库。",
			InputSchema: inputSchema{
				Type: "object",
				Properties: map[string]any{
					"query":  map[string]any{"type": "string", "description": "查询文本"},
					"vdb_ids": map[string]any{"type": "array", "items": map[string]any{"type": "integer"}, "description": "可选，知识库 id 列表"},
					"top_k":  map[string]any{"type": "integer", "description": "可选，返回条数"},
					"uid":    map[string]any{"type": "string", "description": "可选，调用方标识，默认 default"},
				},
				Required: []string{"query"},
			},
		},
		{
			Name:        "kb_retrieval",
			Description: "结构化检索，返回 chunk 级结果（含 score、vdb 归属、score_type）。要求已配置 rerank。适合需要精确分数和来源定位的场景。",
			InputSchema: inputSchema{
				Type: "object",
				Properties: map[string]any{
					"query":  map[string]any{"type": "string", "description": "查询文本"},
					"vdb_ids": map[string]any{"type": "array", "items": map[string]any{"type": "integer"}, "description": "可选，知识库 id 列表"},
					"top_k":  map[string]any{"type": "integer", "description": "可选，返回条数"},
					"uid":    map[string]any{"type": "string", "description": "可选，调用方标识，默认 default"},
				},
				Required: []string{"query"},
			},
		},
	}
	return map[string]any{"tools": tools}
}

// ── tools/call ─────────────────────────────────────────────────────────────

type toolsCallParams struct {
	Name      string          `json:"name"`
	Arguments json.RawMessage `json:"arguments"`
}

type contentBlock struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

type toolsCallResult struct {
	Content []contentBlock `json:"content"`
	IsError bool           `json:"isError"`
}

func handleToolsCall(ctx context.Context, req rpcRequest, cfg *model.Config, mgr *kb.Manager) rpcResponse {
	var params toolsCallParams
	if err := json.Unmarshal(req.Params, &params); err != nil {
		return toolError(req.ID, "invalid tools/call params: "+err.Error())
	}

	switch params.Name {
	case "kb_list":
		return handleKBList(req, params, mgr)
	case "kb_search":
		return handleKBSearch(req, params, cfg, mgr)
	case "kb_retrieval":
		return handleKBRetrieval(req, params, cfg, mgr)
	default:
		return toolError(req.ID, "unknown tool: "+params.Name)
	}
}

func handleKBList(req rpcRequest, params toolsCallParams, mgr *kb.Manager) rpcResponse {
	var args struct {
		UID string `json:"uid"`
	}
	_ = json.Unmarshal(params.Arguments, &args)
	if args.UID == "" {
		args.UID = "default"
	}

	list, err := mgr.GetUserKBs(args.UID)
	if err != nil {
		return toolError(req.ID, err.Error())
	}
	pub, _ := mgr.GetPublicKBs(args.UID)

	// 去重合并
	seen := map[int64]bool{}
	all := []model.VdbInfo{}
	for _, v := range list {
		seen[v.ID] = true
		all = append(all, v)
	}
	for _, v := range pub {
		if !seen[v.ID] {
			all = append(all, v)
		}
	}

	return toolResult(req.ID, all)
}

func handleKBSearch(req rpcRequest, params toolsCallParams, cfg *model.Config, mgr *kb.Manager) rpcResponse {
	var args struct {
		Query  string  `json:"query"`
		VdbIDs []int64 `json:"vdb_ids"`
		TopK   int     `json:"top_k"`
		UID    string  `json:"uid"`
	}
	if err := json.Unmarshal(params.Arguments, &args); err != nil {
		return toolError(req.ID, "invalid arguments: "+err.Error())
	}
	if args.Query == "" {
		return toolError(req.ID, "query 不能为空")
	}
	if args.UID == "" {
		args.UID = "default"
	}
	topK := args.TopK
	if topK <= 0 {
		topK = cfg.KB.TopK
	}

	var result string
	var err error
	if len(args.VdbIDs) > 0 {
		result, err = mgr.SearchInKBs(args.Query, args.VdbIDs, args.UID, topK, cfg.KB.ScoreThreshold)
	} else {
		result = mgr.SearchAllKBs(args.Query, args.UID, topK, cfg.KB.ScoreThreshold)
	}
	if err != nil {
		return toolError(req.ID, err.Error())
	}
	return toolResult(req.ID, result)
}

func handleKBRetrieval(req rpcRequest, params toolsCallParams, cfg *model.Config, mgr *kb.Manager) rpcResponse {
	var args struct {
		Query  string  `json:"query"`
		VdbIDs []int64 `json:"vdb_ids"`
		TopK   int     `json:"top_k"`
		UID    string  `json:"uid"`
	}
	if err := json.Unmarshal(params.Arguments, &args); err != nil {
		return toolError(req.ID, "invalid arguments: "+err.Error())
	}
	if args.Query == "" {
		return toolError(req.ID, "query 不能为空")
	}
	if args.UID == "" {
		args.UID = "default"
	}
	if !mgr.RerankAvailable() {
		return toolError(req.ID, "rerank 未配置，kb_retrieval 不可用（需设置 api.rerank_api_uri 与 api.rerank_model_name）")
	}
	topK := args.TopK
	if topK <= 0 {
		topK = cfg.KB.TopK
	}

	var chunks []model.RetrievalChunk
	var err error
	if len(args.VdbIDs) > 0 {
		chunks, err = mgr.RetrieveInKBs(args.Query, args.VdbIDs, topK, cfg.KB.ScoreThreshold)
	} else {
		chunks = mgr.RetrieveAllKBs(args.Query, args.UID, topK, cfg.KB.ScoreThreshold)
	}
	if err != nil {
		return toolError(req.ID, err.Error())
	}
	return toolResult(req.ID, chunks)
}

// toolResult 将任意值序列化为 text 内容返回。
func toolResult(id json.RawMessage, v any) rpcResponse {
	b, err := json.Marshal(v)
	if err != nil {
		return toolError(id, "marshal result: "+err.Error())
	}
	return rpcResponse{
		ID: id,
		Result: toolsCallResult{
			Content: []contentBlock{{Type: "text", Text: string(b)}},
			IsError: false,
		},
	}
}

func toolError(id json.RawMessage, msg string) rpcResponse {
	return rpcResponse{
		ID: id,
		Result: toolsCallResult{
			Content: []contentBlock{{Type: "text", Text: msg}},
			IsError: true,
		},
	}
}
