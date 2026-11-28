package protocol

import (
	"encoding/json"
	"encoding/xml"
	"fmt"
	"strings"
)

type ToolCall struct {
	Name      string
	Arguments map[string]any
}
type toolXMLCall struct {
	ToolName   string            `xml:"tool_name"`
	Name       string            `xml:"name"`
	Function   string            `xml:"function"`
	Parameters toolXMLParameters `xml:"parameters"`
	Input      toolXMLParameters `xml:"input"`
	Arguments  toolXMLParameters `xml:"arguments"`
}
type toolXMLParameters struct {
	Text   string             `xml:",chardata"`
	Values []toolXMLParameter `xml:",any"`
}
type toolXMLParameter struct {
	XMLName xml.Name
	Text    string `xml:",chardata"`
}

func WithToolPrompt(messages []map[string]any, tools any, choice any) []map[string]any {
	items, ok := tools.([]any)
	if !ok || len(items) == 0 {
		return messages
	}
	blocks := strings.Builder{}
	for _, raw := range items {
		tool, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		function, _ := tool["function"].(map[string]any)
		name := fmt.Sprint(function["name"])
		if name == "<nil>" {
			name = fmt.Sprint(tool["name"])
		}
		if name == "" || name == "<nil>" {
			continue
		}
		schema := function["parameters"]
		if schema == nil {
			schema = tool["parameters"]
		}
		if schema == nil {
			schema = tool["input_schema"]
		}
		description := function["description"]
		if description == nil {
			description = tool["description"]
		}
		encoded, _ := json.Marshal(schema)
		blocks.WriteString("Tool: " + name + "\nDescription: " + fmt.Sprint(description) + "\nParameters: " + string(encoded) + "\n")
	}
	if blocks.Len() == 0 {
		return messages
	}
	required := choice == "any" || choice == "tool" || choice == "function" || choice == "required"
	if value, ok := choice.(map[string]any); ok {
		switch value["type"] {
		case "any", "tool", "function", "required":
			required = true
		}
	}
	requirement := "Use a provided tool whenever it matches the request."
	if required {
		requirement = "You must call one or more provided tools."
	}
	prompt := "The client provides these tools:\n" + blocks.String() + requirement + "\nTo call tools, output only: <tool_calls><tool_call><tool_name>NAME</tool_name><parameters><PARAM>VALUE</PARAM></parameters></tool_call></tool_calls>"
	result := append([]map[string]any{{"role": "system", "content": prompt}}, messages...)
	if !required {
		return result
	}
	// required/指定函数时必须真的调用：把硬性格式要求贴到最后一条 user 消息上，
	// 只写在 system 里网页端模型经常忽略（实测 tool_choice=required 会直接正常作答）。
	for index := len(result) - 1; index >= 0; index-- {
		if role, _ := result[index]["role"].(string); role != "user" {
			continue
		}
		existing := stringifyContent(result[index]["content"])
		result[index] = map[string]any{
			"role": "user",
			"content": existing + "\n\n[tool mode] Do not answer in prose. Call the tool now and reply with only " +
				"<tool_calls><tool_call><tool_name>NAME</tool_name><parameters>{...}</parameters></tool_call></tool_calls>",
		}
		break
	}
	return result
}

// stringifyContent 把消息 content（字符串或多模态数组）还原成纯文本，便于追加指令。
func stringifyContent(content any) string {
	if text, ok := content.(string); ok {
		return text
	}
	if parts, ok := content.([]any); ok {
		builder := strings.Builder{}
		for _, raw := range parts {
			part, ok := raw.(map[string]any)
			if !ok {
				continue
			}
			if text, ok := part["text"].(string); ok {
				builder.WriteString(text)
			}
		}
		return builder.String()
	}
	return fmt.Sprint(content)
}

// ToolChoiceRequired 判断调用方是否强制要求调用工具
// （OpenAI 的 required / any / 指定 function，Anthropic 的 type=any|tool）。
func ToolChoiceRequired(choice any) bool {
	switch value := choice.(type) {
	case string:
		normalized := strings.ToLower(strings.TrimSpace(value))
		return normalized == "required" || normalized == "any" || normalized == "tool"
	case map[string]any:
		kind := strings.ToLower(strings.TrimSpace(fmt.Sprint(value["type"])))
		if kind == "required" || kind == "any" || kind == "tool" || kind == "function" {
			return true
		}
		if _, ok := value["function"]; ok {
			return true
		}
	}
	return false
}

func ParseToolCalls(text string) []ToolCall {
	decoder := xml.NewDecoder(strings.NewReader(text))
	result := []ToolCall{}
	for {
		token, err := decoder.Token()
		if err != nil {
			break
		}
		start, ok := token.(xml.StartElement)
		if !ok || start.Name.Local != "tool_call" && start.Name.Local != "function_call" && start.Name.Local != "invoke" {
			continue
		}
		raw := toolXMLCall{}
		if decoder.DecodeElement(&raw, &start) != nil {
			continue
		}
		name := raw.ToolName
		if name == "" {
			name = raw.Name
		}
		if name == "" {
			name = raw.Function
		}
		if name == "" {
			continue
		}
		parameters := raw.Parameters
		if parameters.Text == "" && len(parameters.Values) == 0 {
			parameters = raw.Input
		}
		if parameters.Text == "" && len(parameters.Values) == 0 {
			parameters = raw.Arguments
		}
		arguments := map[string]any{}
		if json.Unmarshal([]byte(parameters.Text), &arguments) != nil {
			for _, parameter := range parameters.Values {
				var value any
				if json.Unmarshal([]byte(parameter.Text), &value) != nil {
					value = parameter.Text
				}
				arguments[parameter.XMLName.Local] = value
			}
		}
		result = append(result, ToolCall{Name: name, Arguments: arguments})
	}
	return result
}
func VisibleToolText(text string) string {
	if index := strings.Index(text, "<tool_calls"); index >= 0 {
		return text[:index]
	}
	return text
}
