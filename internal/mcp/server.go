// Package mcp 将 rd-kb 知识库检索能力暴露为 Model Context Protocol (MCP)
// server。JSON-RPC 2.0 手写实现，不引入官方 SDK，同时服务两种传输：
//
//   - stdio：由 cmd/mcp 复用本包的 Dispatch，逐行读取 stdin / 写 stdout。
//   - streamable HTTP：由主服务的 /mcp 端点调用 ServeHTTP（无状态 one-shot）。
//
// 身份（uid）在连接层绑定，不作为工具参数暴露给模型，避免越权：
//   - HTTP：API Key → uid（由 auth 中间件解析后写入 gin context）
//   - stdio：由 cmd/mcp 从环境变量/配置确定，传入 Dispatch。
package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"rd-kb/internal/kb"
	"rd-kb/internal/model"
)

const serverVersion = "1.0.0"

// mcpProtocolVersion 声明为 2025-03-26（streamable HTTP 引入版本），
// 对旧客户端（期望 2024-11-05）向下兼容：客户端会按服务端声明的版本协商。
const mcpProtocolVersion = "2025-03-26"

// Server MCP 服务核心：绑定配置与知识库管理器，处理 JSON-RPC 请求。
type Server struct {
	cfg *model.Config
	mgr *kb.Manager
}

// New 创建 MCP server。
func New(cfg *model.Config, mgr *kb.Manager) *Server {
	return &Server{cfg: cfg, mgr: mgr}
}

