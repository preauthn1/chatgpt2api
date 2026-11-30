package upstream

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"strings"
	"time"

	"github.com/google/uuid"
	_ "golang.org/x/image/bmp"
	_ "golang.org/x/image/tiff"
	_ "golang.org/x/image/webp"
)

// ConvertThinkingEffort 保留上游支持的完整档位。不同套餐/模型开放的档位不同
// （免费号常见 standard / extended，Pro/Codex 还可能支持 low / medium / high /
// xhigh / max / ultra），这里只把别名归一化，其余非空值原样透传。
func ConvertThinkingEffort(value string) string {
	value = strings.ToLower(strings.TrimSpace(value))
	switch value {
	case "", "auto", "default":
		return ""
	case "extra-high", "extra_high":
		return "xhigh"
	default:
		return value
	}
}

func (u *OpenAIBackendAPI) convertMessage(ctx context.Context, message map[string]any) (map[string]any, error) {
	role, _ := message["role"].(string)
	if role == "" {
		role = "user"
	}
	// 工具调用协议对齐：网页端没有 tool 角色，也没有"assistant 只带 tool_calls"的消息。
	// - role=tool  → 并入 user 文本 "Tool result (name): {...}"
	// - assistant + tool_calls 且 content 为空 → 渲染成 <tool_calls> XML 作为该轮文本
	if role == "tool" {
		name, _ := message["name"].(string)
		if name == "" {
			name, _ = message["tool_call_id"].(string)
		}
		text := plainContentText(message["content"])
		role = "user"
		message = map[string]any{"role": "user", "content": "Tool result (" + name + "):\n" + text}
	} else if message["content"] == nil {
		if calls, ok := message["tool_calls"].([]any); ok && len(calls) > 0 {
			message = map[string]any{"role": role, "content": renderToolCalls(calls)}
		} else {
			message = map[string]any{"role": role, "content": ""}
		}
	}
	parts := []any{}
	attachments := []map[string]any{}
	switch content := message["content"].(type) {
	case string:
		parts = append(parts, content)
	case []any:
		text := strings.Builder{}
		for _, raw := range content {
			item, _ := raw.(map[string]any)
			if item["type"] == "text" || item["type"] == "input_text" {
				text.WriteString(fmt.Sprint(item["text"]))
			}
			if item["type"] == "image" {
				data, ok := item["data"].([]byte)
				if !ok {
					return nil, errors.New("image data must be bytes")
				}
				width, height, mimeType, err := imageMetadata(data)
				if err != nil {
					return nil, err
				}
				name, _ := item["name"].(string)
				if name == "" {
					name = "image.png"
				}
				uploaded, err := u.Upload(ctx, data, width, height, mimeType, name)
				if err != nil {
					return nil, err
				}
				fileID := fmt.Sprint(uploaded["file_id"])
				parts = append(parts, map[string]any{"content_type": "image_asset_pointer", "asset_pointer": "sediment://" + fileID, "width": width, "height": height, "size_bytes": len(data)})
				attachment := map[string]any{"id": fileID, "name": name, "size": len(data), "width": width, "height": height, "mime_type": mimeType, "source": "local"}
				if libraryID, ok := uploaded["library_file_id"].(string); ok && libraryID != "" {
					attachment["library_file_id"] = libraryID
				}
				attachments = append(attachments, attachment)
			}
		}
		if text.Len() > 0 {
			parts = append(parts, text.String())
		}
	default:
		return nil, errors.New("only string or list message content is supported")
	}
	contentType := "text"
	if len(attachments) > 0 {
		contentType = "multimodal_text"
	}
	messageID := uuid.NewString()
	metadata := map[string]any{}
	if role == "user" {
		metadata["automation_creation_attribution"] = map[string]any{"origin": "conversation", "flow_id": messageID}
	}
	if len(attachments) > 0 {
		metadata["attachments"] = attachments
	}
	if settings, ok := message["image_generation_settings"]; ok && settings != nil {
		metadata["image_generation_settings"] = settings
	}
	return map[string]any{"id": messageID, "author": map[string]any{"role": role, "name": nil, "metadata": map[string]any{}}, "create_time": float64(time.Now().UnixNano()) / 1e9, "update_time": nil, "content": map[string]any{"content_type": contentType, "parts": parts}, "metadata": metadata, "channel": nil, "recipient": "all", "status": "finished_successfully", "end_turn": nil, "weight": 1}, nil
}

// ErrNoAssistantText 表示上游 SSE 正常结束但没有助手文字。常见于模型在普通对话里
// 直接调用了生图工具（回复内容是图片而不是文字）。
var ErrNoAssistantText = errors.New("ChatGPT SSE completed without assistant text")

