package executor

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestZenFreeEndpoint(t *testing.T) {
	tests := []struct {
		base string
		want string
	}{
		{base: "https://opencode.ai/zen/v1", want: "https://opencode.ai/inference/openai/v1/chat/completions"},
		{base: "https://opencode.ai/zen", want: "https://opencode.ai/inference/openai/v1/chat/completions"},
		{base: "https://opencode.ai/inference", want: "https://opencode.ai/inference/openai/v1/chat/completions"},
		{base: "https://opencode.ai/inference/openai/v1", want: "https://opencode.ai/inference/openai/v1/chat/completions"},
		{base: "https://proxy.example.com/v1", want: "https://proxy.example.com/v1/chat/completions"},
	}
	for _, tt := range tests {
		if got := zenFreeEndpoint(tt.base); got != tt.want {
			t.Fatalf("zenFreeEndpoint(%q) = %q, want %q", tt.base, got, tt.want)
		}
	}
}

func TestZenWarpExitProxyURLs(t *testing.T) {
	t.Setenv("SHINWAY_WARP_POOL_SIZE", "3")
	exits := zenWarpExitProxyURLs("warp://127.0.0.1:1080")
	if len(exits) != 3 {
		t.Fatalf("exits = %v, want 3", exits)
	}
	if exits[0] != "socks5://127.0.0.1:1080" || exits[2] != "socks5://127.0.0.1:1082" {
		t.Fatalf("exits = %v, want socks5 ports 1080..1082", exits)
	}
	remote := zenWarpExitProxyURLs("warp://warp.example:1080")
	if len(remote) != 1 || remote[0] != "socks5://warp.example:1080" {
		t.Fatalf("remote exits = %v, want single exit", remote)
	}
}

func TestZenShapeFreeRequest(t *testing.T) {
	body := []byte(`{
		"model":"deepseek-v4.1-flash-free",
		"messages":[
			{"role":"system","content":"custom instructions"},
			{"role":"user","content":"hi"}
		],
		"stream":false,
		"tools":[{"type":"function","function":{"name":"get_weather","description":"Get current weather","parameters":{"type":"object","properties":{"city":{"type":"string"}}}}}]
	}`)
	shaped, shape, errShape := zenShapeFreeRequest(body, "deepseek-v4.1-flash-free")
	if errShape != nil {
		t.Fatalf("zenShapeFreeRequest: %v", errShape)
	}
	if shape == nil {
		t.Fatal("expected shape metadata")
	}
	var payload map[string]any
	if errDecode := json.Unmarshal(shaped, &payload); errDecode != nil {
		t.Fatalf("decode shaped body: %v", errDecode)
	}
	if stream, _ := payload["stream"].(bool); !stream {
		t.Fatal("expected forced stream=true")
	}
	if limit, _ := payload["max_completion_tokens"].(float64); limit != zenV2CompletionLimit {
		t.Fatalf("max_completion_tokens = %v, want %d", payload["max_completion_tokens"], zenV2CompletionLimit)
	}
	messages, _ := payload["messages"].([]any)
	if len(messages) != 2 {
		t.Fatalf("messages = %d, want 2", len(messages))
	}
	system, _ := messages[0].(map[string]any)
	content, _ := system["content"].(string)
	if !strings.Contains(content, zenPromptMarker) || !strings.Contains(content, "custom instructions") {
		t.Fatalf("system prompt missing official marker or client instructions: %q", content[:min(len(content), 120)])
	}
	tools, _ := payload["tools"].([]any)
	if len(tools) != 1+len(zenOfficialToolOrder) {
		t.Fatalf("tools = %d, want %d", len(tools), 1+len(zenOfficialToolOrder))
	}
	firstTool, _ := tools[0].(map[string]any)
	firstFn, _ := firstTool["function"].(map[string]any)
	wireName, _ := firstFn["name"].(string)
	if !strings.HasPrefix(wireName, zenClientToolPrefix) {
		t.Fatalf("client tool name = %q, want opaque wire name", wireName)
	}
	restored, keep := shape.restoreToolName(wireName)
	if !keep || restored != "get_weather" {
		t.Fatalf("restoreToolName(%q) = %q,%v", wireName, restored, keep)
	}
	restoredOfficial, keepOfficial := shape.restoreToolName("shell")
	if !keepOfficial || restoredOfficial != "shell" {
		t.Fatalf("undeclared official tool should be preserved, got %q,%v", restoredOfficial, keepOfficial)
	}
}

func TestZenCollapseSSE(t *testing.T) {
	sse := strings.Join([]string{
		`data: {"id":"chatcmpl-1","object":"chat.completion.chunk","created":123,"model":"deepseek-v4.1-flash-free","choices":[{"index":0,"delta":{"role":"assistant"}}]}`,
		`data: {"id":"chatcmpl-1","object":"chat.completion.chunk","created":123,"model":"deepseek-v4.1-flash-free","choices":[{"index":0,"delta":{"reasoning_content":"think"}}]}`,
		`data: {"id":"chatcmpl-1","object":"chat.completion.chunk","created":123,"model":"deepseek-v4.1-flash-free","choices":[{"index":0,"delta":{"content":"Hello"}}]}`,
		`data: {"id":"chatcmpl-1","object":"chat.completion.chunk","created":123,"model":"deepseek-v4.1-flash-free","choices":[{"index":0,"delta":{"content":" world"}}]}`,
		`data: {"id":"chatcmpl-1","object":"chat.completion.chunk","created":123,"model":"deepseek-v4.1-flash-free","choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"id":"call_1","type":"function","function":{"name":"mcp_abc","arguments":"{\"city\":"}}]}}]}`,
		`data: {"id":"chatcmpl-1","object":"chat.completion.chunk","created":123,"model":"deepseek-v4.1-flash-free","choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"function":{"arguments":"\"Paris\"}"}}]},"finish_reason":"tool_calls"}],"usage":{"prompt_tokens":10,"completion_tokens":5,"total_tokens":15}}`,
		`data: [DONE]`,
	}, "\n")
	collapsed, errCollapse := zenCollapseSSE([]byte(sse))
	if errCollapse != nil {
		t.Fatalf("zenCollapseSSE: %v", errCollapse)
	}
	var result map[string]any
	if errDecode := json.Unmarshal(collapsed, &result); errDecode != nil {
		t.Fatalf("decode collapsed response: %v", errDecode)
	}
	choices, _ := result["choices"].([]any)
	if len(choices) != 1 {
		t.Fatalf("choices = %d, want 1", len(choices))
	}
	choice, _ := choices[0].(map[string]any)
	message, _ := choice["message"].(map[string]any)
	if content, _ := message["content"].(string); content != "Hello world" {
		t.Fatalf("content = %q, want Hello world", content)
	}
	if reasoning, _ := message["reasoning_content"].(string); reasoning != "think" {
		t.Fatalf("reasoning_content = %q, want think", reasoning)
	}
	calls, _ := message["tool_calls"].([]any)
	if len(calls) != 1 {
		t.Fatalf("tool_calls = %d, want 1", len(calls))
	}
	call, _ := calls[0].(map[string]any)
	fn, _ := call["function"].(map[string]any)
	if args, _ := fn["arguments"].(string); args != `{"city":"Paris"}` {
		t.Fatalf("tool arguments = %q", args)
	}
	if finish, _ := choice["finish_reason"].(string); finish != "tool_calls" {
		t.Fatalf("finish_reason = %q, want tool_calls", finish)
	}
}
