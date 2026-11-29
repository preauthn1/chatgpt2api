package handler

import (
	"errors"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/preauthn1/chatgpt2api/internal/config"
	"github.com/preauthn1/chatgpt2api/internal/service"
	"github.com/gin-gonic/gin"
)

// window 是固定时间窗口计数器。
type window struct {
	start time.Time
	count int
}

// authFailures 记录每个来源在一分钟窗口内的认证失败次数（F-01）。
var authFailures = newFailureLimiter(30, time.Minute)

type failureLimiter struct {
	mu      sync.Mutex
	limit   int
	window  time.Duration
	entries map[string]*window
}

func newFailureLimiter(limit int, length time.Duration) *failureLimiter {
	return &failureLimiter{limit: limit, window: length, entries: map[string]*window{}}
}

// blocked 返回该来源是否已超过失败上限，以及剩余等待秒数。
func (l *failureLimiter) blocked(key string) (bool, int) {
	l.mu.Lock()
	defer l.mu.Unlock()
	item, ok := l.entries[key]
	if !ok || time.Since(item.start) >= l.window {
		return false, 0
	}
	return item.count >= l.limit, int((l.window - time.Since(item.start)).Seconds()) + 1
}

func (l *failureLimiter) fail(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	item, ok := l.entries[key]
	if !ok || now.Sub(item.start) >= l.window {
		item = &window{start: now}
		l.entries[key] = item
	}
	item.count++
	if len(l.entries) > 8192 {
		for id, candidate := range l.entries {
			if now.Sub(candidate.start) >= l.window {
				delete(l.entries, id)
			}
		}
	}
}

// clientKey 取请求来源：只有直连地址是本机/内网（反向代理）时才信任 CF-Connecting-IP / X-Forwarded-For。
func clientKey(c *gin.Context) string {
	remote := c.RemoteIP()
	if ip, err := netip.ParseAddr(remote); err == nil && (ip.IsLoopback() || ip.IsPrivate()) {
		if value := strings.TrimSpace(c.GetHeader("CF-Connecting-IP")); value != "" {
			return value
		}
		if value := c.GetHeader("X-Forwarded-For"); value != "" {
			first, _, _ := strings.Cut(value, ",")
			if first = strings.TrimSpace(first); first != "" {
				return first
			}
		}
	}
	return remote
}

// authenticateLimited 统一处理带失败限流的认证；超过上限时直接 429，不再查询数据库。
func authenticateLimited(c *gin.Context, auth *service.AuthService, authorization string, touch bool) (service.Identity, bool) {
	key := clientKey(c)
	if blocked, retry := authFailures.blocked(key); blocked && !auth.IsAdminKey(authorization) {
		c.Header("Retry-After", strconv.Itoa(retry))
		c.AbortWithStatusJSON(http.StatusTooManyRequests, gin.H{"detail": gin.H{"error": "认证失败次数过多，请稍后重试"}})
		return service.Identity{}, false
	}
	identity, err := auth.Authenticate(c.Request.Context(), authorization, touch)
	if err != nil {
		if errors.Is(err, service.ErrUnauthorized) {
			authFailures.fail(key)
		}
		c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"detail": gin.H{"error": service.ErrUnauthorized.Error()}})
		return service.Identity{}, false
	}
	return identity, true
}

func Identity(auth *service.AuthService) gin.HandlerFunc {
	return func(c *gin.Context) {
		authorization := c.GetHeader("Authorization")
		if authorization == "" && c.GetHeader("x-api-key") != "" {
			authorization = "Bearer " + c.GetHeader("x-api-key")
		}
		identity, ok := authenticateLimited(c, auth, authorization, true)
		if !ok {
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
	c.JSON(status, gin.H{"detail": gin.H{"error": publicError(err)}})
}

// publicError 见 service.PublicErrorText。
func publicError(err error) string { return service.PublicErrorText(err) }
