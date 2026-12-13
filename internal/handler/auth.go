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
// 认证顺序：
//  1. 若配置了静态 api_key（cfg.auth.api_key），仅接受该固定 key，身份走 X-UID 头（兼容旧用法，视为管理员）。
//  2. 否则按「每用户 API Key」认证：从 Authorization Bearer / X-API-Key 提取 key，
//     查 api_keys 表得到 uid 与 is_admin，绑定到连接层（写入 gin context）。
//  3. 两者都未配置则免认证，身份走 X-UID 头（默认 default，视为管理员，便于本地开发）。
func ApiKeyAuth(cfg *model.Config, metaStore store.MetaStore) gin.HandlerFunc {
	staticKey := cfg.Auth.APIKey

	return func(c *gin.Context) {
		// 静态 key 模式：仍允许 X-UID 指定身份（向后兼容，一般用于内部服务）。
		if staticKey != "" {
			provided := extractAPIKey(c)
			if provided == "" {
				c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "缺少 API Key（Authorization: Bearer <key> 或 X-API-Key: <key>）"})
				return
			}
			if provided != staticKey {
				c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "API Key 无效"})
				return
			}
			auth.SetIdentity(c, auth.Identity{UID: uidFromHeader(c), IsAdmin: true})
			c.Next()
			return
		}

		// 每用户 key 模式：解析 key → 查表 → 绑定身份。
		provided := extractAPIKey(c)
		if provided != "" {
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
			return
		}

		// 免认证：身份走 X-UID 头，视为管理员（本地/内网开发）。
		auth.SetIdentity(c, auth.Identity{UID: uidFromHeader(c), IsAdmin: true})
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

// uidFromHeader 从 X-UID 头读取身份，缺省 default。
func uidFromHeader(c *gin.Context) string {
	if v := strings.TrimSpace(c.GetHeader("X-UID")); v != "" {
		return v
	}
	return "default"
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