func readConversationSSE(reader io.Reader, delta func(string) error) (string, error) {
	return readConversationSSEWithTextRequirement(reader, delta, true)
}

func readConversationSSEWithTextRequirement(reader io.Reader, delta func(string) error, requireText bool, createdCallbacks ...func(string) error) (string, error) {
	conversationID, _, _, err := readConversationSSEWithMessage(reader, delta, requireText, createdCallbacks...)
	return conversationID, err
}

// readConversationSSEWithMessage also returns the assistant message id seen on
// the stream, so callers that need to address that message afterwards (speech
// synthesis) can skip a second round trip to fetch the conversation.
func readConversationSSEWithMessage(reader io.Reader, delta func(string) error, requireText bool, createdCallbacks ...func(string) error) (string, string, string, error) {
	return readConversationSSEFull(reader, delta, requireText, nil, createdCallbacks...)
}

// imageToolMessage 判断事件里是否出现了生图工具调用或生图工具返回（模型在对话中画图）。
func imageToolMessage(event map[string]any) bool {
	candidates := []map[string]any{event}
	if value, ok := event["v"].(map[string]any); ok {
		candidates = append(candidates, value)
	}
	for _, candidate := range candidates {
		message, _ := candidate["message"].(map[string]any)
		if message == nil {
			continue
		}
		author, _ := message["author"].(map[string]any)
		name, _ := author["name"].(string)
		recipient, _ := message["recipient"].(string)
		metadata, _ := message["metadata"].(map[string]any)
		if strings.HasPrefix(recipient, "t2uay3k") || strings.HasPrefix(name, "t2uay3k") || name == "image_gen" || metadata["image_gen_async"] == true {
			return true
		}
	}
	return false
}

// readConversationSSEFull 与 readConversationSSEWithMessage 相同，另外通过 imageTool 报告本轮是否调用了生图工具。
func readConversationSSEFull(reader io.Reader, delta func(string) error, requireText bool, imageTool *bool, createdCallbacks ...func(string) error) (string, string, string, error) {
	var created func(string) error
	if len(createdCallbacks) > 0 {
		created = createdCallbacks[0]
	}
	scanner := bufio.NewScanner(reader)
	scanner.Buffer(make([]byte, 64*1024), 32*1024*1024)
	conversationID, current, messageID := "", "", ""
	eventCounts := map[string]int{}
	channels := map[string]bool{}
	upstreamError := ""
	started, createdSent := false, false
	for scanner.Scan() {
		line := scanner.Text()
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		value := strings.TrimPrefix(line, "data: ")
		if value == "[DONE]" {
			break
		}
		var event map[string]any
		if json.Unmarshal([]byte(value), &event) != nil {
			eventCounts["invalid_json"]++
			continue
		}
		eventType, _ := event["type"].(string)
		if eventType == "" {
			eventType = "event"
			if event["v"] != nil {
				eventType = "delta"
			}
		}
		eventCounts[eventType]++
		if imageTool != nil && !*imageTool && imageToolMessage(event) {
			*imageTool = true
		}
		if value := event["error"]; value != nil {
			upstreamError = fmt.Sprint(value)
		} else if value := event["error_code"]; value != nil {
			upstreamError = fmt.Sprint(value)
		}
		if id, ok := event["conversation_id"].(string); ok {
			conversationID = id
		}
		if nested, ok := event["v"].(map[string]any); ok {
			if id, ok := nested["conversation_id"].(string); ok {
				conversationID = id
			}
		}
		if !createdSent && conversationID != "" {
			createdSent = true
			if created != nil {
				if err := created(conversationID); err != nil {
					return conversationID, messageID, current, err
				}
			}
		}
		text := current
		message := assistantMessage(event)
		if message != nil {
			channels[fmt.Sprint(message["channel"])] = true
			id, _ := message["id"].(string)
			status, _ := message["status"].(string)
			if !started && (message["end_turn"] == true || strings.HasPrefix(status, "finished")) {
				continue
			}
			if messageID != "" && id != "" && id != messageID {
				continue
			}
			started = true
			if messageID == "" {
				messageID = id
			}
			if value := messageText(message); value != "" {
				text = value
			}
		} else if started {
			text = applyConversationTextPatch(event, current)
		} else {
			continue
		}
		if text == current {
			continue
		}
		next := text
		if strings.HasPrefix(text, current) {
			next = strings.TrimPrefix(text, current)
		} else {
			// 上游中途重写/自我纠正：append-only 的增量流无法表达"回退"，
			// 继续拼后缀只会得到交错重复的垃圾。这里不再发增量，
			// 由返回的权威全文（finalText）保证非流式结果正确。
			next = ""
		}
		current = text
		if next != "" && delta != nil {
			if err := delta(next); err != nil {
				return conversationID, messageID, current, err
			}
		}
	}
	if err := scanner.Err(); err != nil {
		return conversationID, messageID, current, err
	}
	if current == "" && requireText {
		return conversationID, messageID, current, fmt.Errorf("%w: conversation_id=%s, events=%v, assistant_channels=%v, upstream_error=%s", ErrNoAssistantText, defaultConversationID(conversationID), eventCounts, channels, defaultUpstreamError(upstreamError))
	}
	return conversationID, messageID, current, nil
}

