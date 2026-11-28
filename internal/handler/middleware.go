package handler

import (
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/preauthn1/chatgpt2api/internal/config"
	"github.com/preauthn1/chatgpt2api/internal/service"
	"github.com/gin-gonic/gin"
)

func Identity(auth *service.AuthService) gin.HandlerFunc {
	return func(c *gin.Context) {
		authorization := c.GetHeader("Authorization")
		if authorization == "" && c.GetHeader("x-api-key") != "" {
			authorization = "Bearer " + c.GetHeader("x-api-key")
		}
		identity, err := auth.Authenticate(c.Request.Context(), authorization, true)
		if err != nil {
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"detail": gin.H{"error": service.ErrUnauthorized.Error()}})
			return
		}
		c.Set("identity", identity)
		c.Next()
	}
}

func Admin(c *gin.Context) {
	identity, exists := c.Get("identity")
	if !exists || identity.(service.Identity).Role != "admin" {
		c.AbortWithStatusJSON(http.StatusForbidden, gin.H{"detail": gin.H{"error": "需要管理员权限才能执行这个操作"}})
		return
	}
	c.Next()
}

func LimitBody(cfg *config.Config) gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, cfg.MaxUploadMB<<20)
		c.Next()
	}
}

// CORS 只回显白名单内的来源；未配置白名单时回显请求来源（不带凭据），
// 不再无条件写 "*"，避免任意站点在浏览器里直读管理接口响应。
func CORS(origins []string) gin.HandlerFunc {
	allowed := make(map[string]bool, len(origins))
	for _, origin := range origins {
		if trimmed := strings.TrimSpace(origin); trimmed != "" {
			allowed[strings.TrimSuffix(trimmed, "/")] = true
		}
	}
	return func(c *gin.Context) {
		origin := strings.TrimSuffix(c.GetHeader("Origin"), "/")
		if origin != "" && allowed[origin] {
			c.Header("Access-Control-Allow-Origin", origin)
			c.Header("Vary", "Origin")
		}
		c.Header("Access-Control-Allow-Headers", "Authorization, Content-Type, x-api-key, anthropic-version")
		c.Header("Access-Control-Allow-Methods", "GET, POST, DELETE, OPTIONS")
		if c.Request.Method == http.MethodOptions {
			c.AbortWithStatus(http.StatusNoContent)
			return
		}
		c.Next()
	}
}

// RateLimit 按密钥做每分钟固定窗口限流（0 = 关闭），超限返回 429 + Retry-After。
func RateLimit(perMinute int) gin.HandlerFunc {
	if perMinute <= 0 {
		return func(c *gin.Context) { c.Next() }
	}
	type window struct {
		start time.Time
		count int
	}
	var mu sync.Mutex
	windows := map[string]*window{}
	windowLength := time.Minute
	return func(c *gin.Context) {
		key := "anonymous"
		if value, exists := c.Get("identity"); exists {
			if ident, ok := value.(service.Identity); ok && ident.ID != "" {
				key = ident.ID
			}
		}
		mu.Lock()
		now := time.Now()
		item, ok := windows[key]
		if !ok || now.Sub(item.start) >= windowLength {
			item = &window{start: now}
			windows[key] = item
		}
		item.count++
		count, elapsed := item.count, now.Sub(item.start)
		if len(windows) > 4096 {
			for id, candidate := range windows {
				if now.Sub(candidate.start) >= windowLength {
					delete(windows, id)
				}
			}
		}
		mu.Unlock()
		if count > perMinute {
			retry := int((windowLength - elapsed).Seconds()) + 1
			c.Header("Retry-After", strconv.Itoa(retry))
			c.AbortWithStatusJSON(http.StatusTooManyRequests, gin.H{"detail": gin.H{"error": "请求过于频繁，请稍后重试"}})
			return
		}
		c.Next()
	}
}

func identity(c *gin.Context) service.Identity {
	value, _ := c.Get("identity")
	return value.(service.Identity)
}

func writeResult(c *gin.Context, value any, err error) {
	if err != nil {
		writeError(c, http.StatusInternalServerError, err)
		return
	}
	c.JSON(http.StatusOK, value)
}

func writeError(c *gin.Context, status int, err error) {
	c.JSON(status, gin.H{"detail": gin.H{"error": err.Error()}})
}
