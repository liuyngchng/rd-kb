// Package auth 的会话部分：内存 Session 存储 + 网页登录中间件。
//
// Session 只用于网页后台（浏览器），与 MCP / API 使用的 sk- key 完全分离，
// 吊销 key 不影响网页登录。会话存内存，服务重启后需重新登录（后台属运维界面，可接受）。
package auth

import (
	"crypto/rand"
	"encoding/hex"
	"net/http"
	"strings"
	"sync"
	"time"

	"rd-kb/internal/model"

	"github.com/gin-gonic/gin"
)

// SessionCookieName 网页会话 Cookie 名。
const SessionCookieName = "rdkb_session"

// sessionTTL 会话有效期。
const sessionTTL = 7 * 24 * time.Hour

// Session 一条已登录会话。
type Session struct {
	Token    string
	UID      string
	Username string
	Role     string // model.RoleAdmin | model.RoleUser
	Expires  time.Time
}

// SessionStore 内存会话存储（并发安全，惰性清理过期项）。
type SessionStore struct {
	mu   sync.Mutex
	data map[string]*Session
}

// NewSessionStore 创建会话存储。
func NewSessionStore() *SessionStore {
	return &SessionStore{data: make(map[string]*Session)}
}

// Create 为用户创建会话，返回 session token。
func (s *SessionStore) Create(uid, username, role string) (string, error) {
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	token := hex.EncodeToString(buf)

	s.mu.Lock()
	defer s.mu.Unlock()
	s.data[token] = &Session{
		Token:    token,
		UID:      uid,
		Username: username,
		Role:     role,
		Expires:  time.Now().Add(sessionTTL),
	}
	return token, nil
}

// Get 按 token 查询会话；不存在或已过期返回 nil,false，并惰性删除过期项。
func (s *SessionStore) Get(token string) (*Session, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	sess, ok := s.data[token]
	if !ok {
		return nil, false
	}
	if time.Now().After(sess.Expires) {
		delete(s.data, token)
		return nil, false
	}
	return sess, true
}

// Delete 删除会话（登出）。
func (s *SessionStore) Delete(token string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.data, token)
}

// SetCookie 向响应写入会话 Cookie（HttpOnly，SameSite=Lax）。
func SetSessionCookie(c *gin.Context, token string) {
	http.SetCookie(c.Writer, &http.Cookie{
		Name:     SessionCookieName,
		Value:    token,
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   int(sessionTTL.Seconds()),
	})
}

// ClearSessionCookie 清除会话 Cookie。
func ClearSessionCookie(c *gin.Context) {
	http.SetCookie(c.Writer, &http.Cookie{
		Name:     SessionCookieName,
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   -1,
	})
}

// extractSessionToken 从 Cookie 提取会话 token。
func extractSessionToken(c *gin.Context) string {
	cookie, err := c.Cookie(SessionCookieName)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(cookie)
}

// SessionAuth 返回网页会话认证中间件。
// 校验 Cookie 中的 session，将身份（uid + 是否管理员）写入 gin context；未登录返回 401。
func SessionAuth(sessions *SessionStore) gin.HandlerFunc {
	return func(c *gin.Context) {
		token := extractSessionToken(c)
		sess, ok := sessions.Get(token)
		if !ok {
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "未登录或会话已过期"})
			return
		}
		SetIdentity(c, Identity{
			UID:     sess.UID,
			IsAdmin: sess.Role == model.RoleAdmin,
		})
		c.Next()
	}
}
