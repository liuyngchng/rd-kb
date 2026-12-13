package auth

import "github.com/gin-gonic/gin"

// UIDContextKey 在 gin context 中携带连接层身份的 key。
const UIDContextKey = "auth.uid"

// IsAdminContextKey 在 gin context 中携带「是否管理员」的 key。
const IsAdminContextKey = "auth.is_admin"

// Identity 连接层身份。
type Identity struct {
	UID     string
	IsAdmin bool
}

// SetIdentity 将连接层身份写入 gin context。
func SetIdentity(c *gin.Context, id Identity) {
	c.Set(UIDContextKey, id.UID)
	c.Set(IsAdminContextKey, id.IsAdmin)
}

// GetIdentity 从 gin context 读取连接层身份；未设置返回零值。
func GetIdentity(c *gin.Context) Identity {
	uid, _ := c.Get(UIDContextKey)
	uidStr, _ := uid.(string)

	isAdmin, _ := c.Get(IsAdminContextKey)
	isAdminBool, _ := isAdmin.(bool)

	return Identity{UID: uidStr, IsAdmin: isAdminBool}
}
