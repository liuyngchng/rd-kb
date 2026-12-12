package handler

import (
	"log/slog"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"rd-kb/internal/kb"
	"rd-kb/internal/model"
	"rd-kb/internal/store"

	"github.com/gin-gonic/gin"
)

// VdbHandler 知识库管理 API 处理器。
// 无内置用户体系，通过 X-UID 请求头标识调用方（默认 "default"）。
type VdbHandler struct {
	cfg   *model.Config
	kbMgr *kb.Manager
	store store.MetaStore
}

// NewVdbHandler 创建知识库处理器
func NewVdbHandler(cfg *model.Config, kbMgr *kb.Manager, metaStore store.MetaStore) *VdbHandler {
	return &VdbHandler{cfg: cfg, kbMgr: kbMgr, store: metaStore}
}

// uid 从 X-UID 请求头读取调用方标识。
func (h *VdbHandler) uid(c *gin.Context) string {
	if v := strings.TrimSpace(c.GetHeader("X-UID")); v != "" {
		return v
	}
	return "default"
}

// MyList 获取用户的知识库列表 GET /api/vdb
func (h *VdbHandler) MyList(c *gin.Context) {
	list, err := h.kbMgr.GetUserKBs(h.uid(c))
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	if list == nil {
		list = []model.VdbInfo{}
	}
	c.JSON(http.StatusOK, gin.H{"data": list})
}

// PubList 获取公开知识库列表 GET /api/vdb/pub
func (h *VdbHandler) PubList(c *gin.Context) {
	list, err := h.kbMgr.GetPublicKBs(h.uid(c))
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	if list == nil {
		list = []model.VdbInfo{}
	}
	c.JSON(http.StatusOK, gin.H{"data": list})
}

// FileList 获取知识库文件列表 GET /api/vdb/files?id=
func (h *VdbHandler) FileList(c *gin.Context) {
	vdbID := getQueryIntParam(c, "id")
	files, err := h.kbMgr.GetFiles(vdbID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	if files == nil {
		files = []model.VdbFileInfo{}
	}
	c.JSON(http.StatusOK, gin.H{"data": files})
}

// SetDefault 设置默认知识库 PUT /api/vdb/default?id=
func (h *VdbHandler) SetDefault(c *gin.Context) {
	vdbID := getQueryIntParam(c, "id")
	if err := h.kbMgr.SetDefaultKB(vdbID, h.uid(c)); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"status": "ok"})
}

// Create 创建知识库 POST /api/vdb
func (h *VdbHandler) Create(c *gin.Context) {
	var req model.VdbCreateRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "参数错误: " + err.Error()})
		return
	}
	if req.Name == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "知识库名称不能为空"})
		return
	}

	id, err := h.kbMgr.CreateKB(req.Name, h.uid(c), req.IsPublic)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	c.JSON(http.StatusOK, gin.H{"status": "ok", "id": id})
}

// Delete 删除知识库 DELETE /api/vdb?id=
func (h *VdbHandler) Delete(c *gin.Context) {
	vdbID := getQueryIntParam(c, "id")
	if err := h.kbMgr.DeleteKB(vdbID, h.uid(c)); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"status": "ok"})
}

