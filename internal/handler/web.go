// 网页后台 handler：登录 / 会话 / 用户管理 / API Key 自助签发 / MCP 配置下载。
//
// 网页会话与 MCP 用的 sk- key 分离：Session Cookie 只用于浏览器后台，
// 撤销 key 不影响网页登录。身份（uid = username）沿用连接层 Identity 模型。
package handler

import (
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"strings"

	"rd-kb/internal/auth"
	"rd-kb/internal/bootstrap"
	"rd-kb/internal/model"
	"rd-kb/internal/store"

	"github.com/gin-gonic/gin"
)

// WebHandler 网页后台处理器。
type WebHandler struct {
	cfg      *model.Config
	store    store.MetaStore
	sessions *auth.SessionStore
	encKey   []byte // AES-256 密钥，用于加解密 API Key 明文
}

// NewWebHandler 创建网页后台处理器。
func NewWebHandler(cfg *model.Config, metaStore store.MetaStore, sessions *auth.SessionStore, encKey []byte) *WebHandler {
	return &WebHandler{cfg: cfg, store: metaStore, sessions: sessions, encKey: encKey}
}

// currentUser 返回当前会话用户；未登录返回 nil。
func (h *WebHandler) currentUser(c *gin.Context) *model.User {
	id := auth.GetIdentity(c)
	if id.UID == "" {
		return nil
	}
	u, _ := h.store.GetUserByUsername(id.UID)
	return u
}

// requireAdmin 校验当前会话是管理员，否则中止请求。
func (h *WebHandler) requireAdmin(c *gin.Context) bool {
	id := auth.GetIdentity(c)
	if !id.IsAdmin {
		c.JSON(http.StatusForbidden, gin.H{"error": "需要管理员权限"})
		return false
	}
	return true
}

// ============================================================
// 登录 / 会话
// ============================================================

// Info GET /api/web/info 公开信息（无需登录）。
func (h *WebHandler) Info(c *gin.Context) {
	c.JSON(http.StatusOK, gin.H{"name": "rd-kb"})
}

// Login POST /api/web/login
func (h *WebHandler) Login(c *gin.Context) {
	var req model.LoginRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "参数错误"})
		return
	}
	req.Username = strings.TrimSpace(req.Username)
	if req.Username == "" || req.Password == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "用户名和密码不能为空"})
		return
	}

	u, err := h.store.GetUserByUsername(req.Username)
	if err != nil {
		slog.Error("web_login_lookup_failed", "username", req.Username, "error", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "登录服务内部错误"})
		return
	}
	if u == nil || !auth.VerifyPassword(u.PasswordHash, req.Password) {
		slog.Warn("web_login_failed", "username", req.Username)
		c.JSON(http.StatusUnauthorized, gin.H{"error": "用户名或密码错误"})
		return
	}
	if u.MustChangePwd && bootstrap.InitialPasswordExpired(u) {
		slog.Warn("web_login_initial_password_expired", "username", req.Username)
		c.JSON(http.StatusForbidden, gin.H{
			"error": "初始密码已过期，请联系管理员重置密码（rd-kb-admin user reset）",
		})
		return
	}

	token, err := h.sessions.Create(u.Username, u.Username, u.Role)
	if err != nil {
		slog.Error("web_login_session_create_failed", "username", req.Username, "error", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "创建会话失败"})
		return
	}
	auth.SetSessionCookie(c, token)

	slog.Info("web_login_success", "username", u.Username, "role", u.Role)
	c.JSON(http.StatusOK, gin.H{
		"username":           u.Username,
		"role":               u.Role,
		"must_change_pwd":    u.MustChangePwd,
		"initial_pwd_expired": u.MustChangePwd && bootstrap.InitialPasswordExpired(u),
	})
}

// Logout POST /api/web/logout
func (h *WebHandler) Logout(c *gin.Context) {
	if token := sessionToken(c); token != "" {
		h.sessions.Delete(token)
	}
	auth.ClearSessionCookie(c)
	c.JSON(http.StatusOK, gin.H{"status": "ok"})
}

