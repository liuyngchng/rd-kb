// Package bootstrap 负责内置 admin 账户的初始化。
//
// 首次启动时若 users 表中无 admin 用户，则创建 admin 并生成随机初始密码。
// 初始密码打印到控制台日志，且设置 2 小时有效期：到期未改密则禁止登录。
// 若重启时 admin 已存在，则不改写其密码。
package bootstrap

import (
	"fmt"
	"log/slog"
	"time"

	"rd-kb/internal/auth"
	"rd-kb/internal/model"
	"rd-kb/internal/store"
)

// AdminUsername 内置管理员用户名。
const AdminUsername = "admin"

// initialPasswordTTL 初始密码有效期（2 小时）。
const initialPasswordTTL = 2 * time.Hour

// EnsureAdmin 确保存在内置 admin 账户。
// 返回 (初始密码, 是否本次新建)。若 admin 已存在或为非初始密码，返回空字符串。
func EnsureAdmin(metaStore store.MetaStore) error {
	admin, err := metaStore.GetUserByUsername(AdminUsername)
	if err != nil {
		return fmt.Errorf("查询 admin 账户失败: %w", err)
	}

	if admin != nil {
		// 已存在：不改写密码。若其初始密码已过期，登录时会拒绝，需用 rd-kb-admin 重置。
		return nil
	}

	plain, err := auth.GenerateRandomPassword(16)
	if err != nil {
		return fmt.Errorf("生成 admin 初始密码失败: %w", err)
	}
	hash, err := auth.HashPassword(plain)
	if err != nil {
		return err
	}

	now := time.Now()
	user := &model.User{
		Username:      AdminUsername,
		PasswordHash:  hash,
		Role:          model.RoleAdmin,
		MustChangePwd: true,
		PwdCreatedAt:  &now,
	}
	if _, err := metaStore.CreateUser(user); err != nil {
		return fmt.Errorf("创建 admin 账户失败: %w", err)
	}

	slog.Warn("bootstrap_admin_created",
		"username", AdminUsername,
		"password", plain,
		"expires_in", initialPasswordTTL.String(),
		"note", "初始密码仅显示这一次，请在 2 小时内登录并修改密码",
	)
	return nil
}

// InitialPasswordExpired 判断初始密码是否已超过 2 小时有效期。
func InitialPasswordExpired(u *model.User) bool {
	if u == nil || u.PwdCreatedAt == nil {
		return false
	}
	return time.Since(*u.PwdCreatedAt) > initialPasswordTTL
}
