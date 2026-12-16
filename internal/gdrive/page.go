package gdrive

import (
	"html"
	"io"
	"net/http"
	"strings"

	"termipug/internal/i18n"
)

const pageHTML = `<!DOCTYPE html>
<html lang="{{lang}}"><head><meta charset="utf-8">
<meta name="viewport" content="width=device-width,initial-scale=1">
<title>{{title}} - Termipug</title>
<style>
body{margin:0;min-height:100vh;display:grid;place-items:center;background:#17181c;color:#f0efec;font:16px/1.6 'Segoe UI Variable Text','Segoe UI',system-ui,sans-serif}
main{box-sizing:border-box;width:min(440px,calc(100vw - 32px));padding:32px;background:#212329;border:1px solid #2e3138;border-radius:12px}
b{color:#e8b97a}
h1{margin:12px 0 8px;font-size:22px;line-height:1.3;font-weight:600}
p{margin:0;color:#c6c8ce;overflow-wrap:anywhere}
</style></head>
<body><main><b>Termipug</b><h1>{{title}}</h1><p>{{text}}</p></main></body></html>
`

// writePage sends the small page shown after Google redirects back. title and
// text are plain text and are escaped here.
func writePage(w http.ResponseWriter, status int, title, text string) {
	h := w.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Cache-Control", "no-store")
	h.Set("Connection", "close")
	w.WriteHeader(status)
	_, _ = io.WriteString(w, strings.NewReplacer(
		"{{lang}}", i18n.Lang(),
		"{{title}}", html.EscapeString(title),
		"{{text}}", html.EscapeString(text),
	).Replace(pageHTML))
}
