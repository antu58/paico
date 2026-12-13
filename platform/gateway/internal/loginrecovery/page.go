package loginrecovery

import (
	"html/template"
	"net/http"
	"strings"
)

// WritePage handles top-level browser failures. API callers retain JSON errors.
// target must be supplied by the client's own validated application configuration.
func WritePage(w http.ResponseWriter, r *http.Request, status int, target string) bool {
	if !strings.Contains(r.Header.Get("Accept"), "text/html") {
		return false
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; base-uri 'none'; frame-ancestors 'none'; form-action 'none'")
	w.WriteHeader(status)
	title, detail := "请重新连接此应用", "这次登录链接已失效，或不属于当前浏览器。点击下方按钮继续；如果你已登录，系统会使用现有登录状态。"
	if status >= 500 {
		title = "暂时无法完成登录"
		detail = "登录服务暂时不可用。请稍后点击下方按钮重试，系统会重新确认你的登录状态。"
	}
	_ = page.Execute(w, struct{ Target, Title, Detail string }{target, title, detail})
	return true
}

var page = template.Must(template.New("login-recovery").Parse(`<!doctype html><html lang="zh-CN"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><title>继续访问应用</title><style>body{font-family:system-ui,sans-serif;background:#f3f7f5;color:#183d32;margin:0;padding:12vh 24px}main{max-width:560px;margin:auto;background:white;padding:40px;border-radius:16px}p{line-height:1.8;color:#52675f}a{display:inline-block;padding:12px 22px;background:#17634d;color:white;border-radius:8px;text-decoration:none}</style></head><body><main><h1>{{.Title}}</h1><p>{{.Detail}}</p><a href="{{.Target}}">继续访问应用</a></main></body></html>`))
