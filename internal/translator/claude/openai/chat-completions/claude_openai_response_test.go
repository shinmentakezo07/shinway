package chat_completions

import (
	"context"
	"testing"

	"github.com/tidwall/gjson"
)

// runClaudeStreamEvents feeds a sequence of Anthropic SSE events through the
// streaming converter and returns the emitted OpenAI chunk payloads.
func runClaudeStreamEvents(t *testing.T, model string, events []string) []string {
	t.Helper()
	var param any
	var chunks []string
	for _, event := range events {
		out := ConvertClaudeResponseToOpenAI(context.Background(), model, nil, nil, []byte("data: "+event), &param)
		for _, chunk := range out {
			chunks = append(chunks, string(chunk))
		}
	}
	return chunks
}

// toolCallChunks selects the emitted chunks that carry tool_calls deltas.
func toolCallChunks(chunks []string) []string {
	var selected []string
	for _, chunk := range chunks {
		if gjson.Get(chunk, "choices.0.delta.tool_calls").Exists() {
			selected = append(selected, chunk)
		}
	}
	return selected
}

func TestConvertClaudeResponseToOpenAI_StreamToolCallIndexesAreDense(t *testing.T) {
	// A typical Claude reply: text block 0 ("Let me read that..."), then a
	// tool_use block 1. The OpenAI stream must carry tool_calls index 0, not
	// the Anthropic block index 1, or clients that accumulate by index drop
	// the tool call before executing it.
	chunks := runClaudeStreamEvents(t, "claude-opus-4-6", []string{
		`{"type":"message_start","message":{"id":"msg_1","model":"claude-opus-4-6"}}`,
		`{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`,
		`{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"Let me read that file."}}`,
		`{"type":"content_block_stop","index":0}`,
		`{"type":"content_block_start","index":1,"content_block":{"type":"tool_use","id":"toolu_1","name":"read"}}`,
		`{"type":"content_block_delta","index":1,"delta":{"type":"input_json_delta","partial_json":"{\"path\":"}}`,
		`{"type":"content_block_delta","index":1,"delta":{"type":"input_json_delta","partial_json":"\"/go.mod\"}"}}`,
		`{"type":"content_block_stop","index":1}`,
		`{"type":"message_delta","delta":{"stop_reason":"tool_use"}}`,
		`{"type":"message_stop"}`,
	})

	toolChunks := toolCallChunks(chunks)
	if len(toolChunks) != 3 {
		t.Fatalf("expected 3 tool_calls chunks (start + 2 argument deltas), got %d: %v", len(toolChunks), toolChunks)
	}

	// First chunk announces the tool call at dense ordinal 0.
	if gotIndex := gjson.Get(toolChunks[0], "choices.0.delta.tool_calls.0.index").Int(); gotIndex != 0 {
		t.Fatalf("tool start chunk: expected index 0, got %d (%s)", gotIndex, toolChunks[0])
	}
	if gotID := gjson.Get(toolChunks[0], "choices.0.delta.tool_calls.0.id").String(); gotID != "toolu_1" {
		t.Fatalf("tool start chunk: expected id toolu_1, got %q", gotID)
	}
	if gotName := gjson.Get(toolChunks[0], "choices.0.delta.tool_calls.0.function.name").String(); gotName != "read" {
		t.Fatalf("tool start chunk: expected name read, got %q", gotName)
	}

	// Argument deltas repeat the same dense ordinal.
	var arguments string
	for _, chunk := range toolChunks[1:] {
		if gotIndex := gjson.Get(chunk, "choices.0.delta.tool_calls.0.index").Int(); gotIndex != 0 {
			t.Fatalf("argument chunk: expected index 0, got %d (%s)", gotIndex, chunk)
		}
		arguments += gjson.Get(chunk, "choices.0.delta.tool_calls.0.function.arguments").String()
	}
	if arguments != `{"path":"/go.mod"}` {
		t.Fatalf("expected concatenated arguments {\"path\":\"/go.mod\"}, got %q", arguments)
	}

	// The finish reason maps to OpenAI tool_calls.
	var finishReason string
	for _, chunk := range chunks {
		if got := gjson.Get(chunk, "choices.0.finish_reason").String(); got != "" && got != "null" {
			finishReason = got
		}
	}
	if finishReason != "tool_calls" {
		t.Fatalf("expected finish_reason tool_calls, got %q", finishReason)
	}
}

