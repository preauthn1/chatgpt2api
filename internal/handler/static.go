package handler

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/gin-gonic/gin"
)

func Static(root string) gin.HandlerFunc {
	return func(c *gin.Context) {
		if c.Request.Method != http.MethodGet && c.Request.Method != http.MethodHead {
			c.Status(http.StatusNotFound)
			return
		}
		base, _ := filepath.Abs(root)
		requested, _ := filepath.Abs(filepath.Join(base, filepath.FromSlash(strings.TrimPrefix(c.Request.URL.Path, "/"))))
		if requested != base && !strings.HasPrefix(requested, base+string(os.PathSeparator)) {
			c.Status(http.StatusNotFound)
			return
		}
		// 解析真实路径后再做一次包含校验，防止 web 目录内的符号链接指向目录外（F-03）。
		if real, err := filepath.EvalSymlinks(requested); err == nil {
			realBase, _ := filepath.EvalSymlinks(base)
			if real != realBase && !strings.HasPrefix(real, realBase+string(os.PathSeparator)) {
				c.Status(http.StatusNotFound)
				return
			}
		}
		// 前端无构建、文件名不带哈希，要求浏览器每次按 Last-Modified 校验，发布后立即生效
		c.Header("Cache-Control", "no-cache")
		securityHeaders(c)
		if info, err := os.Stat(requested); err == nil && !info.IsDir() {
			c.File(requested)
			return
		}
		if strings.HasPrefix(c.Request.URL.Path, "/assets/") || filepath.Ext(c.Request.URL.Path) != "" {
			c.Status(http.StatusNotFound)
			return
		}
		index := filepath.Join(base, "index.html")
		if _, err := os.Stat(index); err != nil {
			c.Status(http.StatusNotFound)
			return
		}
		c.File(index)
	}
}

// contentSecurityPolicy 只允许同源脚本（第三方依赖已在 web/vendor 本地化，E-03）。
// Alpine 标准版需要 unsafe-eval；importmap 与网关注入的引导脚本是内联脚本，需要 unsafe-inline。
// 图片/音频可能来自 public_base_url 指向的其他 https 域名。
const contentSecurityPolicy = "default-src 'self'; script-src 'self' 'unsafe-inline' 'unsafe-eval'; style-src 'self' 'unsafe-inline'; img-src 'self' data: blob: https:; media-src 'self' data: blob: https:; connect-src 'self' https://raw.githubusercontent.com; font-src 'self' data:; object-src 'none'; base-uri 'none'; frame-ancestors 'none'; form-action 'self'"

func securityHeaders(c *gin.Context) {
	c.Header("Content-Security-Policy", contentSecurityPolicy)
	c.Header("X-Content-Type-Options", "nosniff")
	c.Header("Referrer-Policy", "same-origin")
	c.Header("X-Frame-Options", "DENY")
}
