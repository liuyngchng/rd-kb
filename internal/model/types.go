package model

import "time"

// ============================================================
// 配置相关
// ============================================================

// Config 应用配置（只保留知识库检索所需字段）
type Config struct {
	Server ServerConfig `yaml:"server"`
	Auth   AuthConfig   `yaml:"auth"`
	Store  StoreConfig  `yaml:"store"`
	API    APIConfig    `yaml:"api"`
	Vector VectorConfig `yaml:"vector"`
	Milvus MilvusConfig `yaml:"milvus"`
	Qdrant QdrantConfig `yaml:"qdrant"`
	MySQL  MySQLConfig  `yaml:"mysql"`
	Redis  RedisConfig  `yaml:"redis"`
	OSS    OSSConfig    `yaml:"oss"`
	KB     KBConfig     `yaml:"kb"`
}

// AuthConfig API 认证配置（云端第三方接入用）
type AuthConfig struct {
	// EncryptionKey 用于加密存储用户 API Key 明文的 AES-256 密钥（64 位十六进制）。
	// 首次启动时可留空，服务会自动生成并提示写入 cfg.yml；之后需保持不变，
	// 否则历史 key 无法解密查看明文。
	EncryptionKey string `yaml:"encryption_key"`
}

// StoreConfig 元数据存储配置
type StoreConfig struct {
	Backend string `yaml:"backend"` // "sqlite" (默认) 或 "mysql"
}

// VectorConfig 向量存储配置
type VectorConfig struct {
	Backend string `yaml:"backend"` // "local" (默认), "milvus", "qdrant"
}

// KBConfig 知识库参数配置
type KBConfig struct {
	ChunkSize       int     `yaml:"chunk_size"`
	ChunkOverlap    int     `yaml:"chunk_overlap"`
	TopK            int     `yaml:"top_k"`
	ScoreThreshold  float64 `yaml:"score_threshold"`
	RerankEnabled   bool    `yaml:"rerank_enabled"`
	RerankRetrieveN int     `yaml:"rerank_retrieve_n"` // 预检索条数，rerank 后再取 TopK
}

// ServerConfig 服务器配置
type ServerConfig struct {
	Port  int  `yaml:"port"`
	Debug bool `yaml:"debug"`
}

// APIConfig 外部 API 配置
type APIConfig struct {
	EmbeddingAPIURI    string `yaml:"embedding_api_uri"`
	EmbeddingAPIKey    string `yaml:"embedding_api_key"`
	EmbeddingModelName string `yaml:"embedding_model_name"`
	RerankAPIURI       string `yaml:"rerank_api_uri"`
	RerankAPIKey       string `yaml:"rerank_api_key"`
	RerankModelName    string `yaml:"rerank_model_name"`
}

// MilvusConfig Milvus 配置
type MilvusConfig struct {
	URI      string `yaml:"uri"`
	Token    string `yaml:"token"`
	Username string `yaml:"username"`
	Password string `yaml:"password"`
}

// QdrantConfig Qdrant 向量数据库配置
type QdrantConfig struct {
	Host   string `yaml:"host"`
	Port   int    `yaml:"port"`
	APIKey string `yaml:"api_key"`
	UseTLS bool   `yaml:"use_tls"`
	// InsecureSkipVerify 跳过 TLS 证书校验（等价于 curl -k）。
	// 仅用于自签证书环境，公网请保持 false，否则存在中间人风险。
	InsecureSkipVerify bool `yaml:"insecure_skip_verify"`
}

// MySQLConfig MySQL 数据库配置
type MySQLConfig struct {
	DSN string `yaml:"dsn"`
}

// RedisConfig Redis 配置（分布式文件处理锁使用）
type RedisConfig struct {
	Addr     string `yaml:"addr"`
	Password string `yaml:"password"`
	DB       int    `yaml:"db"`
}

// OSSConfig 对象存储配置（S3 文件存储使用）
type OSSConfig struct {
	Type      string `yaml:"type"` // "minio" | "s3" | "aliyun"
	Endpoint  string `yaml:"endpoint"`
	AccessKey string `yaml:"access_key"`
	SecretKey string `yaml:"secret_key"`
	Bucket    string `yaml:"bucket"`
}

// ============================================================
// 知识库相关
// ============================================================

// VdbInfo 知识库元数据
type VdbInfo struct {
	ID         int64     `json:"id"`
	Name       string    `json:"name"`
	UID        string    `json:"uid"` // 创建者，仅用于审计，不用于可见性过滤
	CreateTime time.Time `json:"create_time"`
}

// VdbFileInfo 知识库文件信息
type VdbFileInfo struct {
	ID          int64     `json:"id"`
	Name        string    `json:"name"`
	UID         string    `json:"uid"` // 上传者，仅用于审计
	VdbID       int64     `json:"vdb_id"`
	TaskID      string    `json:"task_id"`
	FilePath    string    `json:"file_path"`
	Percent     float64   `json:"percent"`
	ProcessInfo string    `json:"process_info"`
	FileMD5     string    `json:"file_md5"`
	CreateTime  time.Time `json:"create_time"`
}

// VdbCreateRequest 创建知识库请求
type VdbCreateRequest struct {
	Name string `json:"name" binding:"required"`
}

