package store

import (
	"database/sql"
	"fmt"
	"time"

	"rd-kb/internal/model"

	_ "github.com/go-sql-driver/mysql"
)

// MySQLStore MySQL 元数据存储
type MySQLStore struct {
	db *sql.DB
}

// NewMySQLStore 创建 MySQL 存储
func NewMySQLStore(dsn string) (*MySQLStore, error) {
	if dsn == "" {
		return nil, fmt.Errorf("MySQL DSN 不能为空")
	}

	db, err := sql.Open("mysql", dsn)
	if err != nil {
		return nil, fmt.Errorf("连接 MySQL 失败: %w", err)
	}

	db.SetMaxOpenConns(25)
	db.SetMaxIdleConns(10)
	db.SetConnMaxLifetime(5 * time.Minute)

	if err := db.Ping(); err != nil {
		db.Close()
		return nil, fmt.Errorf("MySQL 连接验证失败: %w", err)
	}

	store := &MySQLStore{db: db}
	if err := store.migrate(); err != nil {
		db.Close()
		return nil, fmt.Errorf("数据库迁移失败: %w", err)
	}

	return store, nil
}

// Close 关闭数据库连接
func (s *MySQLStore) Close() error {
	return s.db.Close()
}

// migrate 创建知识库相关表结构 (MySQL 语法)。
// 注意：知识库为统一共享池，无公开/私有、默认库概念，uid 仅用于审计。
func (s *MySQLStore) migrate() error {
	schema := `
		CREATE TABLE IF NOT EXISTS vdb_info (
			id BIGINT AUTO_INCREMENT PRIMARY KEY,
			name VARCHAR(255) NOT NULL,
			uid VARCHAR(255) NOT NULL DEFAULT '',
			created_at DATETIME DEFAULT CURRENT_TIMESTAMP,
			updated_at DATETIME DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP,
			INDEX idx_vdb_info_uid (uid)
		) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;

		CREATE TABLE IF NOT EXISTS vdb_file_info (
			id BIGINT AUTO_INCREMENT PRIMARY KEY,
			name VARCHAR(512) NOT NULL,
			uid VARCHAR(255) NOT NULL DEFAULT '',
			vdb_id BIGINT NOT NULL,
			task_id VARCHAR(64) NOT NULL DEFAULT '',
			file_path VARCHAR(1024) NOT NULL DEFAULT '',
			percent DOUBLE NOT NULL DEFAULT 0,
			process_info TEXT NOT NULL,
			file_md5 VARCHAR(64) NOT NULL DEFAULT '',
			created_at DATETIME DEFAULT CURRENT_TIMESTAMP,
			updated_at DATETIME DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP,
			INDEX idx_vdb_file_info_vdb_id (vdb_id)
		) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;

		CREATE TABLE IF NOT EXISTS api_keys (
			id BIGINT AUTO_INCREMENT PRIMARY KEY,
			uid VARCHAR(255) NOT NULL DEFAULT '',
			name VARCHAR(255) NOT NULL DEFAULT '',
			key_hash VARCHAR(64) NOT NULL,
			key_encrypted TEXT NOT NULL,
			key_prefix VARCHAR(64) NOT NULL DEFAULT '',
			revoked TINYINT NOT NULL DEFAULT 0,
			is_admin TINYINT NOT NULL DEFAULT 0,
			created_at DATETIME DEFAULT CURRENT_TIMESTAMP,
			UNIQUE KEY uk_api_keys_key_hash (key_hash),
			INDEX idx_api_keys_uid (uid)
		) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;

		CREATE TABLE IF NOT EXISTS users (
			id BIGINT AUTO_INCREMENT PRIMARY KEY,
			username VARCHAR(255) NOT NULL,
			password_hash VARCHAR(255) NOT NULL DEFAULT '',
			role VARCHAR(32) NOT NULL DEFAULT 'user',
			must_change_pwd TINYINT NOT NULL DEFAULT 0,
			pwd_created_at DATETIME NULL,
			created_at DATETIME DEFAULT CURRENT_TIMESTAMP,
			UNIQUE KEY uk_users_username (username)
		) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;
		`
	_, err := s.db.Exec(schema)
	return err
}

// ============================================================
// 知识库 (vdb_info) CRUD
// ============================================================

// CreateVdb 创建知识库（全局共享池，无归属/公开私有概念）。
func (s *MySQLStore) CreateVdb(name, uid string) (int64, error) {
	result, err := s.db.Exec(
		"INSERT INTO vdb_info (name, uid) VALUES (?, ?)",
		name, uid,
	)
	if err != nil {
		return 0, fmt.Errorf("创建知识库失败: %w", err)
	}
	return result.LastInsertId()
}

// GetVdbByID 根据 ID 获取知识库
func (s *MySQLStore) GetVdbByID(id int64) (*model.VdbInfo, error) {
	row := s.db.QueryRow(
		"SELECT id, name, uid, created_at FROM vdb_info WHERE id = ?", id,
	)
	return scanVdbInfo(row)
}

