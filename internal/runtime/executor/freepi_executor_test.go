package executor

import (
	"encoding/json"
	"strings"
	"testing"
)

func validJSON(t *testing.T, payload []byte) {
	t.Helper()
	if !json.Valid(payload) {
		t.Fatalf("payload is not valid JSON: %q", payload)
	}
}

func systemContent(t *testing.T, payload []byte, path string) string {
	t.Helper()
	var v map[string]any
	if err := json.Unmarshal(payload, &v); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if path == "openai" {
		return v["messages"].([]any)[0].(map[string]any)["content"].(string)
	}
	return v["system"].(string)
}

func TestFreePiMarkerOpenAIReplaces(t *testing.T) {
	payload := []byte(`{"model":"m","messages":[{"role":"system","content":"rules:\n1. line \"q\" \\ end"},{"role":"user","content":"hi"}]}`)
	first := injectFreePiMarker(payload, "openai", "<!-- fpgw-t-aaaaaaaaaaaa -->")
	validJSON(t, first)
	got := systemContent(t, first, "openai")
	if !strings.HasPrefix(got, "rules:\n1. line \"q\" \\ end") || !strings.HasSuffix(got, "<!-- fpgw-t-aaaaaaaaaaaa -->") {
		t.Fatalf("first injection wrong: %q", got)
	}

	second := injectFreePiMarker(first, "openai", "<!-- fpgw-t-bbbbbbbbbbbb -->")
	validJSON(t, second)
	got = systemContent(t, second, "openai")
	if strings.Contains(got, "aaaaaaaaaaaa") || strings.Count(got, "fpgw-t-") != 1 {
		t.Fatalf("marker stacked instead of replaced: %q", got)
	}
}

func TestFreePiMarkerPrependsSystemMessage(t *testing.T) {
	payload := []byte(`{"messages":[{"role":"user","content":"hi"}]}`)
	out := injectFreePiMarker(payload, "openai", "<!-- fpgw-t-dddddddddddd -->")
	validJSON(t, out)
	var v map[string]any
	_ = json.Unmarshal(out, &v)
	head := v["messages"].([]any)[0].(map[string]any)
	if head["role"] != "system" || !strings.Contains(head["content"].(string), "fpgw-t-dddddddddddd") {
		t.Fatalf("missing prepended system marker: %s", out)
	}
}

func TestFreePiMarkerAnthropic(t *testing.T) {
	stringForm := []byte(`{"system":"a\nb","messages":[{"role":"user","content":"hi"}]}`)
	out := injectFreePiMarker(stringForm, "claude", "<!-- fpgw-t-cccccccccccc -->")
	validJSON(t, out)
	if got := systemContent(t, out, "anthropic"); !strings.HasPrefix(got, "a\nb") || !strings.Contains(got, "fpgw-t-cccccccccccc") {
		t.Fatalf("string system wrong: %q", got)
	}

	arrayForm := []byte(`{"system":[{"type":"text","text":"s"}],"messages":[{"role":"user","content":"hi"}]}`)
	out = injectFreePiMarker(arrayForm, "claude", "<!-- fpgw-t-cccccccccccc -->")
	validJSON(t, out)
	if !strings.Contains(string(out), `"type":"text","text":"<!-- fpgw-t-cccccccccccc -->"`) {
		t.Fatalf("array system wrong: %s", out)
	}
}

func TestFreePiMarkerGemini(t *testing.T) {
	payload := []byte(`{"systemInstruction":{"parts":[{"text":"be terse"}]},"contents":[{"role":"user","parts":[{"text":"hi"}]}]}`)
	out := injectFreePiMarker(payload, "gemini", "<!-- fpgw-t-eeeeeeeeeeee -->")
	validJSON(t, out)
	var v map[string]any
	_ = json.Unmarshal(out, &v)
	parts := v["systemInstruction"].(map[string]any)["parts"].([]any)
	if text := parts[0].(map[string]any)["text"].(string); !strings.HasPrefix(text, "be terse") || !strings.Contains(text, "fpgw-t-eeeeeeeeeeee") {
		t.Fatalf("gemini parts wrong: %q", text)
	}
}

func TestFreePiOwnerRefusalDetection(t *testing.T) {
	if !isFreePiOwnerRefusal(errString("This conversation belongs to another free-pi account")) {
		t.Fatal("owner refusal not detected")
	}
	if !isFreePiOwnerRefusal(errString("conversation belongs to a Free Pi account")) {
		t.Fatal("owner refusal (a account) not detected")
	}
	if isFreePiOwnerRefusal(errString("rate limited")) {
		t.Fatal("false positive")
	}
}

type errString string

func (e errString) Error() string { return string(e) }
