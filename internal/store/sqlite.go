package store

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"rd-kb/internal/model"

	_ "modernc.org/sqlite"
)

// SQLiteStore SQLite 元数据存储
type SQLiteStore struct {
	db *sql.DB
}

// NewSQLiteStore 打开 SQLite 数据库（不存在则自动创建）。
// migrate 使用 CREATE TABLE IF NOT EXISTS，因此空库首次启动会自动建表。
// 若 dbPath 含父目录（如 data/cfg.db），自动创建父目录。
func NewSQLiteStore(dbPath string) (*SQLiteStore, error) {
	if dir := filepath.Dir(dbPath); dir != "." && dir != "" {
		if err := os.MkdirAll(dir, 0755); err != nil {
			return nil, fmt.Errorf("创建数据库目录失败: %w", err)
		}
	}

	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		return nil, fmt.Errorf("打开数据库失败: %w", err)
	}

	if _, err := db.Exec("PRAGMA journal_mode=WAL"); err != nil {
		db.Close()
		return nil, fmt.Errorf("启用 WAL 失败: %w", err)
	}

	db.SetMaxOpenConns(4)
	db.SetMaxIdleConns(2)
	db.SetConnMaxLifetime(time.Hour)

	store := &SQLiteStore{db: db}
	if err := store.migrate(); err != nil {
		return nil, fmt.Errorf("数据库迁移失败: %w", err)
	}

	return store, nil
}

// Close 关闭数据库连接
func (s *SQLiteStore) Close() error {
	return s.db.Close()
}

// migrate 创建知识库相关表结构。
// 注意：知识库为统一共享池，无公开/私有、默认库概念，uid 仅用于审计。
func (s *SQLiteStore) migrate() error {
	schema := `
		CREATE TABLE IF NOT EXISTS vdb_info (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			name TEXT NOT NULL,
			uid TEXT NOT NULL DEFAULT '',
			created_at DATETIME DEFAULT CURRENT_TIMESTAMP,
			updated_at DATETIME DEFAULT CURRENT_TIMESTAMP
		);

		CREATE TABLE IF NOT EXISTS vdb_file_info (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			name TEXT NOT NULL,
			uid TEXT NOT NULL DEFAULT '',
			vdb_id INTEGER NOT NULL,
			task_id TEXT NOT NULL DEFAULT '',
			file_path TEXT NOT NULL DEFAULT '',
			percent REAL NOT NULL DEFAULT 0,
			process_info TEXT NOT NULL DEFAULT '',
			file_md5 TEXT NOT NULL DEFAULT '',
			created_at DATETIME DEFAULT CURRENT_TIMESTAMP,
			updated_at DATETIME DEFAULT CURRENT_TIMESTAMP
		);

		CREATE INDEX IF NOT EXISTS idx_vdb_info_uid ON vdb_info(uid);
		CREATE INDEX IF NOT EXISTS idx_vdb_file_info_vdb_id ON vdb_file_info(vdb_id);

		CREATE TABLE IF NOT EXISTS api_keys (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			uid TEXT NOT NULL DEFAULT '',
			name TEXT NOT NULL DEFAULT '',
			key_hash TEXT NOT NULL UNIQUE,
			key_encrypted TEXT NOT NULL DEFAULT '',
			key_prefix TEXT NOT NULL DEFAULT '',
			revoked INTEGER NOT NULL DEFAULT 0,
			is_admin INTEGER NOT NULL DEFAULT 0,
			created_at DATETIME DEFAULT CURRENT_TIMESTAMP
		);
		CREATE INDEX IF NOT EXISTS idx_api_keys_uid ON api_keys(uid);
		CREATE INDEX IF NOT EXISTS idx_api_keys_key_hash ON api_keys(key_hash);

		CREATE TABLE IF NOT EXISTS users (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			username TEXT NOT NULL UNIQUE,
			password_hash TEXT NOT NULL DEFAULT '',
			role TEXT NOT NULL DEFAULT 'user',
			must_change_pwd INTEGER NOT NULL DEFAULT 0,
			pwd_created_at DATETIME,
			created_at DATETIME DEFAULT CURRENT_TIMESTAMP
		);
		`
	_, err := s.db.Exec(schema)
	return err
}

// ============================================================
// 知识库 (vdb_info) CRUD
// ============================================================

