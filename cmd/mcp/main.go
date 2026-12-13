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
//	      "env": { "RD_KB_CFG": "/path/to/cfg.yml", "RD_KB_UID": "alice" }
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
//
// 身份由 RD_KB_UID 环境变量绑定（默认 default），不暴露给模型。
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
	mcpsrv "rd-kb/internal/mcp"
	"rd-kb/internal/model"
	"rd-kb/internal/store"
)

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

	uid := os.Getenv("RD_KB_UID")
	if uid == "" {
		uid = "default"
	}

	slog.Info("rd-kb mcp server starting", "protocolVersion", mcpsrv.ProtocolVersion(), "uid", uid)

	srv := mcpsrv.New(cfg, mgr)
	if err := serve(ctx, os.Stdin, os.Stdout, srv, uid); err != nil && !errors.Is(err, io.EOF) {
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

// initKB 加载配置并构建 kb.Manager。配置文件路径由环境变量 RD_KB_CFG 指定，默认 data/cfg.yml。
func initKB() (*model.Config, *kb.Manager, func(), error) {
	cfgPath := os.Getenv("RD_KB_CFG")
	if cfgPath == "" {
		cfgPath = "data/cfg.yml"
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
		ss, err := store.NewSQLiteStore("data/cfg.db")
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

// serve 逐行读取 stdin 的 JSON-RPC 请求，交给核心 dispatch，结果写 stdout。
func serve(ctx context.Context, in io.Reader, out io.Writer, srv *mcpsrv.Server, uid string) error {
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

		req, err := mcpsrv.ParseRequest(line)
		if err != nil {
			resp := mcpsrv.ParseErrorResponse(err.Error())
			writeLine(enc, resp)
			continue
		}

		resp, isNotification := srv.Dispatch(ctx, req, uid)
		if isNotification {
			continue
		}
		resp.JSONRPC = "2.0"
		writeLine(enc, resp)
	}

	if err := scanner.Err(); err != nil {
		return fmt.Errorf("read stdin: %w", err)
	}
	return nil
}

func writeLine(enc *json.Encoder, resp mcpsrv.Response) {
	if err := enc.Encode(resp); err != nil {
		slog.Warn("write response failed", "error", err)
	}
}