// ProtocolVersion 返回服务端声明的 MCP 协议版本。
func ProtocolVersion() string {
	return mcpProtocolVersion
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

// Dispatch 处理单个 JSON-RPC 请求。
// uid 为连接层已解析的身份，工具内部不再接受 uid 参数。
// 返回值：响应体；isNotification 为 true 表示无需回复（通知）。
func (s *Server) Dispatch(ctx context.Context, req rpcRequest, uid string) (rpcResponse, bool) {
	if uid == "" {
		uid = "default"
	}

	isNotification := len(req.ID) == 0 || string(req.ID) == "null"

	switch req.Method {
	case "initialize":
		return s.handleInitialize(req), false
	case "notifications/initialized":
		return rpcResponse{}, true
	case "ping":
		return rpcResponse{ID: req.ID, Result: struct{}{}}, false
	case "tools/list":
		return rpcResponse{ID: req.ID, Result: s.listTools()}, false
	case "tools/call":
		return s.handleToolsCall(ctx, req, uid), false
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

func (s *Server) handleInitialize(req rpcRequest) rpcResponse {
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

func (s *Server) listTools() map[string]any {
	tools := []toolDef{
		{
			Name:        "kb_list",
			Description: "列出当前连接身份可访问的知识库，返回 id 与 name，供后续检索时选择 vdb_ids。",
			InputSchema: inputSchema{
				Type:       "object",
				Properties: map[string]any{},
			},
		},
		{
			Name:        "kb_search",
			Description: "在知识库中检索并返回拼接后的文本上下文，供 LLM 直接引用回答。query 为查询文本；vdb_ids 指定知识库（可多个），为空则检索所有可访问知识库。",
			InputSchema: inputSchema{
				Type: "object",
				Properties: map[string]any{
					"query":   map[string]any{"type": "string", "description": "查询文本"},
					"vdb_ids": map[string]any{"type": "array", "items": map[string]any{"type": "integer"}, "description": "可选，知识库 id 列表"},
					"top_k":   map[string]any{"type": "integer", "description": "可选，返回条数"},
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
					"query":   map[string]any{"type": "string", "description": "查询文本"},
					"vdb_ids": map[string]any{"type": "array", "items": map[string]any{"type": "integer"}, "description": "可选，知识库 id 列表"},
					"top_k":   map[string]any{"type": "integer", "description": "可选，返回条数"},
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

func (s *Server) handleToolsCall(ctx context.Context, req rpcRequest, uid string) rpcResponse {
	var params toolsCallParams
	if err := json.Unmarshal(req.Params, &params); err != nil {
		return toolError(req.ID, "invalid tools/call params: "+err.Error())
	}

	switch params.Name {
	case "kb_list":
		return s.handleKBList(req, params, uid)
	case "kb_search":
		return s.handleKBSearch(req, params, uid)
	case "kb_retrieval":
		return s.handleKBRetrieval(req, params, uid)
	default:
		return toolError(req.ID, "unknown tool: "+params.Name)
	}
}

func (s *Server) handleKBList(req rpcRequest, params toolsCallParams, uid string) rpcResponse {
	_ = params
	list, err := s.mgr.ListKBs()
	if err != nil {
		return toolError(req.ID, err.Error())
	}
	if list == nil {
		list = []model.VdbInfo{}
	}
	return toolResult(req.ID, list)
}

func (s *Server) handleKBSearch(req rpcRequest, params toolsCallParams, uid string) rpcResponse {
	var args struct {
		Query  string  `json:"query"`
		VdbIDs []int64 `json:"vdb_ids"`
		TopK   int     `json:"top_k"`
	}
	if err := json.Unmarshal(params.Arguments, &args); err != nil {
		return toolError(req.ID, "invalid arguments: "+err.Error())
	}
	if args.Query == "" {
		return toolError(req.ID, "query 不能为空")
	}
	topK := args.TopK
	if topK <= 0 {
		topK = s.cfg.KB.TopK
	}

	var result string
	var err error
	if len(args.VdbIDs) > 0 {
		result, err = s.mgr.SearchInKBs(args.Query, args.VdbIDs, topK, s.cfg.KB.ScoreThreshold)
	} else {
		result = s.mgr.SearchAllKBs(args.Query, topK, s.cfg.KB.ScoreThreshold)
	}
	if err != nil {
		return toolError(req.ID, err.Error())
	}
	return toolResult(req.ID, result)
}

func (s *Server) handleKBRetrieval(req rpcRequest, params toolsCallParams, uid string) rpcResponse {
	var args struct {
		Query  string  `json:"query"`
		VdbIDs []int64 `json:"vdb_ids"`
		TopK   int     `json:"top_k"`
	}
	if err := json.Unmarshal(params.Arguments, &args); err != nil {
		return toolError(req.ID, "invalid arguments: "+err.Error())
	}
	if args.Query == "" {
		return toolError(req.ID, "query 不能为空")
	}
	if !s.mgr.RerankAvailable() {
		return toolError(req.ID, "rerank 未配置，kb_retrieval 不可用（需设置 api.rerank_api_uri 与 api.rerank_model_name）")
	}
	topK := args.TopK
	if topK <= 0 {
		topK = s.cfg.KB.TopK
	}

	var chunks []model.RetrievalChunk
	var err error
	if len(args.VdbIDs) > 0 {
		chunks, err = s.mgr.RetrieveInKBs(args.Query, args.VdbIDs, topK, s.cfg.KB.ScoreThreshold)
	} else {
		chunks = s.mgr.RetrieveAllKBs(args.Query, topK, s.cfg.KB.ScoreThreshold)
	}
	if err != nil {
		return toolError(req.ID, err.Error())
	}
	return toolResult(req.ID, chunks)
}

// ── 响应构造 ───────────────────────────────────────────────────────────────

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
			Content: []contentBlock{{Type: "text", Text: strings.TrimSpace(msg)}},
			IsError: true,
		},
	}
}

// ParseRequest 反序列化一行 JSON-RPC 请求，供 stdio / HTTP 复用。
func ParseRequest(data []byte) (rpcRequest, error) {
	var req rpcRequest
	if err := json.Unmarshal(data, &req); err != nil {
		return req, err
	}
	return req, nil
}

// MarshalResponse 序列化响应，供 stdio 写入一行。
func MarshalResponse(resp rpcResponse) ([]byte, error) {
	return json.Marshal(resp)
}

// ParseErrorResponse 构造一个 JSON-RPC 解析错误响应。
func ParseErrorResponse(msg string) rpcResponse {
	return rpcResponse{
		JSONRPC: "2.0",
		Error:   &rpcError{Code: -32700, Message: fmt.Sprintf("parse error: %s", msg)},
	}
}