// ListVdbs 列出所有知识库
func (s *MySQLStore) ListVdbs() ([]model.VdbInfo, error) {
	rows, err := s.db.Query(
		"SELECT id, name, uid, created_at FROM vdb_info ORDER BY created_at DESC",
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	return scanVdbInfoList(rows)
}

// DeleteVdb 删除知识库及其所有文件记录
func (s *MySQLStore) DeleteVdb(id int64) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	if _, err := tx.Exec("DELETE FROM vdb_file_info WHERE vdb_id = ?", id); err != nil {
		return err
	}
	if _, err := tx.Exec("DELETE FROM vdb_info WHERE id = ?", id); err != nil {
		return err
	}

	return tx.Commit()
}

// CheckVdbNameExists 检查知识库名称是否已存在（全局唯一）。
func (s *MySQLStore) CheckVdbNameExists(name string) (bool, error) {
	var count int
	err := s.db.QueryRow(
		"SELECT COUNT(*) FROM vdb_info WHERE name = ?", name,
	).Scan(&count)
	return count > 0, err
}

// ============================================================
// 文件 (vdb_file_info) CRUD
// ============================================================

// CreateFileInfo 创建文件记录
func (s *MySQLStore) CreateFileInfo(info *model.VdbFileInfo) (int64, error) {
	result, err := s.db.Exec(
		`INSERT INTO vdb_file_info (name, uid, vdb_id, task_id, file_path, percent, process_info, file_md5)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		info.Name, info.UID, info.VdbID, info.TaskID, info.FilePath, info.Percent, info.ProcessInfo, info.FileMD5,
	)
	if err != nil {
		return 0, err
	}
	return result.LastInsertId()
}

// GetFilesByVdbID 获取知识库下的所有文件
func (s *MySQLStore) GetFilesByVdbID(vdbID int64) ([]model.VdbFileInfo, error) {
	rows, err := s.db.Query(
		`SELECT id, name, uid, vdb_id, task_id, file_path, percent, process_info, file_md5, created_at
		 FROM vdb_file_info WHERE vdb_id = ? ORDER BY created_at DESC`, vdbID,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	return scanVdbFileInfoList(rows)
}

// GetFileByID 根据 ID 获取文件信息
func (s *MySQLStore) GetFileByID(id int64) (*model.VdbFileInfo, error) {
	row := s.db.QueryRow(
		`SELECT id, name, uid, vdb_id, task_id, file_path, percent, process_info, file_md5, created_at
		 FROM vdb_file_info WHERE id = ?`, id,
	)
	return scanVdbFileInfo(row)
}

// GetUnprocessedFiles 获取未处理的文件（排除已放弃 percent<0 的文件）
func (s *MySQLStore) GetUnprocessedFiles() ([]model.VdbFileInfo, error) {
	rows, err := s.db.Query(
		`SELECT id, name, uid, vdb_id, task_id, file_path, percent, process_info, file_md5, created_at
		 FROM vdb_file_info WHERE percent >= 0 AND percent != 100 ORDER BY created_at ASC`,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	return scanVdbFileInfoList(rows)
}

// UpdateFileProgress 更新文件处理进度
func (s *MySQLStore) UpdateFileProgress(id int64, percent float64, info string) error {
	_, err := s.db.Exec(
		"UPDATE vdb_file_info SET percent = ?, process_info = ? WHERE id = ?",
		percent, info, id,
	)
	return err
}

// DeleteFile 删除文件记录
func (s *MySQLStore) DeleteFile(id int64) error {
	_, err := s.db.Exec("DELETE FROM vdb_file_info WHERE id = ?", id)
	return err
}

// CheckFileMD5Exists 检查同一知识库下的文件 MD5 是否已存在
func (s *MySQLStore) CheckFileMD5Exists(vdbID int64, md5 string) (*model.VdbFileInfo, error) {
	row := s.db.QueryRow(
		`SELECT id, name, uid, vdb_id, task_id, file_path, percent, process_info, file_md5, created_at
		 FROM vdb_file_info WHERE vdb_id = ? AND file_md5 = ?`, vdbID, md5,
	)
	f, err := scanVdbFileInfo(row)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return f, nil
}

// ============================================================
// API Key CRUD
// ============================================================

// CreateAPIKey 创建 API Key 记录（存哈希 + AES 密文，不存明文）。
func (s *MySQLStore) CreateAPIKey(key *model.APIKey) (int64, error) {
	revoked := 0
	if key.Revoked {
		revoked = 1
	}
	isAdmin := 0
	if key.IsAdmin {
		isAdmin = 1
	}
	result, err := s.db.Exec(
		`INSERT INTO api_keys (uid, name, key_hash, key_encrypted, key_prefix, revoked, is_admin) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		key.UID, key.Name, key.KeyHash, key.KeyEncrypted, key.KeyPrefix, revoked, isAdmin,
	)
	if err != nil {
		return 0, err
	}
	return result.LastInsertId()
}