func imageMetadata(data []byte) (int, int, string, error) {
	metadata, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return 0, 0, "", err
	}
	if format == "jpg" {
		format = "jpeg"
	}
	return metadata.Width, metadata.Height, "image/" + format, nil
}

func defaultConversationID(value string) string {
	if value == "" {
		return "unknown"
	}
	return value
}

func defaultUpstreamError(value string) string {
	if value == "" {
		return "none"
	}
	return value
}

func assistantMessage(event map[string]any) map[string]any {
	candidates := []map[string]any{event}
	if value, ok := event["v"].(map[string]any); ok {
		candidates = append(candidates, value)
	}
	for _, candidate := range candidates {
		message, _ := candidate["message"].(map[string]any)
		author, _ := message["author"].(map[string]any)
		metadata, _ := message["metadata"].(map[string]any)
		recipient, _ := message["recipient"].(string)
		channel, _ := message["channel"].(string)
		if author["role"] == "assistant" && (metadata["is_visually_hidden_from_conversation"] != true || channel == "final") && (recipient == "" || recipient == "all") && (channel == "" || channel == "final") {
			return message
		}
	}
	return nil
}

func messageText(message map[string]any) string {
	content, _ := message["content"].(map[string]any)
	parts, _ := content["parts"].([]any)
	result := strings.Builder{}
	for _, part := range parts {
		if text, ok := part.(string); ok {
			result.WriteString(text)
		}
	}
	if result.Len() == 0 {
		if text, ok := content["text"].(string); ok {
			result.WriteString(text)
		}
	}
	return result.String()
}

func applyConversationTextPatch(event map[string]any, current string) string {
	if event["p"] == "/message/content/parts/0" {
		value, _ := event["v"].(string)
		if event["o"] == "replace" {
			return value
		}
		return current + value
	}
	if value, ok := event["v"].(string); ok && event["p"] == nil && event["o"] == nil {
		return current + value
	}
	if values, ok := event["v"].([]any); ok {
		for _, raw := range values {
			if operation, ok := raw.(map[string]any); ok {
				current = applyConversationTextPatch(operation, current)
			}
		}
	}
	return current
}

// commonPrefixLen 返回两段文本的公共前缀字节长度（按 UTF-8 边界对齐）。
func commonPrefixLen(a, b string) int {
	limit := len(a)
	if len(b) < limit {
		limit = len(b)
	}
	index := 0
	for index < limit && a[index] == b[index] {
		index++
	}
	for index > 0 && index < len(a) && (a[index]&0xC0) == 0x80 {
		index--
	}
	return index
}

// plainContentText 把消息 content（字符串/多模态数组）还原成纯文本。
func plainContentText(content any) string {
	switch value := content.(type) {
	case string:
		return value
	case []any:
		builder := strings.Builder{}
		for _, raw := range value {
			item, ok := raw.(map[string]any)
			if !ok {
				continue
			}
			if text, ok := item["text"].(string); ok {
				builder.WriteString(text)
			}
		}
		return builder.String()
	default:
		if content == nil {
			return ""
		}
		return fmt.Sprint(content)
	}
}

// renderToolCalls 把 OpenAI 的 tool_calls 数组渲染成模型可继续的 XML 形式。
func renderToolCalls(calls []any) string {
	builder := strings.Builder{}
	builder.WriteString("<tool_calls>")
	for _, raw := range calls {
		call, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		function, _ := call["function"].(map[string]any)
		name := fmt.Sprint(function["name"])
		arguments := plainContentText(function["arguments"])
		if arguments == "" || arguments == "<nil>" {
			arguments = "{}"
		}
		builder.WriteString("<tool_call><tool_name>" + name + "</tool_name><parameters>" + arguments + "</parameters></tool_call>")
	}
	builder.WriteString("</tool_calls>")
	return builder.String()
}
