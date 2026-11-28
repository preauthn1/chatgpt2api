package protocol

import (
	"regexp"
	"strings"
)

// ChatGPT 网页端在回答里会夹带"小组件 DSL"（<box>/<row>/<text>/<icon>…），
// 浏览器用它渲染卡片。API 客户端拿到这些标签就是垃圾，这里把它压平成纯文本：
// 保留标签内部的可读内容与 markdown，丢掉标签本身和纯装饰标签。
var widgetTags = map[string]bool{
	"box": true, "row": true, "column": true, "grid": true, "grid-item": true,
	"card": true, "carousel": true, "text": true, "title": true, "subtitle": true,
	"icon": true, "divider": true, "badge": true, "spacer": true, "image": true,
	"chart": true, "table": true, "list": true, "list-item": true, "button": true,
	"link": true, "avatar": true, "progress": true, "skeleton": true, "accordion": true,
	"accordion-item": true, "tab": true, "tabs": true, "sheet": true, "callout": true,
	"asyncimage": true, "asyncimagecard": true, "video": true, "audio": true, "canvas": true,
}

// 装饰性标签：整段丢弃，不留空行噪音
var widgetVoidTags = map[string]bool{
	"icon": true, "divider": true, "spacer": true, "skeleton": true, "progress": true,
	"asyncimage": true, "asyncimagecard": true, "video": true, "audio": true,
}

var (
	widgetTagPattern  = regexp.MustCompile(`</?([a-zA-Z][a-zA-Z0-9-]*)((?:[^<>"']|"[^"]*"|'[^']*')*)/?>`)
	codeFencePattern  = regexp.MustCompile("(?s)```.*?```")
	blankLinePattern  = regexp.MustCompile(`\n{3,}`)
	widgetHintPattern = regexp.MustCompile(`(?i)<(box|row|column|grid|grid-item|card|carousel|badge|callout|asyncimage)\b`)
	// 未闭合的小组件标签（不跨行，避免误删后面的正文）
	danglingWidgetPattern = regexp.MustCompile(`(?i)<(box|row|column|grid|grid-item|card|carousel|badge|callout|asyncimage|text|title|icon|divider)\b[^>\n]*>?`)
)

// HasWidgetMarkup 判断文本里是否夹带了网页端小组件 DSL。
func HasWidgetMarkup(text string) bool { return widgetHintPattern.MatchString(text) }

// stripWidgetTags 把一组标签压平；代码块内的内容原样保留（避免吃掉用户要的 HTML/JSX）。
func stripWidgetTags(text string) string {
	if !HasWidgetMarkup(text) {
		return text
	}
	var out strings.Builder
	last := 0
	for _, loc := range codeFencePattern.FindAllStringIndex(text, -1) {
		out.WriteString(flattenWidgetSegment(text[last:loc[0]]))
		out.WriteString(text[loc[0]:loc[1]])
		last = loc[1]
	}
	out.WriteString(flattenWidgetSegment(text[last:]))
	return normalizeWidgetLines(out.String())
}

func flattenWidgetSegment(segment string) string {
	cleaned := widgetTagPattern.ReplaceAllStringFunc(segment, func(tag string) string {
		// 去掉开头的 "<" 或 "</"，再去掉结尾的 "/>" 或 ">"
		name := strings.TrimPrefix(strings.TrimPrefix(tag, "</"), "<")
		name = strings.TrimSuffix(strings.TrimSuffix(name, "/>"), ">")
		if index := strings.IndexAny(name, " \t\n/>"); index >= 0 {
			name = name[:index]
		}
		name = strings.ToLower(strings.TrimSpace(name))
		if !widgetTags[name] {
			return tag // 不认识的标签保持原样
		}
		if widgetVoidTags[name] && !strings.HasPrefix(tag, "</") {
			return ""
		}
		// 块级标签之间补换行，避免相邻文本粘连成一行
		if name == "box" || name == "row" || name == "column" || name == "grid" ||
			name == "grid-item" || name == "card" || name == "list-item" {
			return "\n"
		}
		return ""
	})
	// 上游重写/截断时会留下没闭合的 "<box attr" 尾巴，一并清掉
	return danglingWidgetPattern.ReplaceAllString(cleaned, "")
}

// normalizeWidgetLines 压平后规整空行：去掉标签留下的空行与行首缩进，
// 避免把 "27°C" 这类内容夹在一堆空白里。
func normalizeWidgetLines(text string) string {
	lines := strings.Split(text, "\n")
	result := make([]string, 0, len(lines))
	for _, line := range lines {
		trimmed := strings.TrimRight(strings.TrimLeft(line, " \t"), " \t")
		if strings.TrimSpace(trimmed) == "" {
			if len(result) > 0 && result[len(result)-1] != "" {
				result = append(result, "")
			}
			continue
		}
		result = append(result, trimmed)
	}
	for len(result) > 0 && result[len(result)-1] == "" {
		result = result[:len(result)-1]
	}
	return blankLinePattern.ReplaceAllString(strings.Join(result, "\n"), "\n\n")
}

// CleanWidgetText 供非流式响应使用：整段压平。
func CleanWidgetText(text string) string {
	return strings.TrimSpace(stripWidgetTags(text))
}

// WidgetStream 流式场景的状态化压平器：标签可能被切在两个分片之间，
// 这里缓存未闭合的片段，等完整标签到齐再决定丢还是留。
type WidgetStream struct {
	pending strings.Builder
	active  bool
}

// NewWidgetStream 依据首个分片判断是否真的含小组件 DSL。
func NewWidgetStream(first string) *WidgetStream {
	return &WidgetStream{active: HasWidgetMarkup(first)}
}

// Enabled 表示当前流是否按小组件处理。
func (w *WidgetStream) Enabled() bool { return w.active }

// Write 输入一个分片，返回可以立即下发的内容。
// 首个分片才决定是否启用；后续分片沿用该判定，避免逐片抖动。
func (w *WidgetStream) Write(chunk string) string {
	if !w.active {
		if !HasWidgetMarkup(chunk) {
			return chunk
		}
		w.active = true
	}
	w.pending.WriteString(chunk)
	buffered := w.pending.String()
	lastOpen := strings.LastIndexByte(buffered, '<')
	if lastOpen >= 0 && lastOpen > strings.LastIndexByte(buffered, '>') {
		// 末尾有未闭合标签：留到下一片
		head := buffered[:lastOpen]
		w.pending.Reset()
		w.pending.WriteString(buffered[lastOpen:])
		return stripWidgetTags(head)
	}
	w.pending.Reset()
	return stripWidgetTags(buffered)
}

// Flush 收尾，吐出剩余缓冲。
func (w *WidgetStream) Flush() string {
	if !w.active || w.pending.Len() == 0 {
		return ""
	}
	rest := w.pending.String()
	w.pending.Reset()
	return stripWidgetTags(rest)
}
