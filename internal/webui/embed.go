// Package webui 将编译后的前端控制台静态资源嵌入单个 Go 二进制并提供 SPA 路由回退。
package webui

import (
	"embed"
	"io/fs"
	"net/http"
	"path"
	"strings"
)

//go:embed all:dist
var distFS embed.FS

// Handler 返回内嵌前端控制台的 HTTP 处理器；支持静态资源缓存与 SPA History 回退。
func Handler() http.Handler {
	sub, err := fs.Sub(distFS, "dist")
	if err != nil {
		return missingBuildHandler()
	}
	fileServer := http.FileServer(http.FS(sub))

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			http.Error(w, "Method Not Allowed", http.StatusMethodNotAllowed)
			return
		}
		cleaned := path.Clean("/" + r.URL.Path)
		rel := strings.TrimPrefix(cleaned, "/")

		if rel != "" && rel != "." {
			if info, err := fs.Stat(sub, rel); err == nil && !info.IsDir() {
				if strings.HasPrefix(rel, "assets/") {
					w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
				}
				fileServer.ServeHTTP(w, r)
				return
			}
		}

		indexBytes, err := fs.ReadFile(sub, "index.html")
		if err != nil {
			missingBuildHandler().ServeHTTP(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		_, _ = w.Write(indexBytes)
	})
}

func missingBuildHandler() http.Handler {
	const page = `<!doctype html><html lang="zh-CN"><head><meta charset="utf-8"><title>ByebyeOCS-Lite</title></head>
<body style="font-family:system-ui,sans-serif;max-width:560px;margin:64px auto;padding:0 20px;color:#182230;">
<h1>ByebyeOCS-Lite 服务已启动</h1>
<p>当前二进制未嵌入 Web 控制台构建产物。请先在 <code>web/</code> 目录构建前端资源，再重新编译 Go 程序。</p>
</body></html>`
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(page))
	})
}
