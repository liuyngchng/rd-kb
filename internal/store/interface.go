package store

import (
	"time"

	"rd-kb/internal/model"
)

// MetaStore 元数据存储接口，支持 SQLite 和 MySQL 两种实现。
// 只保留知识库（vdb）与文件（vdb_file）相关的 CRUD。
type MetaStore interface {
	// ============================================================
	// 知识库 (vdb_info) CRUD
	// ============================================================

	CreateVdb(name, uid string) (int64, error)
	GetVdbByID(id int64) (*model.VdbInfo, error)
	ListVdbs() ([]model.VdbInfo, error)
	DeleteVdb(id int64) error
	CheckVdbNameExists(name string) (bool, error)

	// ============================================================
	// 文件 (vdb_file_info) CRUD
	// ============================================================

	CreateFileInfo(info *model.VdbFileInfo) (int64, error)
	GetFilesByVdbID(vdbID int64) ([]model.VdbFileInfo, error)
	GetFileByID(id int64) (*model.VdbFileInfo, error)
	GetUnprocessedFiles() ([]model.VdbFileInfo, error)
	UpdateFileProgress(id int64, percent float64, info string) error
	DeleteFile(id int64) error
	CheckFileMD5Exists(vdbID int64, md5 string) (*model.VdbFileInfo, error)

	// ============================================================
	// API Key CRUD
	// ============================================================

	CreateAPIKey(key *model.APIKey) (int64, error)
	GetAPIKeyByHash(hash string) (*model.APIKey, error)
	GetAPIKeyByID(id int64) (*model.APIKey, error)
	ListAPIKeys(uid string) ([]model.APIKey, error)
	RevokeAPIKey(id int64, uid string) error

	// ============================================================
	// 用户 CRUD
	// ============================================================

	CreateUser(user *model.User) (int64, error)
	GetUserByUsername(username string) (*model.User, error)
	GetUserByID(id int64) (*model.User, error)
	ListUsers() ([]model.User, error)
	UpdateUserPassword(id int64, passwordHash string) error
	ResetUserPassword(id int64, passwordHash string, pwdCreatedAt time.Time) error
	UpdateUserRole(id int64, role string) error
	DeleteUser(id int64) error

	// ============================================================
	// 生命周期
	// ============================================================

	Close() error
}
