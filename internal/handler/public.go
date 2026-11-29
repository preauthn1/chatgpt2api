package handler

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/preauthn1/chatgpt2api/internal/config"
	"github.com/preauthn1/chatgpt2api/internal/service"
	"github.com/gin-gonic/gin"
)

// 对外基址与图片链接签名由启动时注入，避免用请求 Host 拼 URL（Host 头注入）。
var (
	publicBaseURL   string
	imageSignSecret string
)

// ConfigurePublic 在进程启动时注入对外基址与图片签名密钥。
// base 为空时退回请求 Host（仅本地/内网使用）；secret 为空时不校验签名。
func ConfigurePublic(base, secret string) {
	publicBaseURL = strings.TrimSuffix(strings.TrimSpace(base), "/")
	imageSignSecret = strings.TrimSpace(secret)
	service.ImageURLSigner = signStoredURL
}

// signImagePath 给图片相对路径加过期时间与 HMAC 签名。
func signImagePath(path string) string {
	if imageSignSecret == "" {
		return path
	}
	expires := time.Now().Add(6 * time.Hour).Unix()
	mac := hmac.New(sha256.New, []byte(imageSignSecret))
	mac.Write([]byte(path + "|" + strconv.FormatInt(expires, 10)))
	sig := hex.EncodeToString(mac.Sum(nil))[:32]
	separator := "?"
	if strings.Contains(path, "?") {
		separator = "&"
	}
	return path + separator + "exp=" + strconv.FormatInt(expires, 10) + "&sig=" + sig
}

// verifyImageSignature 校验图片访问签名；未配置密钥时一律放行。
func verifyImageSignature(c *gin.Context, path string) bool {
	if imageSignSecret == "" {
		return true
	}
	expires := c.Query("exp")
	signature := c.Query("sig")
	if expires == "" || signature == "" {
		return false
	}
	value, err := strconv.ParseInt(expires, 10, 64)
	if err != nil || time.Now().Unix() > value || value > time.Now().Add(7*time.Hour).Unix() || len(signature) != 32 {
		return false
	}
	mac := hmac.New(sha256.New, []byte(imageSignSecret))
	mac.Write([]byte(path + "|" + expires))
	expected := hex.EncodeToString(mac.Sum(nil))[:32]
	return hmac.Equal([]byte(expected), []byte(signature))
}

// signAbsoluteURL 给已经拼好的绝对图片地址追加签名参数。
// 已带旧 exp/sig 的链接会被覆盖为新签名（历史记录里的过期链接读取时自动续签）。
func signAbsoluteURL(raw string) string {
	if imageSignSecret == "" || raw == "" {
		return raw
	}
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Path == "" {
		return raw
	}
	query := parsed.Query()
	expires := time.Now().Add(6 * time.Hour).Unix()
	mac := hmac.New(sha256.New, []byte(imageSignSecret))
	mac.Write([]byte(parsed.Path + "|" + strconv.FormatInt(expires, 10)))
	query.Set("exp", strconv.FormatInt(expires, 10))
	query.Set("sig", hex.EncodeToString(mac.Sum(nil))[:32])
	parsed.RawQuery = query.Encode()
	return parsed.String()
}

// handlerDefaultImageFormat 供非 AIHandler 的入口（任务/创作台）复用同一默认值。
func handlerDefaultImageFormat(cfg *config.Config) string {
	if cfg == nil {
		return "url"
	}
	if strings.EqualFold(strings.TrimSpace(cfg.Image.DefaultResponseFormat), "b64_json") {
		return "b64_json"
	}
	return "url"
}
