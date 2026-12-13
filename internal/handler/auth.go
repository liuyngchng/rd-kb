package handler

import (
	"log/slog"
	"net/http"
	"strings"

	"rd-kb/internal/auth"
	"rd-kb/internal/model"
	"rd-kb/internal/store"

	"github.com/gin-gonic/gin"
)

// ApiKeyAuth 返回 API Key 认证中间件。
//
// 所有 /api/v1 与 /mcp 请求必须携带合法 API Key（数据库 api_keys 表中的未吊销 key），
// 从 Authorization Bearer / X-API-Key 提取 key，查表得到 uid 与 is_admin 绑定到连接层。
// 未携带或 key 无效一律 401，无免认证兜底。
func ApiKeyAuth(_ *model.Config, metaStore store.MetaStore) gin.HandlerFunc {
	return func(c *gin.Context) {
		provided := extractAPIKey(c)
		if provided == "" {
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "缺少 API Key（Authorization: Bearer <key> 或 X-API-Key: <key>）"})
			return
		}

		keyInfo, err := metaStore.GetAPIKeyByHash(auth.Hash(provided))
		if err != nil {
			slog.Error("auth_api_key_lookup_failed", "error", err)
			c.AbortWithStatusJSON(http.StatusInternalServerError, gin.H{"error": "认证服务内部错误"})
			return
		}
		if keyInfo == nil || keyInfo.Revoked {
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "API Key 无效"})
			return
		}

		auth.SetIdentity(c, auth.Identity{UID: keyInfo.UID, IsAdmin: keyInfo.IsAdmin})
		c.Next()
	}
}

// AdminOnly 返回「仅管理员可访问」的中间件，需在 ApiKeyAuth 之后使用。
func AdminOnly() gin.HandlerFunc {
	return func(c *gin.Context) {
		id := auth.GetIdentity(c)
		if !id.IsAdmin {
			c.AbortWithStatusJSON(http.StatusForbidden, gin.H{"error": "需要管理员 API Key"})
			return
		}
		c.Next()
	}
}

// extractAPIKey 从 Authorization: Bearer 或 X-API-Key 请求头提取 key。
func extractAPIKey(c *gin.Context) string {
	if h := strings.TrimSpace(c.GetHeader("Authorization")); h != "" {
		if strings.HasPrefix(strings.ToLower(h), "bearer ") {
			return strings.TrimSpace(h[len("bearer "):])
		}
	}
	return strings.TrimSpace(c.GetHeader("X-API-Key"))
}