func TestConvertClaudeResponseToOpenAI_StreamParallelToolCallsGetSequentialIndexes(t *testing.T) {
	// Blocks 1 and 2 follow a thinking block 0; the two tool calls must be
	// emitted as tool_calls ordinals 0 and 1.
	chunks := runClaudeStreamEvents(t, "claude-opus-4-6", []string{
		`{"type":"message_start","message":{"id":"msg_2","model":"claude-opus-4-6"}}`,
		`{"type":"content_block_start","index":0,"content_block":{"type":"thinking","thinking":""}}`,
		`{"type":"content_block_stop","index":0}`,
		`{"type":"content_block_start","index":1,"content_block":{"type":"tool_use","id":"toolu_a","name":"read"}}`,
		`{"type":"content_block_delta","index":1,"delta":{"type":"input_json_delta","partial_json":"{}"}}`,
		`{"type":"content_block_stop","index":1}`,
		`{"type":"content_block_start","index":2,"content_block":{"type":"tool_use","id":"toolu_b","name":"bash"}}`,
		`{"type":"content_block_delta","index":2,"delta":{"type":"input_json_delta","partial_json":"{}"}}`,
		`{"type":"content_block_stop","index":2}`,
		`{"type":"message_delta","delta":{"stop_reason":"tool_use"}}`,
	})

	toolChunks := toolCallChunks(chunks)
	if len(toolChunks) != 4 {
		t.Fatalf("expected 4 tool_calls chunks (2 starts + 2 deltas), got %d: %v", len(toolChunks), toolChunks)
	}

	want := []struct {
		index int64
		id    string
		args  string
	}{
		{0, "toolu_a", ""},
		{0, "", "{}"},
		{1, "toolu_b", ""},
		{1, "", "{}"},
	}
	for i, w := range want {
		gotIndex := gjson.Get(toolChunks[i], "choices.0.delta.tool_calls.0.index").Int()
		if gotIndex != w.index {
			t.Fatalf("chunk %d: expected tool_calls index %d, got %d (%s)", i, w.index, gotIndex, toolChunks[i])
		}
		if gotID := gjson.Get(toolChunks[i], "choices.0.delta.tool_calls.0.id").String(); gotID != w.id {
			t.Fatalf("chunk %d: expected id %q, got %q", i, w.id, gotID)
		}
		if gotArgs := gjson.Get(toolChunks[i], "choices.0.delta.tool_calls.0.function.arguments").String(); gotArgs != w.args {
			t.Fatalf("chunk %d: expected arguments %q, got %q", i, w.args, gotArgs)
		}
	}
}

func TestConvertClaudeResponseToOpenAI_StreamEmptyArgumentsEmitDenseIndex(t *testing.T) {
	// A tool_use block that never receives an input_json_delta still emits
	// the empty-object arguments once, keyed by the dense ordinal.
	chunks := runClaudeStreamEvents(t, "claude-opus-4-6", []string{
		`{"type":"message_start","message":{"id":"msg_3","model":"claude-opus-4-6"}}`,
		`{"type":"content_block_start","index":0,"content_block":{"type":"text","text":"Done."}}`,
		`{"type":"content_block_stop","index":0}`,
		`{"type":"content_block_start","index":1,"content_block":{"type":"tool_use","id":"toolu_x","name":"list"}}`,
		`{"type":"content_block_stop","index":1}`,
	})

	toolChunks := toolCallChunks(chunks)
	if len(toolChunks) != 2 {
		t.Fatalf("expected 2 tool_calls chunks (start + empty args), got %d: %v", len(toolChunks), toolChunks)
	}
	if gotIndex := gjson.Get(toolChunks[1], "choices.0.delta.tool_calls.0.index").Int(); gotIndex != 0 {
		t.Fatalf("empty-args chunk: expected index 0, got %d (%s)", gotIndex, toolChunks[1])
	}
	if gotArgs := gjson.Get(toolChunks[1], "choices.0.delta.tool_calls.0.function.arguments").String(); gotArgs != "{}" {
		t.Fatalf("empty-args chunk: expected arguments {}, got %q", gotArgs)
	}
}

func TestConvertClaudeResponseToOpenAI_StreamUsageIncludesCachedTokens(t *testing.T) {
	ctx := context.Background()
	var param any

	out := ConvertClaudeResponseToOpenAI(
		ctx,
		"claude-opus-4-6",
		nil,
		nil,
		[]byte(`data: {"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"input_tokens":13,"output_tokens":4,"cache_read_input_tokens":22000,"cache_creation_input_tokens":31}}`),
		&param,
	)
	if len(out) != 1 {
		t.Fatalf("expected 1 chunk, got %d", len(out))
	}

	if gotPromptTokens := gjson.GetBytes(out[0], "usage.prompt_tokens").Int(); gotPromptTokens != 22044 {
		t.Fatalf("expected prompt_tokens %d, got %d", 22044, gotPromptTokens)
	}
	if gotCompletionTokens := gjson.GetBytes(out[0], "usage.completion_tokens").Int(); gotCompletionTokens != 4 {
		t.Fatalf("expected completion_tokens %d, got %d", 4, gotCompletionTokens)
	}
	if gotTotalTokens := gjson.GetBytes(out[0], "usage.total_tokens").Int(); gotTotalTokens != 22048 {
		t.Fatalf("expected total_tokens %d, got %d", 22048, gotTotalTokens)
	}
	if gotCachedTokens := gjson.GetBytes(out[0], "usage.prompt_tokens_details.cached_tokens").Int(); gotCachedTokens != 22000 {
		t.Fatalf("expected cached_tokens %d, got %d", 22000, gotCachedTokens)
	}
}

