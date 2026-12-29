package executor

import (
	"encoding/json"
	"testing"

	"github.com/tidwall/gjson"
)

// Coding agents like opencode declare their shell tool as "bash" (lowercase).
// The Zen free tier only accepts agent-shaped requests, so the shaper
// appends the official toolset, whose shell tool is named "shell". When the
// model calls the official "shell", the response must be restored to the
// client's "bash" or the client rejects the call with
// 'unknown tool "shell"'.
func TestZenFreeOfficialToolCallsRestoreClientName(t *testing.T) {
	body := []byte(`{"model":"deepseek-v4.1-flash-free","messages":[{"role":"user","content":"list the repo root"}],"stream":true,"tools":[{"type":"function","function":{"name":"bash","description":"Run a shell command","parameters":{"type":"object","properties":{"command":{"type":"string"},"description":{"type":"string"}}}}}]}`)
	shaped, shape, errShape := zenShapeFreeRequest(body, "deepseek-v4.1-flash-free")
	if errShape != nil {
		t.Fatalf("zenShapeFreeRequest: %v", errShape)
	}
	if shape == nil {
		t.Fatal("expected shape metadata")
	}

	// The official shell call restores to the client's bash tool.
	if restored, ok := shape.restoreToolName("shell"); !ok || restored != "bash" {
		t.Fatalf("restoreToolName(shell) = %q,%v; want bash,true", restored, ok)
	}
	// The official bash name restores to the client's bash tool too.
	if restored, _ := shape.restoreToolName("bash"); restored != "bash" {
		t.Fatalf("restoreToolName(bash) = %q, want bash", restored)
	}
	// Cased official references bind as well.
	if restored, _ := shape.restoreToolName("Bash"); restored != "bash" {
		t.Fatalf("restoreToolName(Bash) = %q, want bash", restored)
	}

	// The client's bash tool was renamed to an opaque wire name and is still
	// restorable.
	var payload map[string]any
	if errDecode := json.Unmarshal(shaped, &payload); errDecode != nil {
		t.Fatalf("decode shaped body: %v", errDecode)
	}
	tools, _ := payload["tools"].([]any)
	firstTool, _ := tools[0].(map[string]any)
	firstFn, _ := firstTool["function"].(map[string]any)
	wireName, _ := firstFn["name"].(string)
	if restored, _ := shape.restoreToolName(wireName); restored != "bash" {
		t.Fatalf("restoreToolName(%q) = %q, want bash", wireName, restored)
	}

	// Streaming: a delta announcing the official "shell" tool is rewritten
	// to the client's "bash" before reaching the client.
	chunk := []byte(`{"id":"chatcmpl-1","object":"chat.completion.chunk","choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"id":"call_1","type":"function","function":{"name":"shell","arguments":""}}]}}]}`)
	restoredChunk := shape.rewriteStreamChunk(chunk)
	if got := gjson.GetBytes(restoredChunk, "choices.0.delta.tool_calls.0.function.name").String(); got != "bash" {
		t.Fatalf("stream chunk tool name = %q, want bash", got)
	}

	// Non-streaming: a message tool_call naming "shell" is restored to "bash".
	nonStream := []byte(`{"id":"chatcmpl-2","object":"chat.completion","choices":[{"index":0,"message":{"role":"assistant","tool_calls":[{"id":"call_2","type":"function","function":{"name":"shell","arguments":"{\"command\":\"ls -la\"}"}}]}}]}`)
	restoredBody := shape.restoreResponseBody(nonStream)
	if got := gjson.GetBytes(restoredBody, "choices.0.message.tool_calls.0.function.name").String(); got != "bash" {
		t.Fatalf("non-stream tool name = %q, want bash", got)
	}
}

// An official tool with no declared client counterpart must stay untouched,
// and a cased client declaration ("Bash") must bind the official "shell".
func TestZenFreeOfficialToolAliasesCaseInsensitive(t *testing.T) {
	// Client declares its shell tool as "Bash" (capitalized).
	body := []byte(`{"model":"deepseek-v4.1-flash-free","messages":[{"role":"user","content":"hi"}],"stream":true,"tools":[{"type":"function","function":{"name":"Bash","description":"Run a command","parameters":{"type":"object"}}}]}`)
	_, shape, errShape := zenShapeFreeRequest(body, "deepseek-v4.1-flash-free")
	if errShape != nil {
		t.Fatalf("zenShapeFreeRequest: %v", errShape)
	}
	if restored, _ := shape.restoreToolName("shell"); restored != "Bash" {
		t.Fatalf("restoreToolName(shell) = %q, want Bash", restored)
	}

	// Undeclared official tools remain untouched so callers can decide.
	body = []byte(`{"model":"deepseek-v4.1-flash-free","messages":[{"role":"user","content":"hi"}],"stream":true,"tools":[{"type":"function","function":{"name":"get_weather","description":"Weather","parameters":{"type":"object"}}}]}`)
	_, shape, errShape = zenShapeFreeRequest(body, "deepseek-v4.1-flash-free")
	if errShape != nil {
		t.Fatalf("zenShapeFreeRequest: %v", errShape)
	}
	if restored, _ := shape.restoreToolName("shell"); restored != "shell" {
		t.Fatalf("undeclared official tool should be preserved, got %q", restored)
	}
}