// Me GET /api/web/me
func (h *WebHandler) Me(c *gin.Context) {
	id := auth.GetIdentity(c)
	u, err := h.store.GetUserByUsername(id.UID)
	if err != nil || u == nil {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "未登录"})
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"username":           u.Username,
		"role":               u.Role,
		"must_change_pwd":    u.MustChangePwd,
		"initial_pwd_expired": u.MustChangePwd && bootstrap.InitialPasswordExpired(u),
	})
}

// ChangePassword POST /api/web/change-password
// 首次强制改密时 old_password 可为空；否则需校验旧密码。
func (h *WebHandler) ChangePassword(c *gin.Context) {
	id := auth.GetIdentity(c)
	u, err := h.store.GetUserByUsername(id.UID)
	if err != nil || u == nil {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "未登录"})
		return
	}

	var req model.ChangePasswordRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "参数错误"})
		return
	}
	if len(req.NewPassword) < 8 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "新密码至少 8 位"})
		return
	}

	// 非强制改密时，必须校验旧密码
	if !u.MustChangePwd {
		if req.OldPassword == "" || !auth.VerifyPassword(u.PasswordHash, req.OldPassword) {
			c.JSON(http.StatusUnauthorized, gin.H{"error": "当前密码错误"})
			return
		}
	}

	hash, err := auth.HashPassword(req.NewPassword)
	if err != nil {
		slog.Error("web_change_password_hash_failed", "username", u.Username, "error", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "密码加密失败"})
		return
	}
	if err := h.store.UpdateUserPassword(u.ID, hash); err != nil {
		slog.Error("web_change_password_update_failed", "username", u.Username, "error", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "更新密码失败"})
		return
	}

	slog.Info("web_change_password_success", "username", u.Username)
	c.JSON(http.StatusOK, gin.H{"status": "ok"})
}

// ============================================================
// 用户管理（仅管理员）
// ============================================================

// ListUsers GET /api/web/users
func (h *WebHandler) ListUsers(c *gin.Context) {
	if !h.requireAdmin(c) {
		return
	}
	users, err := h.store.ListUsers()
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	if users == nil {
		users = []model.User{}
	}
	// 脱敏：不返回密码哈希
	out := make([]gin.H, 0, len(users))
	for _, u := range users {
		out = append(out, gin.H{
			"id":                 u.ID,
			"username":           u.Username,
			"role":               u.Role,
			"must_change_pwd":    u.MustChangePwd,
			"initial_pwd_expired": u.MustChangePwd && bootstrap.InitialPasswordExpired(&u),
			"created_at":         u.CreatedAt,
		})
	}
	c.JSON(http.StatusOK, gin.H{"data": out})
}

// CreateUser POST /api/web/users
func (h *WebHandler) CreateUser(c *gin.Context) {
	if !h.requireAdmin(c) {
		return
	}
	var req model.CreateUserRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "参数错误"})
		return
	}
	req.Username = strings.TrimSpace(req.Username)
	if req.Username == "" || req.Password == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "用户名和密码不能为空"})
		return
	}
	if len(req.Password) < 8 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "密码至少 8 位"})
		return
	}
	role := req.Role
	if role == "" {
		role = model.RoleUser
	}
	if role != model.RoleAdmin && role != model.RoleUser {
		c.JSON(http.StatusBadRequest, gin.H{"error": "角色只能是 admin 或 user"})
		return
	}

	existing, err := h.store.GetUserByUsername(req.Username)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	if existing != nil {
		c.JSON(http.StatusConflict, gin.H{"error": "用户名已存在"})
		return
	}

	hash, err := auth.HashPassword(req.Password)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "密码加密失败"})
		return
	}
	// admin 创建的用户不强制改密，正常登录即可使用。
	u := &model.User{
		Username:     req.Username,
		PasswordHash: hash,
		Role:         role,
	}
	if _, err := h.store.CreateUser(u); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	slog.Info("web_user_created", "username", u.Username, "role", role)
	c.JSON(http.StatusOK, gin.H{"status": "ok", "id": u.ID})
}