// CreateVdb 创建知识库（全局共享池，无归属/公开私有概念）。
func (s *SQLiteStore) CreateVdb(name, uid string) (int64, error) {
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
func (s *SQLiteStore) GetVdbByID(id int64) (*model.VdbInfo, error) {
	row := s.db.QueryRow(
		"SELECT id, name, uid, created_at FROM vdb_info WHERE id = ?", id,
	)
	return scanVdbInfo(row)
}

// ListVdbs 列出所有知识库
func (s *SQLiteStore) ListVdbs() ([]model.VdbInfo, error) {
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
func (s *SQLiteStore) DeleteVdb(id int64) error {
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
func (s *SQLiteStore) CheckVdbNameExists(name string) (bool, error) {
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
func (s *SQLiteStore) CreateFileInfo(info *model.VdbFileInfo) (int64, error) {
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
func (s *SQLiteStore) GetFilesByVdbID(vdbID int64) ([]model.VdbFileInfo, error) {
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
func (s *SQLiteStore) GetFileByID(id int64) (*model.VdbFileInfo, error) {
	row := s.db.QueryRow(
		`SELECT id, name, uid, vdb_id, task_id, file_path, percent, process_info, file_md5, created_at
		 FROM vdb_file_info WHERE id = ?`, id,
	)
	return scanVdbFileInfo(row)
}

// GetUnprocessedFiles 获取未处理的文件（排除已放弃 percent<0 的文件）
func (s *SQLiteStore) GetUnprocessedFiles() ([]model.VdbFileInfo, error) {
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
func (s *SQLiteStore) UpdateFileProgress(id int64, percent float64, info string) error {
	_, err := s.db.Exec(
		"UPDATE vdb_file_info SET percent = ?, process_info = ? WHERE id = ?",
		percent, info, id,
	)
	return err
}

// DeleteFile 删除文件记录
func (s *SQLiteStore) DeleteFile(id int64) error {
	_, err := s.db.Exec("DELETE FROM vdb_file_info WHERE id = ?", id)
	return err
}

// CheckFileMD5Exists 检查同一知识库下的文件 MD5 是否已存在
func (s *SQLiteStore) CheckFileMD5Exists(vdbID int64, md5 string) (*model.VdbFileInfo, error) {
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
func (s *SQLiteStore) CreateAPIKey(key *model.APIKey) (int64, error) {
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
func (s *SQLiteStore) GetAPIKeyByHash(hash string) (*model.APIKey, error) {
	row := s.db.QueryRow(
		`SELECT id, uid, name, key_hash, key_encrypted, key_prefix, revoked, is_admin, created_at FROM api_keys WHERE key_hash = ?`, hash,
	)
	return scanAPIKey(row)
}

// GetAPIKeyByID 根据 ID 查询 API Key（查看明文用）。
func (s *SQLiteStore) GetAPIKeyByID(id int64) (*model.APIKey, error) {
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
func (s *SQLiteStore) ListAPIKeys(uid string) ([]model.APIKey, error) {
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
func (s *SQLiteStore) RevokeAPIKey(id int64, uid string) error {
	_, err := s.db.Exec("UPDATE api_keys SET revoked = 1 WHERE id = ? AND uid = ?", id, uid)
	return err
}

// ============================================================
// 用户 CRUD
// ============================================================

// CreateUser 创建用户。
func (s *SQLiteStore) CreateUser(user *model.User) (int64, error) {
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
func (s *SQLiteStore) GetUserByUsername(username string) (*model.User, error) {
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
func (s *SQLiteStore) GetUserByID(id int64) (*model.User, error) {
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
func (s *SQLiteStore) ListUsers() ([]model.User, error) {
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
func (s *SQLiteStore) UpdateUserPassword(id int64, passwordHash string) error {
	_, err := s.db.Exec(
		`UPDATE users SET password_hash = ?, must_change_pwd = 0, pwd_created_at = NULL WHERE id = ?`,
		passwordHash, id,
	)
	return err
}

// ResetUserPassword 重置用户密码并重新要求强制改密（用于 admin 找回初始密码）。
func (s *SQLiteStore) ResetUserPassword(id int64, passwordHash string, pwdCreatedAt time.Time) error {
	_, err := s.db.Exec(
		`UPDATE users SET password_hash = ?, must_change_pwd = 1, pwd_created_at = ? WHERE id = ?`,
		passwordHash, pwdCreatedAt, id,
	)
	return err
}

// UpdateUserRole 更新用户角色。
func (s *SQLiteStore) UpdateUserRole(id int64, role string) error {
	_, err := s.db.Exec(`UPDATE users SET role = ? WHERE id = ?`, role, id)
	return err
}

// DeleteUser 删除用户。
func (s *SQLiteStore) DeleteUser(id int64) error {
	_, err := s.db.Exec(`DELETE FROM users WHERE id = ?`, id)
	return err
}

// ============================================================
// 辅助函数
// ============================================================

func scanUser(row interface{ Scan(dest ...any) error }) (*model.User, error) {
	var u model.User
	var mustChange int
	var pwdCreatedAt sql.NullTime
	if err := row.Scan(&u.ID, &u.Username, &u.PasswordHash, &u.Role, &mustChange, &pwdCreatedAt, &u.CreatedAt); err != nil {
		return nil, err
	}
	u.MustChangePwd = mustChange != 0
	if pwdCreatedAt.Valid {
		t := pwdCreatedAt.Time
		u.PwdCreatedAt = &t
	}
	return &u, nil
}

func scanUserList(rows *sql.Rows) ([]model.User, error) {
	var users []model.User
	for rows.Next() {
		u, err := scanUser(rows)
		if err != nil {
			return nil, err
		}
		users = append(users, *u)
	}
	return users, rows.Err()
}

func scanVdbInfo(row *sql.Row) (*model.VdbInfo, error) {
	var v model.VdbInfo
	err := row.Scan(&v.ID, &v.Name, &v.UID, &v.CreateTime)
	if err != nil {
		return nil, err
	}
	return &v, nil
}

func scanVdbInfoList(rows *sql.Rows) ([]model.VdbInfo, error) {
	var list []model.VdbInfo
	for rows.Next() {
		var v model.VdbInfo
		if err := rows.Scan(&v.ID, &v.Name, &v.UID, &v.CreateTime); err != nil {
			return nil, err
		}
		list = append(list, v)
	}
	return list, rows.Err()
}

func scanVdbFileInfo(row *sql.Row) (*model.VdbFileInfo, error) {
	var f model.VdbFileInfo
	err := row.Scan(&f.ID, &f.Name, &f.UID, &f.VdbID, &f.TaskID,
		&f.FilePath, &f.Percent, &f.ProcessInfo, &f.FileMD5, &f.CreateTime)
	if err != nil {
		return nil, err
	}
	return &f, nil
}

func scanVdbFileInfoList(rows *sql.Rows) ([]model.VdbFileInfo, error) {
	var files []model.VdbFileInfo
	for rows.Next() {
		var f model.VdbFileInfo
		if err := rows.Scan(&f.ID, &f.Name, &f.UID, &f.VdbID, &f.TaskID,
			&f.FilePath, &f.Percent, &f.ProcessInfo, &f.FileMD5, &f.CreateTime); err != nil {
			return nil, err
		}
		files = append(files, f)
	}
	return files, rows.Err()
}

func scanAPIKey(row *sql.Row) (*model.APIKey, error) {
	var k model.APIKey
	var revoked, isAdmin int
	err := row.Scan(&k.ID, &k.UID, &k.Name, &k.KeyHash, &k.KeyEncrypted, &k.KeyPrefix, &revoked, &isAdmin, &k.CreatedAt)
	if err != nil {
		return nil, err
	}
	k.Revoked = revoked != 0
	k.IsAdmin = isAdmin != 0
	return &k, nil
}

func scanAPIKeyList(rows *sql.Rows) ([]model.APIKey, error) {
	var keys []model.APIKey
	for rows.Next() {
		var k model.APIKey
		var revoked, isAdmin int
		if err := rows.Scan(&k.ID, &k.UID, &k.Name, &k.KeyHash, &k.KeyEncrypted, &k.KeyPrefix, &revoked, &isAdmin, &k.CreatedAt); err != nil {
			return nil, err
		}
		k.Revoked = revoked != 0
		k.IsAdmin = isAdmin != 0
		keys = append(keys, k)
	}
	return keys, rows.Err()
}