// VdbSearchRequest 知识库搜索请求
type VdbSearchRequest struct {
	VdbID  int64   `json:"vdb_id"`            // 单个知识库 ID（兼容旧版），与 VdbIDs 二选一
	VdbIDs []int64 `json:"vdb_ids,omitempty"` // 多个知识库 ID 列表，为空则搜索所有可访问知识库
	Query  string  `json:"query" binding:"required"`
}

// VdbRetrievalRequest 结构化检索请求
type VdbRetrievalRequest struct {
	Query          string   `json:"query" binding:"required"`
	VdbID          int64    `json:"vdb_id"`                    // 单个知识库 ID，与 VdbIDs 二选一
	VdbIDs         []int64  `json:"vdb_ids,omitempty"`         // 多个知识库 ID，为空则检索所有可访问知识库
	TopK           *int     `json:"top_k,omitempty"`           // 覆盖默认 top_k
	ScoreThreshold *float64 `json:"score_threshold,omitempty"` // 覆盖默认 score_threshold
}

// ============================================================
// API Key 相关
// ============================================================

// APIKey 用户 API Key 元数据。
// 明文不直接入库：KeyHash 存 sha256 哈希（校验用），KeyEncrypted 存 AES-256-GCM 密文
// （用于随时查看明文），解密密钥在 cfg.yml 的 auth.encryption_key。
type APIKey struct {
	ID           int64     `json:"id"`
	UID          string    `json:"uid"`
	Name         string    `json:"name"`       // 备注名，如 "workbuddy-alice"
	KeyHash      string    `json:"-"`          // sha256 哈希，不对外暴露
	KeyEncrypted string    `json:"-"`          // AES-GCM 密文，不对外暴露
	KeyPrefix    string    `json:"key_prefix"` // 明文前缀（签发时记录，用于列表展示识别）
	Revoked      bool      `json:"revoked"`
	IsAdmin      bool      `json:"is_admin"` // 管理员 key 可建库/删库/上传；普通 key 只能检索
	CreatedAt    time.Time `json:"created_at"`
}

// ============================================================
// Embedding / Rerank 相关
// ============================================================

// EmbeddingRequest 向量化请求
type EmbeddingRequest struct {
	Model string   `json:"model"`
	Input []string `json:"input"`
}

// EmbeddingResponse 向量化响应
type EmbeddingResponse struct {
	Data []struct {
		Embedding []float64 `json:"embedding"`
	} `json:"data"`
}

// RerankRequest 重排序请求 (OpenAI/Cohere 兼容格式)
type RerankRequest struct {
	Model     string   `json:"model"`
	Query     string   `json:"query"`
	Documents []string `json:"documents"`
	TopN      int      `json:"top_n,omitempty"`
}

// RerankResponse 重排序响应
type RerankResponse struct {
	Results []RerankResult `json:"results"`
}

// RerankResult 单条重排序结果
type RerankResult struct {
	Index          int     `json:"index"`
	RelevanceScore float64 `json:"relevance_score"`
}

// ============================================================
// 向量存储相关
// ============================================================

// SearchResult 检索结果
type SearchResult struct {
	ID      string            `json:"id"`
	Content string            `json:"content"`
	Meta    map[string]string `json:"metadata"`
	Score   float64           `json:"score"`
}

// RetrievalChunk 结构化检索结果片段（开放接口返回，附知识库归属）
type RetrievalChunk struct {
	SearchResult
	VdbID     int64  `json:"vdb_id"`
	VdbName   string `json:"vdb_name"`
	ScoreType string `json:"score_type"` // 分数语义：rerank | dense_cosine（rerank 失败降级时）
}

// VectorRecord 向量记录（用于插入）
type VectorRecord struct {
	ID      string            `json:"id"`
	Vector  []float64         `json:"vector"`
	Content string            `json:"content"`
	Meta    map[string]string `json:"metadata"`
}

// ============================================================
// 用户相关
// ============================================================

// 用户角色常量
const (
	RoleAdmin = "admin" // 管理员：可建库/删库/上传，可管理用户
	RoleUser  = "user"  // 普通用户：只能检索 + 自助签发自己的 key
)

// User 登录用户（密码只存 bcrypt 哈希，不对外暴露）。
type User struct {
	ID            int64      `json:"id"`
	Username      string     `json:"username"`
	PasswordHash  string     `json:"-"`
	Role          string     `json:"role"` // "admin" | "user"
	MustChangePwd bool       `json:"must_change_password"`
	PwdCreatedAt  *time.Time `json:"-"` // 初始密码签发时间；nil 表示非初始密码
	CreatedAt     time.Time  `json:"created_at"`
}

// LoginRequest 登录请求
type LoginRequest struct {
	Username string `json:"username" binding:"required"`
	Password string `json:"password" binding:"required"`
}

// ChangePasswordRequest 修改密码请求（首次强制改密时可不传旧密码）
type ChangePasswordRequest struct {
	OldPassword string `json:"old_password"`
	NewPassword string `json:"new_password" binding:"required"`
}

// CreateUserRequest 管理员创建用户请求
type CreateUserRequest struct {
	Username string `json:"username" binding:"required"`
	Password string `json:"password" binding:"required"`
	Role     string `json:"role"` // "admin" | "user"，缺省 "user"
}

// CreateKeyRequest 自助签发 API Key 请求
type CreateKeyRequest struct {
	Name string `json:"name"` // 备注名，如 "claude-desktop"
}