// UpdateUserRole PATCH /api/web/users/:id
func (h *WebHandler) UpdateUserRole(c *gin.Context) {
	if !h.requireAdmin(c) {
		return
	}
	id := parseID(c.Param("id"))
	if id == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的用户 ID"})
		return
	}
	var req struct {
		Role string `json:"role" binding:"required"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "参数错误"})
		return
	}
	if req.Role != model.RoleAdmin && req.Role != model.RoleUser {
		c.JSON(http.StatusBadRequest, gin.H{"error": "角色只能是 admin 或 user"})
		return
	}

	target, err := h.store.GetUserByID(id)
	if err != nil || target == nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "用户不存在"})
		return
	}
	// 不允许删除最后一个管理员的权限（防锁死）
	if target.Username == bootstrap.AdminUsername && req.Role != model.RoleAdmin {
		c.JSON(http.StatusBadRequest, gin.H{"error": "不能移除内置 admin 的管理员角色"})
		return
	}

	if err := h.store.UpdateUserRole(id, req.Role); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	slog.Info("web_user_role_updated", "user_id", id, "role", req.Role)
	c.JSON(http.StatusOK, gin.H{"status": "ok"})
}

// DeleteUser DELETE /api/web/users/:id
func (h *WebHandler) DeleteUser(c *gin.Context) {
	if !h.requireAdmin(c) {
		return
	}
	id := parseID(c.Param("id"))
	if id == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的用户 ID"})
		return
	}

	target, err := h.store.GetUserByID(id)
	if err != nil || target == nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "用户不存在"})
		return
	}
	if target.Username == bootstrap.AdminUsername {
		c.JSON(http.StatusBadRequest, gin.H{"error": "不能删除内置 admin 账户"})
		return
	}
	if target.Username == auth.GetIdentity(c).UID {
		c.JSON(http.StatusBadRequest, gin.H{"error": "不能删除自己"})
		return
	}

	if err := h.store.DeleteUser(id); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	slog.Info("web_user_deleted", "user_id", id, "username", target.Username)
	c.JSON(http.StatusOK, gin.H{"status": "ok"})
}

// ============================================================
// API Key 自助签发
// ============================================================

// ListKeys GET /api/web/keys
func (h *WebHandler) ListKeys(c *gin.Context) {
	uid := auth.GetIdentity(c).UID
	keys, err := h.store.ListAPIKeys(uid)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	if keys == nil {
		keys = []model.APIKey{}
	}
	c.JSON(http.StatusOK, gin.H{"data": keys})
}

// CreateKey POST /api/web/keys
func (h *WebHandler) CreateKey(c *gin.Context) {
	uid := auth.GetIdentity(c).UID
	var req model.CreateKeyRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "参数错误"})
		return
	}
	req.Name = strings.TrimSpace(req.Name)

	plain, hash, err := auth.GenerateKey()
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "生成 key 失败"})
		return
	}

	encrypted, err := auth.EncryptKey(plain, h.encKey)
	if err != nil {
		slog.Error("web_api_key_encrypt_failed", "uid", uid, "error", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "加密 key 失败"})
		return
	}

	// 用户在网页签发的 key 都是普通 key（只能检索），不给管理权限。
	key := &model.APIKey{
		UID:          uid,
		Name:         req.Name,
		KeyHash:      hash,
		KeyEncrypted: encrypted,
		KeyPrefix:    auth.Prefix(plain),
		IsAdmin:      false,
	}
	id, err := h.store.CreateAPIKey(key)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	slog.Info("web_api_key_created", "uid", uid, "key_id", id, "name", req.Name)
	c.JSON(http.StatusOK, gin.H{
		"id":         id,
		"name":       req.Name,
		"key_prefix": key.KeyPrefix,
		"api_key":    plain,
		"note":       "已加密存储，可随时在列表中点击眼睛图标查看",
	})
}

// RevealKey GET /api/web/keys/:id/reveal 返回 API Key 明文（从密文解密）。
func (h *WebHandler) RevealKey(c *gin.Context) {
	uid := auth.GetIdentity(c).UID
	id := parseID(c.Param("id"))
	if id == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的 key ID"})
		return
	}

	key, err := h.store.GetAPIKeyByID(id)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	if key == nil || key.UID != uid {
		c.JSON(http.StatusNotFound, gin.H{"error": "Key 不存在"})
		return
	}

	plain, err := auth.DecryptKey(key.KeyEncrypted, h.encKey)
	if err != nil {
		slog.Error("web_api_key_decrypt_failed", "uid", uid, "key_id", id, "error", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "解密失败，可能加密密钥已变更"})
		return
	}

	c.JSON(http.StatusOK, gin.H{"api_key": plain})
}

// RevokeKey DELETE /api/web/keys/:id
func (h *WebHandler) RevokeKey(c *gin.Context) {
	uid := auth.GetIdentity(c).UID
	id := parseID(c.Param("id"))
	if id == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的 key ID"})
		return
	}
	if err := h.store.RevokeAPIKey(id, uid); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	slog.Info("web_api_key_revoked", "uid", uid, "key_id", id)
	c.JSON(http.StatusOK, gin.H{"status": "ok"})
}

// ============================================================
// MCP 配置下载
// ============================================================

// McpConfig POST /api/web/mcp-config
// 生成可直接导入各智能体客户端的 MCP streamable HTTP 配置 JSON。
// 明文 key 只在签发时返回一次、数据库只存哈希，因此这里要求显式传入明文
// 以生成完整配置：刚创建 key 时前端持有明文，可立即下载；历史 key 需粘贴明文。
type mcpConfigRequest struct {
	KeyID  int64  `json:"key_id"`  // 可选，用于标识用的 key
	APIKey string `json:"api_key"` // 明文 key，用于生成完整 Authorization 头
}

func (h *WebHandler) McpConfig(c *gin.Context) {
	uid := auth.GetIdentity(c).UID

	var req mcpConfigRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "参数错误"})
		return
	}
	req.APIKey = strings.TrimSpace(req.APIKey)
	if req.APIKey == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "api_key 不能为空（明文 key 仅签发时显示，请粘贴）"})
		return
	}

	// 校验 key 属于当前用户且未撤销
	info, err := h.store.GetAPIKeyByHash(auth.Hash(req.APIKey))
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	if info == nil || info.UID != uid || info.Revoked {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "API Key 无效或已被吊销"})
		return
	}

	baseURL := h.baseURLFromRequest(c)
	mcpURL := baseURL + "/mcp"

	cfg := map[string]any{
		"mcpServers": map[string]any{
			"rd-kb": map[string]any{
				"type": "http",
				"url":  mcpURL,
				"headers": map[string]string{
					"Authorization": "Bearer " + req.APIKey,
				},
			},
		},
	}

	c.Header("Content-Type", "application/json; charset=utf-8")
	c.Header("Content-Disposition", `attachment; filename="rd-kb-mcp-config.json"`)
	c.JSON(http.StatusOK, cfg)
}

// ============================================================
// 辅助
// ============================================================

// sessionToken 提取当前请求的 session token。
func sessionToken(c *gin.Context) string {
	cookie, err := c.Cookie(auth.SessionCookieName)
	if err != nil {
		return ""
	}
	return cookie
}

// parseID 解析路径参数为 int64。
func parseID(s string) int64 {
	n, _ := strconv.ParseInt(s, 10, 64)
	return n
}

// baseURLFromRequest 根据请求推断服务基地址。
// 优先 X-Forwarded-Proto/Host（反代场景），其次请求 TLS 状态。
// Docker HTTPS 部署时请求本身走 TLS，c.Request.TLS 非空，MCP 配置 URL 即 https。
func (h *WebHandler) baseURLFromRequest(c *gin.Context) string {
	scheme := "http"
	if c.GetHeader("X-Forwarded-Proto") != "" {
		scheme = c.GetHeader("X-Forwarded-Proto")
	} else if c.Request.TLS != nil {
		scheme = "https"
	}
	host := c.GetHeader("X-Forwarded-Host")
	if host == "" {
		host = c.Request.Host
	}
	return fmt.Sprintf("%s://%s", scheme, host)
}
