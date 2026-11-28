package service

import "testing"

// /v1/chat/completions 与 /v1/responses 归一化后的 messages 可能完全一致，
// 缓存 key 必须带协议，否则会命中对方格式的缓存（#427）。
func TestProtocolCacheKeySeparatesProtocols(t *testing.T) {
	var ai AIService
	messages := []map[string]any{{"role": "user", "content": "hello"}}
	body := map[string]any{"model": "auto"}
	chat := ai.ProtocolCacheKey("tenant-a", "chat.completions", body, messages, false)
	responses := ai.ProtocolCacheKey("tenant-a", "responses", body, messages, false)
	if chat == responses {
		t.Fatal("chat.completions and responses share a cache key")
	}
	if chat != ai.ProtocolCacheKey("tenant-a", "chat.completions", body, messages, false) {
		t.Fatal("cache key is not stable")
	}
	if chat == ai.ProtocolCacheKey("tenant-a", "chat.completions", body, messages, true) {
		t.Fatal("stream and non-stream share a cache key")
	}
	if chat == ai.ProtocolCacheKey("tenant-a", "chat.completions", map[string]any{"model": "other"}, messages, false) {
		t.Fatal("different models share a cache key")
	}
}

// 不同密钥（tenant）之间不能共享缓存：否则 A 的响应会被 B 直接读到。
func TestProtocolCacheKeyIsolatesTenants(t *testing.T) {
	var ai AIService
	messages := []map[string]any{{"role": "user", "content": "hello"}}
	body := map[string]any{"model": "auto"}
	if ai.ProtocolCacheKey("tenant-a", "chat.completions", body, messages, false) ==
		ai.ProtocolCacheKey("tenant-b", "chat.completions", body, messages, false) {
		t.Fatal("different tenants share a cache key")
	}
}

// n 必须参与缓存 key，否则 n=2 的请求会拿到 n=1 的缓存（少返回候选）。
func TestProtocolCacheKeyIncludesN(t *testing.T) {
	var ai AIService
	messages := []map[string]any{{"role": "user", "content": "hello"}}
	one := map[string]any{"model": "auto", "n": 1}
	two := map[string]any{"model": "auto", "n": 2}
	if ai.ProtocolCacheKey("t", "chat.completions", one, messages, false) ==
		ai.ProtocolCacheKey("t", "chat.completions", two, messages, false) {
		t.Fatal("n is not part of the cache key")
	}
}
