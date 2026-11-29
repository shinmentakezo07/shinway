package chat_completions

import (
	"context"
	"strings"
	"testing"

	"github.com/tidwall/gjson"
)

func TestConvertOpenAIRequestToClaudePrefersMaxCompletionTokens(t *testing.T) {
	input := `{"model":"gpt-5","max_tokens":100,"max_completion_tokens":2048,"messages":[{"role":"user","content":"hi"}]}`
	out := ConvertOpenAIRequestToClaude("claude-sonnet-4-5", []byte(input), false)

	if got := gjson.GetBytes(out, "max_tokens").Int(); got != 2048 {
		t.Fatalf("max_tokens = %d, want 2048 from max_completion_tokens", got)
	}
}

func TestConvertOpenAIRequestToClaudeToolChoiceNoneRemovesTools(t *testing.T) {
	input := `{
		"model":"gpt-5",
		"messages":[{"role":"user","content":"hi"}],
		"tools":[{"type":"function","function":{"name":"lookup","parameters":{"type":"object","properties":{}}}}],
		"tool_choice":"none"
	}`
	out := ConvertOpenAIRequestToClaude("claude-sonnet-4-5", []byte(input), false)

	if gjson.GetBytes(out, "tools").Exists() {
		t.Fatalf("tools must be removed when tool_choice is none: %s", out)
	}
	if gjson.GetBytes(out, "tool_choice").Exists() {
		t.Fatalf("tool_choice must be removed when tool_choice is none: %s", out)
	}
}

func TestConvertOpenAIRequestToClaudeDisablesParallelToolUse(t *testing.T) {
	input := `{
		"model":"gpt-5",
		"messages":[{"role":"user","content":"hi"}],
		"tools":[{"type":"function","function":{"name":"lookup","parameters":{"type":"object","properties":{}}}}],
		"parallel_tool_calls":false
	}`
	out := ConvertOpenAIRequestToClaude("claude-sonnet-4-5", []byte(input), false)

	if !gjson.GetBytes(out, "tool_choice.disable_parallel_tool_use").Bool() {
		t.Fatalf("disable_parallel_tool_use must be true: %s", out)
	}
}

func TestConvertOpenAIRequestToClaudeMapsJSONSchemaResponseFormat(t *testing.T) {
	input := `{
		"model":"gpt-5",
		"messages":[{"role":"user","content":"hi"}],
		"response_format":{
			"type":"json_schema",
			"json_schema":{"name":"contact","schema":{"type":"object","properties":{"name":{"type":"string"}},"required":["name"],"additionalProperties":false}}
		}
	}`
	out := ConvertOpenAIRequestToClaude("claude-sonnet-4-5", []byte(input), false)

	if got := gjson.GetBytes(out, "output_config.format.type").String(); got != "json_schema" {
		t.Fatalf("output_config.format.type = %q, want json_schema", got)
	}
	if !gjson.GetBytes(out, "output_config.format.schema.properties.name").Exists() {
		t.Fatalf("schema was not preserved: %s", out)
	}
}

func TestConvertOpenAIRequestToClaudeMapsJSONObjectResponseFormat(t *testing.T) {
	input := `{"model":"gpt-5","messages":[{"role":"user","content":"hi"}],"response_format":{"type":"json_object"}}`
	out := ConvertOpenAIRequestToClaude("claude-sonnet-4-5", []byte(input), false)

	system := gjson.GetBytes(out, "system")
	if !system.IsArray() || len(system.Array()) == 0 {
		t.Fatalf("expected a system instruction for json_object: %s", out)
	}
	if !strings.Contains(system.Array()[0].Get("text").String(), "JSON") {
		t.Fatalf("system instruction does not mention JSON: %s", out)
	}
}

func TestConvertClaudeResponseToOpenAIMapsRefusalStopReason(t *testing.T) {
	var param any
	out := ConvertClaudeResponseToOpenAI(
		context.Background(), "m", nil, nil,
		[]byte(`data: {"type":"message_delta","delta":{"stop_reason":"refusal"},"usage":{"output_tokens":1}}`),
		&param,
	)
	if len(out) != 1 {
		t.Fatalf("expected 1 chunk, got %d", len(out))
	}
	if got := gjson.GetBytes(out[0], "choices.0.finish_reason").String(); got != "content_filter" {
		t.Fatalf("finish_reason = %q, want content_filter", got)
	}
}

func TestConvertClaudeResponseToOpenAIIgnoresNullStopReason(t *testing.T) {
	var param any
	out := ConvertClaudeResponseToOpenAI(
		context.Background(), "m", nil, nil,
		[]byte(`data: {"type":"message_delta","delta":{"stop_reason":null},"usage":{"output_tokens":1}}`),
		&param,
	)
	if len(out) != 1 {
		t.Fatalf("expected 1 chunk, got %d", len(out))
	}
	if got := gjson.GetBytes(out[0], "choices.0.finish_reason").String(); got != "" {
		t.Fatalf("finish_reason = %q, want empty for null stop reason", got)
	}
}