// Upload 上传文件到知识库 POST /api/vdb/upload?id= (multipart/form-data)
func (h *VdbHandler) Upload(c *gin.Context) {
	uid := h.uid(c)
	vdbID := getQueryIntParam(c, "id")

	file, err := c.FormFile("file")
	if err != nil {
		slog.Warn("vdb_upload_missing_file", "uid", uid, "vdb_id", vdbID)
		c.JSON(http.StatusBadRequest, gin.H{"error": "请选择文件"})
		return
	}

	ext := strings.ToLower(filepath.Ext(file.Filename))
	allowedExts := map[string]bool{
		".txt": true, ".md": true,
		".pdf": true, ".docx": true,
		".xlsx": true,
	}
	if !allowedExts[ext] {
		slog.Warn("vdb_upload_unsupported_ext", "uid", uid, "vdb_id", vdbID, "file", file.Filename, "ext", ext)
		c.JSON(http.StatusBadRequest, gin.H{"error": "不支持的文件格式，支持: txt, md, pdf, docx, xlsx"})
		return
	}

	f, err := file.Open()
	if err != nil {
		slog.Error("vdb_upload_open_failed", "uid", uid, "vdb_id", vdbID, "file", file.Filename, "error", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "打开文件失败"})
		return
	}
	defer f.Close()

	finfo, err := h.kbMgr.UploadFile(vdbID, uid, file.Filename, f)
	if err != nil {
		slog.Error("vdb_upload_failed", "uid", uid, "vdb_id", vdbID, "file", file.Filename, "size", file.Size, "error", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	slog.Info("vdb_upload_success",
		"uid", uid,
		"vdb_id", vdbID,
		"file_id", finfo.ID,
		"file", file.Filename,
		"size", file.Size,
		"md5", finfo.FileMD5,
	)
	c.JSON(http.StatusOK, gin.H{"status": "ok", "file": finfo})
}

// ProcessInfo 获取文件处理进度 GET /api/vdb/file/progress?file_id=
func (h *VdbHandler) ProcessInfo(c *gin.Context) {
	fileID := getQueryIntParam(c, "file_id")
	finfo, err := h.store.GetFileByID(fileID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"data": finfo})
}

// Retrieval 结构化混合检索开放接口 POST /api/vdb/retrieval
// 返回 chunk 级结果（含 score / source / vdb 归属）。rerank 为必须步骤，未配置直接报错。
func (h *VdbHandler) Retrieval(c *gin.Context) {
	uid := h.uid(c)

	if !h.kbMgr.RerankAvailable() {
		slog.Warn("vdb_retrieval_rerank_not_configured", "uid", uid)
		c.JSON(http.StatusServiceUnavailable, gin.H{
			"error": "rerank 未配置，开放检索接口不可用（需设置 api.rerank_api_uri 与 api.rerank_model_name）",
		})
		return
	}

	var req model.VdbRetrievalRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		slog.Warn("vdb_retrieval_bad_request", "uid", uid, "error", err)
		c.JSON(http.StatusBadRequest, gin.H{"error": "参数错误: " + err.Error()})
		return
	}
	if req.Query == "" {
		slog.Warn("vdb_retrieval_empty_query", "uid", uid)
		c.JSON(http.StatusBadRequest, gin.H{"error": "query 不能为空"})
		return
	}

	topK := h.cfg.KB.TopK
	if req.TopK != nil {
		topK = *req.TopK
	}
	if topK <= 0 {
		topK = 3
	}

	scoreThreshold := h.cfg.KB.ScoreThreshold
	if req.ScoreThreshold != nil {
		scoreThreshold = *req.ScoreThreshold
	}

	start := time.Now()
	var (
		chunks []model.RetrievalChunk
		err    error
	)
	switch {
	case len(req.VdbIDs) > 0:
		chunks, err = h.kbMgr.RetrieveInKBs(req.Query, req.VdbIDs, topK, scoreThreshold)
	case req.VdbID > 0:
		chunks, err = h.kbMgr.RetrieveInKB(req.Query, req.VdbID, topK, scoreThreshold)
	default:
		chunks = h.kbMgr.RetrieveAllKBs(req.Query, uid, topK, scoreThreshold)
	}
	if err != nil {
		slog.Error("vdb_retrieval_failed",
			"uid", uid, "query", req.Query, "vdb_ids", req.VdbIDs, "vdb_id", req.VdbID,
			"top_k", topK, "duration_ms", time.Since(start).Milliseconds(), "error", err,
		)
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	if chunks == nil {
		chunks = []model.RetrievalChunk{}
	}

	slog.Info("vdb_retrieval_success",
		"uid", uid, "query", req.Query, "vdb_ids", req.VdbIDs, "vdb_id", req.VdbID,
		"top_k", topK, "result_count", len(chunks), "duration_ms", time.Since(start).Milliseconds(),
	)
	c.JSON(http.StatusOK, gin.H{"data": chunks})
}

