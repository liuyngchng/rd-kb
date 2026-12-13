package main

import (
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"

	"rd-kb/internal/auth"
	"rd-kb/internal/bootstrap"
	"rd-kb/internal/config"
	"rd-kb/internal/handler"
	"rd-kb/internal/kb"
	"rd-kb/internal/logger"
	mcpsrv "rd-kb/internal/mcp"
	"rd-kb/internal/store"
	"rd-kb/internal/webui"

	"github.com/gin-gonic/gin"
)

func main() {
	cfg, err := config.Load("data/cfg.yml")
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
		ss, err := store.NewSQLiteStore("data/cfg.db")
		if err != nil {
			slog.Error("main_sqlite_init_failed", "error", err)
			os.Exit(1)
		}
		metaStore = ss
	}
	defer metaStore.Close()

	// 内置 admin 账户引导：首次启动生成随机密码，2 小时内需登录改密。
	if err := bootstrap.EnsureAdmin(metaStore); err != nil {
		slog.Error("main_bootstrap_admin_failed", "error", err)
		os.Exit(1)
	}

	// 文件存储：单例本地文件系统；后续如需 S3 可在此扩展
	fileStore := kb.NewLocalFileStore()

	// 知识库管理器（不启用集群 Redis 锁，传 nil）
	kbManager := kb.NewManagerWithStore(cfg, metaStore, fileStore, nil)

	// 启动后台文档处理 worker
	go kbManager.StartFileWorker()

	h := handler.NewVdbHandler(cfg, kbManager, metaStore)

	// 网页会话存储 + 后台 handler
	sessions := auth.NewSessionStore()

	// API Key 加密密钥：优先用 cfg.yml 里的，没有则自动生成并提示写入。
	var encKey []byte
	if cfg.Auth.EncryptionKey != "" {
		k, err := auth.DecodeEncryptionKey(cfg.Auth.EncryptionKey)
		if err != nil {
			slog.Error("main_invalid_encryption_key", "error", err)
			os.Exit(1)
		}
		encKey = k
	} else {
		hexKey, err := auth.NewEncryptionKey()
		if err != nil {
			slog.Error("main_generate_encryption_key_failed", "error", err)
			os.Exit(1)
		}
		encKey, _ = auth.DecodeEncryptionKey(hexKey)
		slog.Warn("main_auto_generated_encryption_key",
			"note", "cfg.yml 未配置 auth.encryption_key，已自动生成临时密钥；请写入配置持久化，否则重启后历史 key 无法解密",
			"auth.encryption_key", hexKey,
		)
	}

	web := handler.NewWebHandler(cfg, metaStore, sessions, encKey)

	if !cfg.Server.Debug {
		gin.SetMode(gin.ReleaseMode)
	}
	r := gin.New()
	r.Use(logger.GinLogger(), gin.Recovery())

	r.GET("/health", func(c *gin.Context) {
		c.JSON(200, gin.H{"status": "ok"})
	})

	// 静态资源（css/js/fonts）
	staticFS := webui.StaticFS()
	r.StaticFS("/static", staticFS)

	// 页面入口：干净路径，不带 /static 和 .html
	r.GET("/login", servePage("login.html"))
	r.GET("/", servePage("index.html"))

	// ============================================================
	// 网页后台 API（Session Cookie 认证）
	// ============================================================
	webAPI := r.Group("/api/web")
	{
		webAPI.POST("/login", web.Login)
		webAPI.GET("/info", web.Info)

		// 以下需登录
		authed := webAPI.Group("")
		authed.Use(auth.SessionAuth(sessions))
		{
			authed.POST("/logout", web.Logout)
			authed.GET("/me", web.Me)
			authed.POST("/change-password", web.ChangePassword)

			// 用户自己的 API Key
			authed.GET("/keys", web.ListKeys)
			authed.POST("/keys", web.CreateKey)
			authed.GET("/keys/:id/reveal", web.RevealKey)
			authed.DELETE("/keys/:id", web.RevokeKey)
			authed.POST("/mcp-config", web.McpConfig)

			// 用户管理（仅管理员）
			adminGroup := authed.Group("")
			adminGroup.Use(handler.AdminOnly())
			{
				adminGroup.GET("/users", web.ListUsers)
				adminGroup.POST("/users", web.CreateUser)
				adminGroup.PATCH("/users/:id", web.UpdateUserRole)
				adminGroup.DELETE("/users/:id", web.DeleteUser)
			}
		}
	}

	api := r.Group("/api/v1")
	api.Use(logger.AccessLogger())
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
	mcpGroup.Use(logger.AccessLogger())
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

	// 是否启用 HTTPS：证书文件存在（Docker 镜像内置）则走 HTTPS，否则 HTTP（本地开发）。
	// 证书路径固定，不进 cfg.yml。
	if fileExists(tlsCertPath) && fileExists(tlsKeyPath) {
		scheme := "https"
		slog.Info("main_server_started", "addr", addr, "url", fmt.Sprintf("%s://localhost%s", scheme, addr))
		if err := r.RunTLS(addr, tlsCertPath, tlsKeyPath); err != nil {
			slog.Error("main_server_start_failed", "error", err)
			os.Exit(1)
		}
		return
	}

	scheme := "http"
	slog.Info("main_server_started", "addr", addr, "url", fmt.Sprintf("%s://localhost%s", scheme, addr))
	if err := r.Run(addr); err != nil {
		slog.Error("main_server_start_failed", "error", err)
		os.Exit(1)
	}
}

// TLS 证书路径：Docker 镜像内置（build.sh 生成并打进镜像），本地不存在则走 HTTP。
const (
	tlsCertPath = "/opt/rd-kb/certs/server.crt"
	tlsKeyPath  = "/opt/rd-kb/certs/server.key"
)

// fileExists 判断文件是否存在且非目录。
func fileExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}

// servePage 返回嵌入的 HTML 页面，用于干净的入口路径（/login、/）。
func servePage(name string) gin.HandlerFunc {
	return func(c *gin.Context) {
		content, err := webui.Page(name)
		if err != nil {
			c.String(http.StatusNotFound, "页面不存在")
			return
		}
		c.Data(http.StatusOK, "text/html; charset=utf-8", content)
	}
}
