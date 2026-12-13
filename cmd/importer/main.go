// Command importer 将外部数据源批量导入 rd-kb 知识库。
//
// 两种数据源：
//   - import-dir：递归扫描目录，上传 txt/md/pdf/docx/xlsx 文件。
//   - import-db ：连接数据库，按 SQL 查询每行生成一条文档。
//
// 导入通过服务端的 /api/v1/vdb/upload HTTP 接口完成（异步入库），因此 CLI 依赖
// 一个已运行的 rd-kb 服务。身份通过服务端 API Key 或 X-UID 头传递。
//
// 用法:
//
//	rd-kb-importer import-dir -dir ./docs -vdb 1 -base http://localhost:20004 -key <api-key>
//	rd-kb-importer import-db  -dsn "user:pw@tcp(host:3306)/db" -sql "SELECT ..." \
//	                          -title id -vdb 1 -base http://localhost:20004 -key <api-key>
package main

import (
	"bytes"
	"database/sql"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	_ "github.com/go-sql-driver/mysql"
)

// ============================================================
// 参数解析
// ============================================================

type flags struct {
	cmd  string
	args map[string]string
}

func parseFlags(argv []string) flags {
	f := flags{args: map[string]string{}}
	if len(argv) == 0 {
		return f
	}
	f.cmd = argv[0]
	rest := argv[1:]
	for i := 0; i < len(rest); i++ {
		a := rest[i]
		if len(a) > 2 && a[0] == '-' {
			key := a[1:]
			if i+1 < len(rest) && !strings.HasPrefix(rest[i+1], "-") {
				f.args[key] = rest[i+1]
				i++
			} else {
				f.args[key] = "true"
			}
		}
	}
	return f
}

func (f flags) get(key string) string { return f.args[key] }

func (f flags) baseURL() string {
	b := f.get("base")
	if b == "" {
		b = "http://localhost:20004"
	}
	return strings.TrimRight(b, "/")
}

func (f flags) vdbID() int64 {
	n, _ := strconv.ParseInt(f.get("vdb"), 10, 64)
	return n
}

func usage() {
	fmt.Print(`rd-kb-importer 批量导入工具

用法:
  import-dir -dir <目录> -vdb <知识库ID> [-base <服务地址>] [-key <API Key>] [-uid <调用方>]
  import-db  -dsn <DSN> -sql <查询> -title <主键列> -vdb <知识库ID>
             [-base <服务地址>] [-key <API Key>] [-uid <调用方>]

说明:
  -base    rd-kb 服务地址，默认 http://localhost:20004
  -key     服务端 API Key（推荐，绑定到该 key 对应用户）
  -uid     无 API Key 时的 X-UID 身份，默认 default
  -title   import-db 时作为文档标题的列（通常是主键列）
`)
}

func main() {
	f := parseFlags(os.Args[1:])
	if f.cmd == "" || f.cmd == "-h" || f.cmd == "--help" || f.cmd == "help" {
		usage()
		os.Exit(1)
	}

	switch f.cmd {
	case "import-dir":
		runImportDir(f)
	case "import-db":
		runImportDB(f)
	default:
		fmt.Fprintf(os.Stderr, "未知命令: %s\n", f.cmd)
		usage()
		os.Exit(1)
	}
}

// ============================================================
// 目录导入
// ============================================================

func runImportDir(f flags) {
	dir := f.get("dir")
	if dir == "" {
		fatal("缺少 -dir")
	}
	vdbID := f.vdbID()
	if vdbID == 0 {
		fatal("缺少有效的 -vdb")
	}

	var files []string
	err := filepath.Walk(dir, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if info.IsDir() {
			return nil
		}
		ext := strings.ToLower(filepath.Ext(path))
		switch ext {
		case ".txt", ".md", ".pdf", ".docx", ".xlsx":
			files = append(files, path)
		}
		return nil
	})
	if err != nil {
		fatal("扫描目录失败: " + err.Error())
	}
	if len(files) == 0 {
		fmt.Println("目录下无支持的文档文件")
		return
	}

	fmt.Printf("共发现 %d 个文件，开始导入到知识库 %d\n", len(files), vdbID)
	var success, failed int
	for i, path := range files {
		fmt.Printf("[%d/%d] %s ... ", i+1, len(files), path)
		if err := uploadFile(f.baseURL(), vdbID, path, f.get("key"), f.get("uid")); err != nil {
			fmt.Printf("失败: %v\n", err)
			failed++
		} else {
			fmt.Println("ok")
			success++
		}
	}
	fmt.Printf("完成：成功 %d，失败 %d\n", success, failed)
	if failed > 0 {
		os.Exit(1)
	}
}

// ============================================================
// 数据库导入
// ============================================================