func TestConvertClaudeResponseToOpenAI_StreamUsageMergesMessageStartUsage(t *testing.T) {
	ctx := context.Background()
	var param any

	ConvertClaudeResponseToOpenAI(
		ctx,
		"claude-opus-4-6",
		nil,
		nil,
		[]byte(`data: {"type":"message_start","message":{"id":"msg_123","model":"claude-opus-4-6","usage":{"input_tokens":13,"output_tokens":1,"cache_read_input_tokens":22000,"cache_creation_input_tokens":31}}}`),
		&param,
	)
	out := ConvertClaudeResponseToOpenAI(
		ctx,
		"claude-opus-4-6",
		nil,
		nil,
		[]byte(`data: {"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":4}}`),
		&param,
	)
	if len(out) != 1 {
		t.Fatalf("expected 1 chunk, got %d", len(out))
	}

	if gotPromptTokens := gjson.GetBytes(out[0], "usage.prompt_tokens").Int(); gotPromptTokens != 22044 {
		t.Fatalf("expected prompt_tokens %d, got %d", 22044, gotPromptTokens)
	}
	if gotCompletionTokens := gjson.GetBytes(out[0], "usage.completion_tokens").Int(); gotCompletionTokens != 4 {
		t.Fatalf("expected completion_tokens %d, got %d", 4, gotCompletionTokens)
	}
	if gotTotalTokens := gjson.GetBytes(out[0], "usage.total_tokens").Int(); gotTotalTokens != 22048 {
		t.Fatalf("expected total_tokens %d, got %d", 22048, gotTotalTokens)
	}
	if gotCachedTokens := gjson.GetBytes(out[0], "usage.prompt_tokens_details.cached_tokens").Int(); gotCachedTokens != 22000 {
		t.Fatalf("expected cached_tokens %d, got %d", 22000, gotCachedTokens)
	}
}

func TestConvertClaudeResponseToOpenAINonStream_UsageIncludesCachedTokens(t *testing.T) {
	rawJSON := []byte("data: {\"type\":\"message_start\",\"message\":{\"id\":\"msg_123\",\"model\":\"claude-opus-4-6\"}}\n" +
		"data: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":\"end_turn\"},\"usage\":{\"input_tokens\":13,\"output_tokens\":4,\"cache_read_input_tokens\":22000,\"cache_creation_input_tokens\":31}}\n")

	out := ConvertClaudeResponseToOpenAINonStream(context.Background(), "", nil, nil, rawJSON, nil)

	if gotPromptTokens := gjson.GetBytes(out, "usage.prompt_tokens").Int(); gotPromptTokens != 22044 {
		t.Fatalf("expected prompt_tokens %d, got %d", 22044, gotPromptTokens)
	}
	if gotCompletionTokens := gjson.GetBytes(out, "usage.completion_tokens").Int(); gotCompletionTokens != 4 {
		t.Fatalf("expected completion_tokens %d, got %d", 4, gotCompletionTokens)
	}
	if gotTotalTokens := gjson.GetBytes(out, "usage.total_tokens").Int(); gotTotalTokens != 22048 {
		t.Fatalf("expected total_tokens %d, got %d", 22048, gotTotalTokens)
	}
	if gotCachedTokens := gjson.GetBytes(out, "usage.prompt_tokens_details.cached_tokens").Int(); gotCachedTokens != 22000 {
		t.Fatalf("expected cached_tokens %d, got %d", 22000, gotCachedTokens)
	}
}

func TestConvertClaudeResponseToOpenAINonStream_UsageMergesMessageStartUsage(t *testing.T) {
	rawJSON := []byte("data: {\"type\":\"message_start\",\"message\":{\"id\":\"msg_123\",\"model\":\"claude-opus-4-6\",\"usage\":{\"input_tokens\":13,\"output_tokens\":1,\"cache_read_input_tokens\":22000,\"cache_creation_input_tokens\":31}}}\n" +
		"data: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":\"end_turn\"},\"usage\":{\"output_tokens\":4}}\n")

	out := ConvertClaudeResponseToOpenAINonStream(context.Background(), "", nil, nil, rawJSON, nil)

	if gotPromptTokens := gjson.GetBytes(out, "usage.prompt_tokens").Int(); gotPromptTokens != 22044 {
		t.Fatalf("expected prompt_tokens %d, got %d", 22044, gotPromptTokens)
	}
	if gotCompletionTokens := gjson.GetBytes(out, "usage.completion_tokens").Int(); gotCompletionTokens != 4 {
		t.Fatalf("expected completion_tokens %d, got %d", 4, gotCompletionTokens)
	}
	if gotTotalTokens := gjson.GetBytes(out, "usage.total_tokens").Int(); gotTotalTokens != 22048 {
		t.Fatalf("expected total_tokens %d, got %d", 22048, gotTotalTokens)
	}
	if gotCachedTokens := gjson.GetBytes(out, "usage.prompt_tokens_details.cached_tokens").Int(); gotCachedTokens != 22000 {
		t.Fatalf("expected cached_tokens %d, got %d", 22000, gotCachedTokens)
	}
}
