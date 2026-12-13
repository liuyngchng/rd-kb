package vdb

import (
	"context"
	"fmt"
	"log/slog"
	"strings"

	"rd-kb/internal/model"

	"github.com/milvus-io/milvus-sdk-go/v2/client"
	"github.com/milvus-io/milvus-sdk-go/v2/entity"
)

// 与 Qdrant 保持一致：每个知识库一个 collection，命名 kb_<vdbID>
const (
	kbCollectionPrefix = "kb_"
	defaultShardsNum   = 1
)

// MilvusStore 远程 Milvus 向量存储
type MilvusStore struct {
	cli            client.Client
	ctx            context.Context
	collectionName string
	vdbID          int64
}

// NewMilvusStore 创建 Milvus 远程连接
// 认证方式：token（API Key）与 username/password 二选一，两者都留空则免认证。
func NewMilvusStore(uri, token, username, password string, vdbID int64) (*MilvusStore, error) {
	ctx := context.Background()

	cfg := client.Config{Address: uri}
	if token != "" {
		cfg.APIKey = token
	} else if username != "" && password != "" {
		cfg.Username = username
		cfg.Password = password
	}

	cli, err := client.NewClient(ctx, cfg)
	if err != nil {
		return nil, fmt.Errorf("连接 Milvus 失败: %w", err)
	}

	collectionName := fmt.Sprintf("%s%d", kbCollectionPrefix, vdbID)

	return &MilvusStore{
		cli:            cli,
		ctx:            ctx,
		collectionName: collectionName,
		vdbID:          vdbID,
	}, nil
}

// EnsureCollection 确保 collection 存在
func (s *MilvusStore) EnsureCollection(dimension int) error {
	has, err := s.cli.HasCollection(s.ctx, s.collectionName)
	if err != nil {
		return fmt.Errorf("检查 collection 失败: %w", err)
	}

	if has {
		slog.Info("vdb_milvus_collection_exists", "name", s.collectionName)
		return s.cli.LoadCollection(s.ctx, s.collectionName, false)
	}

	// 创建 schema
	schema := entity.NewSchema().
		WithName(s.collectionName).
		WithField(entity.NewField().
			WithName("id").
			WithDataType(entity.FieldTypeVarChar).
			WithMaxLength(512).
			WithIsPrimaryKey(true)).
		WithField(entity.NewField().
			WithName("vector").
			WithDataType(entity.FieldTypeFloatVector).
			WithDim(int64(dimension))).
		WithField(entity.NewField().
			WithName("content").
			WithDataType(entity.FieldTypeVarChar).
			WithMaxLength(65535)).
		WithField(entity.NewField().
			WithName("source").
			WithDataType(entity.FieldTypeVarChar).
			WithMaxLength(1024))

	if err := s.cli.CreateCollection(s.ctx, schema, defaultShardsNum); err != nil {
		return fmt.Errorf("创建 collection 失败: %w", err)
	}

	// 创建索引
	idx, err := entity.NewIndexHNSW(entity.COSINE, 16, 200)
	if err != nil {
		return fmt.Errorf("创建索引失败: %w", err)
	}

	if err := s.cli.CreateIndex(s.ctx, s.collectionName, "vector", idx, false); err != nil {
		return fmt.Errorf("创建索引失败: %w", err)
	}

	slog.Info("vdb_milvus_collection_created", "name", s.collectionName, "dim", dimension)

	return s.cli.LoadCollection(s.ctx, s.collectionName, false)
}

// Insert 批量插入向量
func (s *MilvusStore) Insert(records []model.VectorRecord) error {
	if len(records) == 0 {
		return nil
	}

	ids := make([]string, len(records))
	vectors := make([][]float32, len(records))
	contents := make([]string, len(records))
	sources := make([]string, len(records))

	for i, r := range records {
		ids[i] = r.ID
		// float64 -> float32
		vectors[i] = make([]float32, len(r.Vector))
		for j, v := range r.Vector {
			vectors[i][j] = float32(v)
		}
		contents[i] = r.Content
		source := ""
		if r.Meta != nil {
			source = r.Meta["source"]
		}
		sources[i] = source
	}

	dim := 0
	if len(vectors) > 0 {
		dim = len(vectors[0])
	}

	idCol := entity.NewColumnVarChar("id", ids)
	vecCol := entity.NewColumnFloatVector("vector", dim, vectors)
	contentCol := entity.NewColumnVarChar("content", contents)
	sourceCol := entity.NewColumnVarChar("source", sources)

	_, err := s.cli.Upsert(s.ctx, s.collectionName, "", idCol, vecCol, contentCol, sourceCol)
	if err != nil {
		return fmt.Errorf("插入向量失败: %w", err)
	}

	return nil
}

