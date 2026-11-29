package handler

import (
	"regexp"
	"strings"
)

// 匹配本服务生成的图片地址（可带旧的 exp/sig 查询串）。
// 只匹配完整 http(s) URL，或整个字符串就是站内相对路径；不匹配错误信息里的本地文件路径（/app/data/images/...）。
var storedImageURLPattern = regexp.MustCompile(`https?://[^\s"'<>()/]+(?:/[^\s"'<>()?]*)?/(?:images|image-thumbnails)/[A-Za-z0-9_./-]+\.(?:png|jpe?g|webp|gif)(?:\?[A-Za-z0-9_=&%.-]*)?|^/(?:images|image-thumbnails)/[A-Za-z0-9_./-]+\.(?:png|jpe?g|webp|gif)(?:\?[A-Za-z0-9_=&%.-]*)?$`)

// signStoredURL 给库里保存的（未签名或已过期的）图片地址重新签名。
// 只处理本服务的 /images 与 /image-thumbnails 路径，其他地址原样返回。
func signStoredURL(raw string) string {
	if imageSignSecret == "" || raw == "" {
		return raw
	}
	if !strings.Contains(raw, "/images/") && !strings.Contains(raw, "/image-thumbnails/") {
		return raw
	}
	if strings.HasPrefix(raw, "/") {
		signed := signAbsoluteURL("http://local" + raw)
		return strings.TrimPrefix(signed, "http://local")
	}
	return signAbsoluteURL(raw)
}

// signStoredValue 递归处理会话/任务里保存的任意 JSON 值，
// 把其中出现的本服务图片地址替换成带新签名的地址。
func signStoredValue(value any) any {
	if imageSignSecret == "" {
		return value
	}
	switch v := value.(type) {
	case string:
		if !strings.Contains(v, "/images/") && !strings.Contains(v, "/image-thumbnails/") {
			return v
		}
		return storedImageURLPattern.ReplaceAllStringFunc(v, signStoredURL)
	case []any:
		out := make([]any, len(v))
		for i, item := range v {
			out[i] = signStoredValue(item)
		}
		return out
	case map[string]any:
		out := make(map[string]any, len(v))
		for key, item := range v {
			out[key] = signStoredValue(item)
		}
		return out
	default:
		return value
	}
}