func runImportDB(f flags) {
	dsn := f.get("dsn")
	query := f.get("sql")
	titleCol := f.get("title")
	vdbID := f.vdbID()
	if dsn == "" {
		fatal("缺少 -dsn")
	}
	if query == "" {
		fatal("缺少 -sql")
	}
	if titleCol == "" {
		fatal("缺少 -title（主键/标题列）")
	}
	if vdbID == 0 {
		fatal("缺少有效的 -vdb")
	}

	db, err := sql.Open("mysql", dsn)
	if err != nil {
		fatal("打开数据库失败: " + err.Error())
	}
	defer db.Close()

	rows, err := db.Query(query)
	if err != nil {
		fatal("查询失败: " + err.Error())
	}
	defer rows.Close()

	cols, err := rows.Columns()
	if err != nil {
		fatal("读取列名失败: " + err.Error())
	}

	titleIdx := -1
	for i, c := range cols {
		if c == titleCol {
			titleIdx = i
			break
		}
	}
	if titleIdx < 0 {
		fatal(fmt.Sprintf("标题列 %q 不在查询结果中（可用列: %s）", titleCol, strings.Join(cols, ", ")))
	}

	values := make([]any, len(cols))
	valuePtrs := make([]any, len(cols))
	for i := range values {
		valuePtrs[i] = &values[i]
	}

	var count, success, failed int
	for rows.Next() {
		if err := rows.Scan(valuePtrs...); err != nil {
			fatal("扫描行失败: " + err.Error())
		}
		count++

		// 标题 = 主键列；正文 = 其余列 "列名: 值" 拼接
		title := cellString(values[titleIdx])
		var body strings.Builder
		for i, v := range values {
			if i == titleIdx {
				continue
			}
			s := cellString(v)
			if s == "" {
				continue
			}
			body.WriteString(cols[i])
			body.WriteString(": ")
			body.WriteString(s)
			body.WriteString("\n")
		}

		fileName := fmt.Sprintf("%s_%d.txt", sanitize(title), count)
		if err := uploadBytes(f.baseURL(), vdbID, fileName, []byte(body.String()), f.get("key"), f.get("uid")); err != nil {
			fmt.Printf("行 %d (%s) 失败: %v\n", count, title, err)
			failed++
		} else {
			success++
		}
	}
	if err := rows.Err(); err != nil {
		fatal("遍历行失败: " + err.Error())
	}

	fmt.Printf("完成：读取 %d 行，成功 %d，失败 %d\n", count, success, failed)
	if failed > 0 {
		os.Exit(1)
	}
}

// cellString 将任意 SQL 扫描值转为字符串。
func cellString(v any) string {
	switch t := v.(type) {
	case nil:
		return ""
	case []byte:
		return string(t)
	case time.Time:
		return t.Format(time.RFC3339)
	default:
		return fmt.Sprintf("%v", t)
	}
}

// sanitize 清理文件名中的非法字符。
func sanitize(s string) string {
	if s == "" {
		return "row"
	}
	replacer := strings.NewReplacer("/", "_", "\\", "_", ":", "_", "*", "_", "?", "_", "\"", "_", "<", "_", ">", "_", "|", "_")
	return replacer.Replace(s)
}

// ============================================================
// 上传
// ============================================================

// uploadFile 上传本地文件到服务端（multipart）。
func uploadFile(base string, vdbID int64, path, apiKey, uid string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()

	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	fw, err := w.CreateFormFile("file", filepath.Base(path))
	if err != nil {
		return err
	}
	if _, err := io.Copy(fw, f); err != nil {
		return err
	}
	w.Close()

	return doUpload(base, vdbID, w.FormDataContentType(), &buf, apiKey, uid)
}

// uploadBytes 上传内存字节作为文件到服务端。
func uploadBytes(base string, vdbID int64, fileName string, data []byte, apiKey, uid string) error {
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	fw, err := w.CreateFormFile("file", fileName)
	if err != nil {
		return err
	}
	if _, err := fw.Write(data); err != nil {
		return err
	}
	w.Close()

	return doUpload(base, vdbID, w.FormDataContentType(), &buf, apiKey, uid)
}

func doUpload(base string, vdbID int64, contentType string, body *bytes.Buffer, apiKey, uid string) error {
	url := fmt.Sprintf("%s/api/v1/vdb/upload?id=%d", base, vdbID)
	req, err := http.NewRequest("POST", url, body)
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", contentType)
	if apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+apiKey)
	} else if uid != "" {
		req.Header.Set("X-UID", uid)
	}

	client := &http.Client{Timeout: 30 * time.Minute}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("服务端返回 %d", resp.StatusCode)
	}
	return nil
}

func fatal(msg string) {
	fmt.Fprintln(os.Stderr, msg)
	os.Exit(1)
}