// Search 在知识库中检索 POST /api/vdb/search
func (h *VdbHandler) Search(c *gin.Context) {
	uid := h.uid(c)

	var req model.VdbSearchRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		slog.Warn("vdb_search_bad_request", "uid", uid, "error", err)
		c.JSON(http.StatusBadRequest, gin.H{"error": "参数错误: " + err.Error()})
		return
	}
	if req.Query == "" {
		slog.Warn("vdb_search_empty_query", "uid", uid)
		c.JSON(http.StatusBadRequest, gin.H{"error": "query 不能为空"})
		return
	}

	start := time.Now()
	if len(req.VdbIDs) > 0 {
		result, err := h.kbMgr.SearchInKBs(req.Query, req.VdbIDs, uid, h.cfg.KB.TopK, h.cfg.KB.ScoreThreshold)
		if err != nil {
			slog.Error("vdb_search_failed",
				"uid", uid, "query", req.Query, "vdb_ids", req.VdbIDs,
				"duration_ms", time.Since(start).Milliseconds(), "error", err,
			)
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		slog.Info("vdb_search_success",
			"uid", uid, "query", req.Query, "vdb_ids", req.VdbIDs,
			"result_len", len(result), "duration_ms", time.Since(start).Milliseconds(),
		)
		c.JSON(http.StatusOK, gin.H{"data": result})
		return
	}

	if req.VdbID > 0 {
		result, err := h.kbMgr.SearchInKB(req.Query, req.VdbID, uid, h.cfg.KB.TopK, h.cfg.KB.ScoreThreshold)
		if err != nil {
			slog.Error("vdb_search_failed",
				"uid", uid, "query", req.Query, "vdb_id", req.VdbID,
				"duration_ms", time.Since(start).Milliseconds(), "error", err,
			)
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		slog.Info("vdb_search_success",
			"uid", uid, "query", req.Query, "vdb_id", req.VdbID,
			"result_len", len(result), "duration_ms", time.Since(start).Milliseconds(),
		)
		c.JSON(http.StatusOK, gin.H{"data": result})
		return
	}

	result := h.kbMgr.SearchAllKBs(req.Query, uid, h.cfg.KB.TopK, h.cfg.KB.ScoreThreshold)
	slog.Info("vdb_search_success",
		"uid", uid, "query", req.Query, "vdb_ids", "all",
		"result_len", len(result), "duration_ms", time.Since(start).Milliseconds(),
	)
	c.JSON(http.StatusOK, gin.H{"data": result})
}

// Chunks 获取文件的分块列表 GET /api/vdb/file/chunks?file_id=
func (h *VdbHandler) Chunks(c *gin.Context) {
	fileID := getQueryIntParam(c, "file_id")
	if fileID == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的文件 ID"})
		return
	}

	finfo, err := h.store.GetFileByID(fileID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	if finfo == nil || finfo.UID != h.uid(c) {
		c.JSON(http.StatusNotFound, gin.H{"error": "文件不存在"})
		return
	}

	chunks, err := h.kbMgr.GetFileChunks(fileID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	if chunks == nil {
		chunks = []model.SearchResult{}
	}

	c.JSON(http.StatusOK, gin.H{"data": chunks})
}

// Download 下载文件 GET /api/vdb/file/download?file_id=
func (h *VdbHandler) Download(c *gin.Context) {
	fileID := getQueryIntParam(c, "file_id")
	if fileID == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的文件 ID"})
		return
	}

	finfo, err := h.store.GetFileByID(fileID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	if finfo == nil || finfo.UID != h.uid(c) {
		c.JSON(http.StatusNotFound, gin.H{"error": "文件不存在"})
		return
	}

	c.FileAttachment(finfo.FilePath, finfo.Name)
}

// FileDelete 删除文件 DELETE /api/vdb/file?file_id=
func (h *VdbHandler) FileDelete(c *gin.Context) {
	fileID := getQueryIntParam(c, "file_id")
	if err := h.kbMgr.DeleteFile(fileID, h.uid(c)); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"status": "ok"})
}

// getQueryIntParam 从 URL query 参数中解析 int64
func getQueryIntParam(c *gin.Context, key string) int64 {
	val := c.Query(key)
	n, _ := strconv.ParseInt(val, 10, 64)
	return n
}
