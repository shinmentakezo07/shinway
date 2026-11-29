package claude

import (
	"context"
	"strings"
	"testing"

	"github.com/tidwall/gjson"
)

func TestConvertClaudeRequestToOpenAISetsMaxCompletionTokens(t *testing.T) {
	input := `{"model":"claude","max_tokens":777,"messages":[{"role":"user","content":"hi"}]}`
	out := ConvertClaudeRequestToOpenAI("gpt-5", []byte(input), false)

	if got := gjson.GetBytes(out, "max_tokens").Int(); got != 777 {
		t.Fatalf("max_tokens = %d, want 777", got)
	}
	if got := gjson.GetBytes(out, "max_completion_tokens").Int(); got != 777 {
		t.Fatalf("max_completion_tokens = %d, want 777", got)
	}
}

func TestConvertClaudeRequestToOpenAIToolChoiceNone(t *testing.T) {
	input := `{"model":"claude","messages":[{"role":"user","content":"hi"}],"tool_choice":{"type":"none"}}`
	out := ConvertClaudeRequestToOpenAI("gpt-5", []byte(input), false)

	if got := gjson.GetBytes(out, "tool_choice").String(); got != "none" {
		t.Fatalf("tool_choice = %q, want none", got)
	}
}

func TestConvertClaudeRequestToOpenAIDisablesParallelToolCalls(t *testing.T) {
	input := `{
		"model":"claude","messages":[{"role":"user","content":"hi"}],
		"tools":[{"name":"lookup","input_schema":{"type":"object","properties":{}}}],
		"tool_choice":{"type":"any","disable_parallel_tool_use":true}
	}`
	out := ConvertClaudeRequestToOpenAI("gpt-5", []byte(input), false)

	if got := gjson.GetBytes(out, "tool_choice").String(); got != "required" {
		t.Fatalf("tool_choice = %q, want required", got)
	}
	if gjson.GetBytes(out, "parallel_tool_calls").Bool() {
		t.Fatalf("parallel_tool_calls must be false: %s", out)
	}
}

func TestConvertClaudeRequestToOpenAIConvertsDocumentPart(t *testing.T) {
	input := `{"model":"claude","messages":[{"role":"user","content":[{"type":"document","title":"report","source":{"type":"base64","media_type":"application/pdf","data":"QUJD"}}]}]}`
	out := ConvertClaudeRequestToOpenAI("gpt-5", []byte(input), false)

	part := gjson.GetBytes(out, "messages.0.content.0")
	if got := part.Get("type").String(); got != "file" {
		t.Fatalf("part type = %q, want file: %s", got, part.Raw)
	}
	if got := part.Get("file.file_data").String(); !strings.HasPrefix(got, "data:application/pdf;base64,") {
		t.Fatalf("file_data = %q, want pdf data URL", got)
	}
	if got := part.Get("file.filename").String(); !strings.HasPrefix(got, "report") {
		t.Fatalf("filename = %q, want report prefix", got)
	}
}

func TestConvertOpenAIResponseToClaudeNonStreamRefusal(t *testing.T) {
	raw := []byte(`{
		"id":"chatcmpl-1",
		"choices":[{"index":0,"message":{"role":"assistant","content":"","refusal":"I cannot help with that."},"finish_reason":"content_filter"}],
		"usage":{"prompt_tokens":1,"completion_tokens":5}
	}`)
	out := ConvertOpenAIResponseToClaudeNonStream(context.Background(), "", nil, nil, raw, nil)

	if got := gjson.GetBytes(out, "stop_reason").String(); got != "refusal" {
		t.Fatalf("stop_reason = %q, want refusal", got)
	}
	if got := gjson.GetBytes(out, "content.0.text").String(); got != "I cannot help with that." {
		t.Fatalf("content.0.text = %q", got)
	}
}
