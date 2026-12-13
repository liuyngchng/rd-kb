package mcp

import (
	"net/http"

	"rd-kb/internal/auth"

	"github.com/gin-gonic/gin"
)

// GinHandler 返回 streamable HTTP 的 MCP 端点。
// 无状态 one-shot JSON-RPC：每个 POST 请求携带完整请求，返回完整响应。
// 认证由路由组上的 ApiKeyAuth 中间件完成，这里只消费中间件解析出的 uid。
func GinHandler(srv *Server) gin.HandlerFunc {
	return func(c *gin.Context) {
		id := auth.GetIdentity(c)
		uid := id.UID

		body, err := c.GetRawData()
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "读取请求体失败"})
			return
		}

		req, err := ParseRequest(body)
		if err != nil {
			resp := ParseErrorResponse(err.Error())
			writeJSON(c, http.StatusOK, resp)
			return
		}

		resp, isNotification := srv.Dispatch(c.Request.Context(), req, uid)
		if isNotification {
			c.Status(http.StatusAccepted)
			return
		}
		resp.JSONRPC = "2.0"
		writeJSON(c, http.StatusOK, resp)
	}
}

// writeJSON 以 JSON-RPC 2.0 写响应，并设置正确的 Content-Type。
func writeJSON(c *gin.Context, status int, v any) {
	c.Header("Content-Type", "application/json")
	c.JSON(status, v)
}

// Request 暴露 rpcRequest 供 stdio 复用（避免字段私有导致 cmd/mcp 重复定义）。
type Request = rpcRequest

// Response 暴露 rpcResponse 供 stdio 复用。
type Response = rpcResponse
