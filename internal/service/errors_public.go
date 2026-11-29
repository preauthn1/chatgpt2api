package service

import (
	"errors"
	"fmt"
	"log"
	"strings"

	chatgpt "github.com/preauthn1/chatgpt2api/internal/upstream"
)

// PublicErrorText 把错误转换成可以返回给调用方（含普通用户）的文本（A-01）：
// 上游 HTTP 错误只暴露状态码，正文与内部地址只写服务端日志；其余错误截断到 300 字符。
func PublicErrorText(err error) string {
	if err == nil {
		return ""
	}
	var upstreamErr *chatgpt.UpstreamHTTPError
	if errors.As(err, &upstreamErr) {
		log.Printf("upstream error: %s HTTP %d: %.500s", upstreamErr.Context, upstreamErr.StatusCode, upstreamErr.Body)
		return fmt.Sprintf("上游服务请求失败（HTTP %d），请稍后重试", upstreamErr.StatusCode)
	}
	message := err.Error()
	lower := strings.ToLower(message)
	if strings.Contains(lower, "backend-api/") || strings.Contains(lower, "chatgpt.com") || strings.Contains(lower, "proxyconnect") || strings.Contains(lower, "dial tcp") {
		log.Printf("upstream error: %.500s", message)
		return "上游服务请求失败，请稍后重试"
	}
	if len(message) > 300 {
		message = message[:300]
	}
	return message
}