// GetAPIKeyByHash 根据 sha256 哈希查询 API Key（校验用）。
func (s *MySQLStore) GetAPIKeyByHash(hash string) (*model.APIKey, error) {
	row := s.db.QueryRow(
		`SELECT id, uid, name, key_hash, key_encrypted, key_prefix, revoked, is_admin, created_at FROM api_keys WHERE key_hash = ?`, hash,
	)
	return scanAPIKey(row)
}

// GetAPIKeyByID 根据 ID 查询 API Key（查看明文用）。
func (s *MySQLStore) GetAPIKeyByID(id int64) (*model.APIKey, error) {
	row := s.db.QueryRow(
		`SELECT id, uid, name, key_hash, key_encrypted, key_prefix, revoked, is_admin, created_at FROM api_keys WHERE id = ?`, id,
	)
	k, err := scanAPIKey(row)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	return k, err
}

// ListAPIKeys 列出指定用户的所有 API Key（含密文，不含哈希）。
func (s *MySQLStore) ListAPIKeys(uid string) ([]model.APIKey, error) {
	rows, err := s.db.Query(
		`SELECT id, uid, name, key_hash, key_encrypted, key_prefix, revoked, is_admin, created_at FROM api_keys WHERE uid = ? ORDER BY created_at DESC`, uid,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	return scanAPIKeyList(rows)
}

// RevokeAPIKey 吊销指定用户的 API Key。
func (s *MySQLStore) RevokeAPIKey(id int64, uid string) error {
	_, err := s.db.Exec("UPDATE api_keys SET revoked = 1 WHERE id = ? AND uid = ?", id, uid)
	return err
}

// ============================================================
// 用户 CRUD
// ============================================================

// CreateUser 创建用户。
func (s *MySQLStore) CreateUser(user *model.User) (int64, error) {
	mustChange := 0
	if user.MustChangePwd {
		mustChange = 1
	}
	var pwdCreatedAt any
	if user.PwdCreatedAt != nil {
		pwdCreatedAt = *user.PwdCreatedAt
	}
	result, err := s.db.Exec(
		`INSERT INTO users (username, password_hash, role, must_change_pwd, pwd_created_at)
		 VALUES (?, ?, ?, ?, ?)`,
		user.Username, user.PasswordHash, user.Role, mustChange, pwdCreatedAt,
	)
	if err != nil {
		return 0, fmt.Errorf("创建用户失败: %w", err)
	}
	return result.LastInsertId()
}

// GetUserByUsername 按用户名查询用户。
func (s *MySQLStore) GetUserByUsername(username string) (*model.User, error) {
	row := s.db.QueryRow(
		`SELECT id, username, password_hash, role, must_change_pwd, pwd_created_at, created_at
		 FROM users WHERE username = ?`, username,
	)
	u, err := scanUser(row)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	return u, err
}

// GetUserByID 按 ID 查询用户。
func (s *MySQLStore) GetUserByID(id int64) (*model.User, error) {
	row := s.db.QueryRow(
		`SELECT id, username, password_hash, role, must_change_pwd, pwd_created_at, created_at
		 FROM users WHERE id = ?`, id,
	)
	u, err := scanUser(row)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	return u, err
}

// ListUsers 列出所有用户（按创建时间倒序）。
func (s *MySQLStore) ListUsers() ([]model.User, error) {
	rows, err := s.db.Query(
		`SELECT id, username, password_hash, role, must_change_pwd, pwd_created_at, created_at
		 FROM users ORDER BY created_at DESC`,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanUserList(rows)
}

// UpdateUserPassword 更新用户密码哈希，并清除强制改密标记。
func (s *MySQLStore) UpdateUserPassword(id int64, passwordHash string) error {
	_, err := s.db.Exec(
		`UPDATE users SET password_hash = ?, must_change_pwd = 0, pwd_created_at = NULL WHERE id = ?`,
		passwordHash, id,
	)
	return err
}

// ResetUserPassword 重置用户密码并重新要求强制改密（用于 admin 找回初始密码）。
func (s *MySQLStore) ResetUserPassword(id int64, passwordHash string, pwdCreatedAt time.Time) error {
	_, err := s.db.Exec(
		`UPDATE users SET password_hash = ?, must_change_pwd = 1, pwd_created_at = ? WHERE id = ?`,
		passwordHash, pwdCreatedAt, id,
	)
	return err
}

// UpdateUserRole 更新用户角色。
func (s *MySQLStore) UpdateUserRole(id int64, role string) error {
	_, err := s.db.Exec(`UPDATE users SET role = ? WHERE id = ?`, role, id)
	return err
}

// DeleteUser 删除用户。
func (s *MySQLStore) DeleteUser(id int64) error {
	_, err := s.db.Exec(`DELETE FROM users WHERE id = ?`, id)
	return err
}
