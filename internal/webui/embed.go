// Package webui 内嵌网页后台静态资源（登录页、管理页、CSS、JS、字体）。
//
// 前端文件打包进二进制，运行时通过 http.FS 提供，无需额外部署目录。
package webui

import (
	"embed"
	"io/fs"
	"net/http"
)

//go:embed static
var staticFS embed.FS

// StaticFS 返回可被 http.FileServer 使用的只读文件系统（根为 static/）。
func StaticFS() http.FileSystem {
	sub, err := fs.Sub(staticFS, "static")
	if err != nil {
		// embed 路径固定，正常不会失败
		panic(err)
	}
	return http.FS(sub)
}

// Page 返回指定 HTML 页面的内容（如 login.html / index.html）。
func Page(name string) ([]byte, error) {
	return staticFS.ReadFile("static/" + name)
}