// Search 向量检索
func (s *MilvusStore) Search(queryVector []float64, topK int, scoreThreshold float64) ([]model.SearchResult, error) {
	if err := s.cli.LoadCollection(s.ctx, s.collectionName, false); err != nil {
		slog.Warn("vdb_milvus_load_collection_warn", "error", err)
	}

	// float64 -> float32
	vec32 := make([]float32, len(queryVector))
	for i, v := range queryVector {
		vec32[i] = float32(v)
	}

	sp, _ := entity.NewIndexHNSWSearchParam(16)
	searchVectors := []entity.Vector{entity.FloatVector(vec32)}

	results, err := s.cli.Search(
		s.ctx, s.collectionName, nil, "",
		[]string{"id", "content", "source"},
		searchVectors, "vector", entity.COSINE, topK, sp,
	)
	if err != nil {
		return nil, fmt.Errorf("向量检索失败: %w", err)
	}

	var searchResults []model.SearchResult
	for _, result := range results {
		// result.Scores is []float32
		idColumn := result.IDs
		fields := result.Fields

		contentCol := fields.GetColumn("content")
		sourceCol := fields.GetColumn("source")

		for i := 0; i < result.ResultCount; i++ {
			score := float64(result.Scores[i])
			if score < scoreThreshold {
				continue
			}

			id, _ := idColumn.GetAsString(i)
			content := getColumnString(contentCol, i)
			source := getColumnString(sourceCol, i)

			searchResults = append(searchResults, model.SearchResult{
				ID:      id,
				Content: content,
				Meta:    map[string]string{"source": source},
				Score:   score,
			})
		}
	}

	return searchResults, nil
}

// DeleteByIDs 根据 ID 删除
func (s *MilvusStore) DeleteByIDs(ids []string) error {
	quoted := make([]string, len(ids))
	for i, id := range ids {
		quoted[i] = fmt.Sprintf(`"%s"`, escapeExprString(id))
	}
	expr := fmt.Sprintf("id in [%s]", strings.Join(quoted, ", "))
	return s.cli.Delete(s.ctx, s.collectionName, "", expr)
}

// DeleteBySource 根据 source 删除
func (s *MilvusStore) DeleteBySource(source string) error {
	expr := fmt.Sprintf(`source == "%s"`, escapeExprString(source))
	return s.cli.Delete(s.ctx, s.collectionName, "", expr)
}

// ListBySource 根据 source 列出所有 chunks（Query 按表达式过滤）。
func (s *MilvusStore) ListBySource(source string) ([]model.SearchResult, error) {
	expr := fmt.Sprintf(`source == "%s"`, escapeExprString(source))
	cols, err := s.cli.Query(s.ctx, s.collectionName, nil, expr, []string{"id", "content", "source"})
	if err != nil {
		return nil, fmt.Errorf("Milvus 按 source 列出失败: %w", err)
	}
	if len(cols) == 0 {
		return nil, nil
	}

	// Query 返回的列与 outputFields 顺序一致
	var idCol, contentCol, sourceCol entity.Column
	for _, col := range cols {
		switch col.Name() {
		case "id":
			idCol = col
		case "content":
			contentCol = col
		case "source":
			sourceCol = col
		}
	}

	n := colLen(idCol)
	results := make([]model.SearchResult, 0, n)
	for i := 0; i < n; i++ {
		results = append(results, model.SearchResult{
			ID:      getColumnString(idCol, i),
			Content: getColumnString(contentCol, i),
			Meta:    map[string]string{"source": getColumnString(sourceCol, i)},
		})
	}
	return results, nil
}

// colLen 返回列的条目数（取第一个非 nil 列的长度；全 nil 返回 0）。
func colLen(cols ...entity.Column) int {
	for _, c := range cols {
		if c != nil {
			return c.Len()
		}
	}
	return 0
}

// escapeExprString 转义 Milvus 表达式字符串字面量中的双引号与反斜杠。
func escapeExprString(s string) string {
	s = strings.ReplaceAll(s, `\`, `\\`)
	s = strings.ReplaceAll(s, `"`, `\"`)
	return s
}

// Purge 清空 collection 数据（通过重建实现）
func (s *MilvusStore) Purge() error {
	has, err := s.cli.HasCollection(s.ctx, s.collectionName)
	if err != nil {
		return err
	}
	if !has {
		return nil
	}
	if err := s.cli.DropCollection(s.ctx, s.collectionName); err != nil {
		return err
	}
	return nil
}

// Close 关闭连接
func (s *MilvusStore) Close() error {
	return s.cli.Close()
}

// ============================================================
// 工厂函数
// ============================================================

// New 根据配置创建向量存储
// 根据 vector.backend 配置选择: "local" (默认), "milvus", "qdrant"
func New(cfg *model.Config, vdbID int64) (VectorStore, error) {
	switch cfg.Vector.Backend {
	case "milvus":
		if cfg.Milvus.URI == "" {
			return nil, fmt.Errorf("Milvus URI 未配置")
		}
		slog.Info("vdb_milvus_remote_init", "uri", cfg.Milvus.URI, "vdbID", vdbID)
		return NewMilvusStore(cfg.Milvus.URI, cfg.Milvus.Token, cfg.Milvus.Username, cfg.Milvus.Password, vdbID)

	case "qdrant":
		if cfg.Qdrant.Host == "" {
			return nil, fmt.Errorf("Qdrant Host 未配置")
		}
		if cfg.Qdrant.Port == 0 {
			cfg.Qdrant.Port = 6334
		}
		slog.Info("vdb_qdrant_init", "host", cfg.Qdrant.Host, "port", cfg.Qdrant.Port)
		return NewQdrantStore(cfg.Qdrant.Host, cfg.Qdrant.Port, cfg.Qdrant.APIKey, cfg.Qdrant.UseTLS, cfg.Qdrant.InsecureSkipVerify, vdbID)

	default:
		// "local" 或空
		slog.Info("vdb_local_init", "vdbID", vdbID)
		return NewLocalStore(VectorsDB, vdbID)
	}
}

// ============================================================
// 辅助函数
// ============================================================

func getColumnString(col entity.Column, idx int) string {
	if col == nil {
		return ""
	}
	s, _ := col.GetAsString(idx)
	return s
}
