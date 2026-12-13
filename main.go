package main

import (
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"rd-kb/internal/config"
	"rd-kb/internal/handler"
	"rd-kb/internal/kb"
	"rd-kb/internal/logger"
	mcpsrv "rd-kb/internal/mcp"
	"rd-kb/internal/store"

	"github.com/gin-gonic/gin"
)

func main() {
	cfg, err := config.Load("cfg.yml")
	if err != nil {
		fmt.Fprintf(os.Stderr, "加载配置文件失败: %v\n", err)
		os.Exit(1)
	}

	if err := logger.Init(cfg.Server.Debug); err != nil {
		fmt.Fprintf(os.Stderr, "初始化日志失败: %v\n", err)
		os.Exit(1)
	}

	// 元数据存储（SQLite 或 MySQL）
	var metaStore store.MetaStore
	switch cfg.Store.Backend {
	case "mysql":
		if cfg.MySQL.DSN == "" {
			fmt.Fprintf(os.Stderr, "错误: store.backend=mysql 但 mysql.dsn 为空\n")
			os.Exit(1)
		}
		ms, err := store.NewMySQLStore(cfg.MySQL.DSN)
		if err != nil {
			slog.Error("main_mysql_init_failed", "error", err)
			os.Exit(1)
		}
		metaStore = ms
	default:
		ss, err := store.NewSQLiteStore("cfg.db")
		if err != nil {
			slog.Error("main_sqlite_init_failed", "error", err)
			os.Exit(1)
		}
		metaStore = ss
	}
	defer metaStore.Close()

	// 文件存储：单例本地文件系统；后续如需 S3 可在此扩展
	fileStore := kb.NewLocalFileStore()

	// 知识库管理器（不启用集群 Redis 锁，传 nil）
	kbManager := kb.NewManagerWithStore(cfg, metaStore, fileStore, nil)

	// 启动后台文档处理 worker
	go kbManager.StartFileWorker()

	h := handler.NewVdbHandler(cfg, kbManager, metaStore)

	if !cfg.Server.Debug {
		gin.SetMode(gin.ReleaseMode)
	}
	r := gin.New()
	r.Use(logger.GinLogger(), gin.Recovery())

	r.GET("/health", func(c *gin.Context) {
		c.JSON(200, gin.H{"status": "ok"})
	})

	api := r.Group("/api/v1")
	api.Use(handler.ApiKeyAuth(cfg, metaStore))
	{
		// 只读（所有认证用户可用）
		api.GET("/vdb", h.List)
		api.GET("/vdb/files", h.FileList)
		api.GET("/vdb/file/progress", h.ProcessInfo)
		api.GET("/vdb/file/chunks", h.Chunks)
		api.GET("/vdb/file/download", h.Download)
		api.POST("/vdb/search", h.Search)
		api.POST("/vdb/retrieval", h.Retrieval)

		// 管理操作（仅管理员 key）
		admin := api.Group("")
		admin.Use(handler.AdminOnly())
		{
			admin.POST("/vdb", h.Create)
			admin.DELETE("/vdb", h.Delete)
			admin.POST("/vdb/upload", h.Upload)
			admin.DELETE("/vdb/file", h.FileDelete)
		}
	}

	// MCP streamable HTTP 端点：认证同样走 API Key（每用户 key），身份绑定到连接层。
	mcpGroup := r.Group("")
	mcpGroup.Use(handler.ApiKeyAuth(cfg, metaStore))
	{
		mcpGroup.POST("/mcp", mcpsrv.GinHandler(mcpsrv.New(cfg, kbManager)))
	}

	// 优雅退出
	go func() {
		sigCh := make(chan os.Signal, 1)
		signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
		<-sigCh
		slog.Info("main_shutting_down")
		kbManager.StopFileWorker()
		os.Exit(0)
	}()

	addr := fmt.Sprintf(":%d", cfg.Server.Port)
	slog.Info("main_server_started", "addr", addr, "url", fmt.Sprintf("http://localhost%s", addr))
	if err := r.Run(addr); err != nil {
		slog.Error("main_server_start_failed", "error", err)
		os.Exit(1)
	}
}
