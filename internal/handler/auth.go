package handler

import (
	"net/http"
	"strings"

	"rd-kb/internal/model"

	"github.com/gin-gonic/gin"
)

// ApiKeyAuth 返回 API Key 认证中间件。
// 配置了 api_key 时强制校验；未配置则放行（本地/内网免认证）。
func ApiKeyAuth(cfg *model.Config) gin.HandlerFunc {
	key := cfg.Auth.APIKey
	if key == "" {
		return func(c *gin.Context) { c.Next() }
	}

	return func(c *gin.Context) {
		provided := extractAPIKey(c)
		if provided == "" {
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "缺少 API Key（Authorization: Bearer <key> 或 X-API-Key: <key>）"})
			return
		}
		if provided != key {
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "API Key 无效"})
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