func TestConvertClaudeResponseToOpenAIEmitsSignatureDelta(t *testing.T) {
	var param any
	out := ConvertClaudeResponseToOpenAI(
		context.Background(), "m", nil, nil,
		[]byte(`data: {"type":"content_block_delta","index":0,"delta":{"type":"signature_delta","signature":"sig-123"}}`),
		&param,
	)
	if len(out) != 1 {
		t.Fatalf("expected 1 chunk, got %d", len(out))
	}
	if got := gjson.GetBytes(out[0], "choices.0.delta.reasoning_signature").String(); got != "sig-123" {
		t.Fatalf("reasoning_signature = %q, want sig-123", got)
	}
}

func TestConvertClaudeResponseToOpenAIEmitsUsageChunkWhenRequested(t *testing.T) {
	original := []byte(`{"stream":true,"stream_options":{"include_usage":true}}`)
	var param any

	ConvertClaudeResponseToOpenAI(context.Background(), "m", original, nil,
		[]byte(`data: {"type":"message_start","message":{"id":"msg_1","model":"m","usage":{"input_tokens":10,"output_tokens":1}}}`), &param)
	ConvertClaudeResponseToOpenAI(context.Background(), "m", original, nil,
		[]byte(`data: {"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":5}}`), &param)
	out := ConvertClaudeResponseToOpenAI(context.Background(), "m", original, nil,
		[]byte(`data: {"type":"message_stop"}`), &param)

	if len(out) != 1 {
		t.Fatalf("expected 1 usage chunk, got %d", len(out))
	}
	if got := len(gjson.GetBytes(out[0], "choices").Array()); got != 0 {
		t.Fatalf("usage chunk choices length = %d, want 0", got)
	}
	if got := gjson.GetBytes(out[0], "usage.total_tokens").Int(); got != 15 {
		t.Fatalf("usage.total_tokens = %d, want 15", got)
	}
}

func TestConvertClaudeResponseToOpenAINonStreamSetsReasoningContent(t *testing.T) {
	raw := []byte("data: {\"type\":\"message_start\",\"message\":{\"id\":\"msg_1\",\"model\":\"m\"}}\n" +
		"data: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"thinking_delta\",\"thinking\":\"step\"}}\n" +
		"data: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":\"end_turn\"},\"usage\":{\"output_tokens\":1}}\n")

	out := ConvertClaudeResponseToOpenAINonStream(context.Background(), "", nil, nil, raw, nil)
	if got := gjson.GetBytes(out, "choices.0.message.reasoning_content").String(); got != "step" {
		t.Fatalf("reasoning_content = %q, want step", got)
	}
	if got := gjson.GetBytes(out, "choices.0.message.reasoning").String(); got != "step" {
		t.Fatalf("reasoning alias = %q, want step", got)
	}
}

func TestConvertClaudeResponseToOpenAIServerToolInputDoesNotEmitToolCall(t *testing.T) {
	var param any
	start := ConvertClaudeResponseToOpenAI(
		context.Background(), "m", nil, nil,
		[]byte(`data: {"type":"content_block_start","index":1,"content_block":{"type":"server_tool_use","id":"srvtoolu_1","name":"web_search","input":{}}}`),
		&param,
	)
	if len(start) != 1 {
		t.Fatalf("expected 1 annotation chunk, got %d", len(start))
	}
	if got := gjson.GetBytes(start[0], "choices.0.delta.annotations.0.type").String(); got != "server_tool_use" {
		t.Fatalf("annotation type = %q, want server_tool_use", got)
	}

	out := ConvertClaudeResponseToOpenAI(
		context.Background(), "m", nil, nil,
		[]byte(`data: {"type":"content_block_delta","index":1,"delta":{"type":"input_json_delta","partial_json":"{\"query\":\"x\"}"}}`),
		&param,
	)
	if len(out) != 0 {
		t.Fatalf("server tool input must not emit a tool call delta, got %s", out[0])
	}
}

func TestConvertClaudeResponseToOpenAIEmitsCitationAnnotations(t *testing.T) {
	var param any
	out := ConvertClaudeResponseToOpenAI(
		context.Background(), "m", nil, nil,
		[]byte(`data: {"type":"content_block_delta","index":0,"delta":{"type":"citations_delta","citation":{"type":"web_search_result_location","url":"https://example.com","title":"Example"}}}`),
		&param,
	)
	if len(out) != 1 {
		t.Fatalf("expected 1 annotation chunk, got %d", len(out))
	}
	if got := gjson.GetBytes(out[0], "choices.0.delta.annotations.0.url").String(); got != "https://example.com" {
		t.Fatalf("annotation url = %q, want https://example.com", got)
	}
}
