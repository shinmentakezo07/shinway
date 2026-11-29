package responses

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/tidwall/gjson"
)

func TestConvertOpenAIResponsesRequestToClaudeTextFormatJSONSchema(t *testing.T) {
	input := `{
		"model":"gpt-5",
		"instructions":"extract",
		"input":[{"role":"user","content":[{"type":"input_text","text":"hi"}]}],
		"text":{"format":{"type":"json_schema","name":"contact","schema":{"type":"object","properties":{"name":{"type":"string"}},"required":["name"],"additionalProperties":false}}}
	}`
	out := ConvertOpenAIResponsesRequestToClaude("claude-sonnet-4-5", []byte(input), false)

	if got := gjson.GetBytes(out, "output_config.format.type").String(); got != "json_schema" {
		t.Fatalf("output_config.format.type = %q, want json_schema", got)
	}
	if !gjson.GetBytes(out, "output_config.format.schema.properties.name").Exists() {
		t.Fatalf("schema was not preserved: %s", out)
	}
}

func TestConvertOpenAIResponsesRequestToClaudeTextFormatJSONObject(t *testing.T) {
	input := `{"model":"gpt-5","instructions":"x","input":[{"role":"user","content":"hi"}],"text":{"format":{"type":"json_object"}}}`
	out := ConvertOpenAIResponsesRequestToClaude("claude-sonnet-4-5", []byte(input), false)

	system := gjson.GetBytes(out, "system")
	if !system.Exists() {
		t.Fatalf("expected a system instruction for json_object: %s", out)
	}
	if !strings.Contains(system.String(), "JSON") {
		t.Fatalf("system instruction does not mention JSON: %s", out)
	}
}

func TestConvertOpenAIResponsesRequestToClaudeToolChoiceNoneRemovesTools(t *testing.T) {
	input := `{
		"model":"gpt-5",
		"input":[{"role":"user","content":"hi"}],
		"tools":[{"type":"function","name":"lookup","parameters":{"type":"object","properties":{}}}],
		"tool_choice":"none"
	}`
	out := ConvertOpenAIResponsesRequestToClaude("claude-sonnet-4-5", []byte(input), false)

	if gjson.GetBytes(out, "tools").Exists() {
		t.Fatalf("tools must be removed when tool_choice is none: %s", out)
	}
}

func TestConvertOpenAIResponsesRequestToClaudeDisablesParallelToolUse(t *testing.T) {
	input := `{
		"model":"gpt-5",
		"input":[{"role":"user","content":"hi"}],
		"tools":[{"type":"function","name":"lookup","parameters":{"type":"object","properties":{}}}],
		"parallel_tool_calls":false
	}`
	out := ConvertOpenAIResponsesRequestToClaude("claude-sonnet-4-5", []byte(input), false)

	if !gjson.GetBytes(out, "tool_choice.disable_parallel_tool_use").Bool() {
		t.Fatalf("disable_parallel_tool_use must be true: %s", out)
	}
}

func TestConvertClaudeResponseToOpenAIResponsesMaxTokensIncomplete(t *testing.T) {
	var param any
	original := []byte(`{"model":"gpt-5","max_output_tokens":50}`)

	ConvertClaudeResponseToOpenAIResponses(context.Background(), "m", original, nil,
		[]byte(`data: {"type":"message_start","message":{"id":"msg_1","model":"m","usage":{"input_tokens":10,"output_tokens":1}}}`), &param)
	out := ConvertClaudeResponseToOpenAIResponses(context.Background(), "m", original, nil,
		[]byte(`data: {"type":"message_delta","delta":{"stop_reason":"max_tokens"},"usage":{"output_tokens":50}}`), &param)
	out = append(out, ConvertClaudeResponseToOpenAIResponses(context.Background(), "m", original, nil,
		[]byte(`data: {"type":"message_stop"}`), &param)...)

	joined := ""
	for _, chunk := range out {
		joined += string(chunk)
	}
	if !strings.Contains(joined, `"type":"response.incomplete"`) {
		t.Fatalf("expected response.incomplete event, got: %s", joined)
	}
	if !strings.Contains(joined, `"status":"incomplete"`) {
		t.Fatalf("expected response status incomplete, got: %s", joined)
	}
	if !strings.Contains(joined, `"max_output_tokens"`) {
		t.Fatalf("expected incomplete_details.reason max_output_tokens, got: %s", joined)
	}
}

func TestConvertClaudeResponseToOpenAIResponsesNonStreamMaxTokensIncomplete(t *testing.T) {
	raw := []byte("data: {\"type\":\"message_start\",\"message\":{\"id\":\"msg_1\",\"model\":\"m\",\"usage\":{\"input_tokens\":10,\"output_tokens\":50}}}\n" +
		"data: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":\"max_tokens\"},\"usage\":{\"output_tokens\":50}}\n")

	out := ConvertClaudeResponseToOpenAIResponsesNonStream(context.Background(), "", nil, nil, raw, nil)
	if got := gjson.GetBytes(out, "status").String(); got != "incomplete" {
		t.Fatalf("status = %q, want incomplete", got)
	}
	if got := gjson.GetBytes(out, "incomplete_details.reason").String(); got != "max_output_tokens" {
		t.Fatalf("incomplete_details.reason = %q, want max_output_tokens", got)
	}
}

func TestTruncateClaudeMessagesToInputLimitDropsOldest(t *testing.T) {
	short := []byte(`{"role":"user","content":"ok"}`)
	long := bytes.Repeat([]byte("x"), 20000)
	big := []byte(`{"role":"user","content":"`)
	big = append(big, long...)
	big = append(big, []byte(`"}`)...)

	messages := [][]byte{short, big}
	// 200k-token budget * 4 bytes * 0.85 ~= 680KB; big is ~20KB so nothing drops.
	out := truncateClaudeMessagesToInputLimit(messages, "claude-sonnet-4-5")
	if len(out) != 2 {
		t.Fatalf("expected 2 messages, got %d", len(out))
	}

	// A payload whose total exceeds the default ~680KB byte budget must drop
	// leading messages while keeping the newest turn.
	huge := bytes.Repeat([]byte("y"), 300000)
	bigMsg := func() []byte {
		msg := []byte(`{"role":"user","content":"`)
		msg = append(msg, huge...)
		msg = append(msg, []byte(`"}`)...)
		return msg
	}
	overflow := [][]byte{bigMsg(), bigMsg(), bigMsg()}
	trimmed := truncateClaudeMessagesToInputLimit(overflow, "claude-sonnet-4-5")
	if len(trimmed) >= len(overflow) {
		t.Fatalf("expected truncation, got %d messages", len(trimmed))
	}
	if len(trimmed) == 0 {
		t.Fatalf("truncation must keep at least one message")
	}
	if !bytes.Contains(trimmed[len(trimmed)-1], []byte(`"role":"user"`)) {
		t.Fatalf("newest message must be preserved")
	}
}
