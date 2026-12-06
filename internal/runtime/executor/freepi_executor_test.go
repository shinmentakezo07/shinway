package executor

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	freepiauth "github.com/shinmentakezo07/shinway/v7/internal/auth/freepi"
	shinwayauth "github.com/shinmentakezo07/shinway/v7/sdk/shinway/auth"
	shinwayexecutor "github.com/shinmentakezo07/shinway/v7/sdk/shinway/executor"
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

func TestWithFreshIdentityNormalizesStatsIDModel(t *testing.T) {
	freepiauth.ObserveVersionPayload([]byte(`{"min":"0.6.28","latest":"0.6.28","models":[{"id":"deepseek-v4.1-flash-1017","stats_id":"deepseek/deepseek-v4.1-flash-1017"}]}`))
	req := withFreshIdentity(shinwayexecutor.Request{Model: "deepseek/deepseek-v4.1-flash-1017"}, "openai")
	if req.Model != "deepseek-v4.1-flash-1017" {
		t.Fatalf("model = %q, want deepseek-v4.1-flash-1017 (stats_id must not reach upstream)", req.Model)
	}
	req = withFreshIdentity(shinwayexecutor.Request{Model: "glm-5.3-flash"}, "openai")
	if req.Model != "glm-5.3-flash" {
		t.Fatalf("plain catalog id must pass through, got %q", req.Model)
	}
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

func TestFreePiMarkerOpenAIEmptyMessagesDoesNotPanic(t *testing.T) {
	payload := []byte(`{"model":"m","messages":[]}`)
	out := injectFreePiMarker(payload, "openai", "<!-- fpgw-t-ffffffffffff -->")
	validJSON(t, out)
	if string(out) != string(payload) {
		t.Fatalf("empty messages must pass through unchanged, got %s", out)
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

func TestFreePiOwnerRefusalBodyDetection(t *testing.T) {
	refusal := []byte(`{"id":"chatcmpl-freepi-abc","choices":[{"message":{"role":"assistant","content":"This conversation belongs to another free-pi account. Sharing or rotating accounts isn't allowed."}}]}`)
	if !isFreePiOwnerRefusalBody(refusal) {
		t.Fatalf("expected refusal body to be detected")
	}
	normal := []byte(`{"id":"chatcmpl-123","choices":[{"message":{"role":"assistant","content":"Here is the weather in Paris."}}]}`)
	if isFreePiOwnerRefusalBody(normal) {
		t.Fatalf("expected normal body to pass")
	}
	if isFreePiOwnerRefusalBody(nil) {
		t.Fatalf("empty payload must not match")
	}
}

func TestFreePiConcurrentDetection(t *testing.T) {
	if !isFreePiConcurrent(errString(`{"code":"concurrent","message":"busy"}`)) {
		t.Fatalf("expected plain concurrent to match")
	}
	if isFreePiConcurrent(errString(`{"code":"concurrent_session","message":"4 sessions"}`)) {
		t.Fatalf("concurrent_session must not match plain concurrent")
	}
	if !isFreePiConcurrentSession(errString(`{"code":"concurrent_session"}`)) {
		t.Fatalf("expected concurrent_session to match")
	}
	if isFreePiConcurrent(nil) {
		t.Fatalf("nil error must not match")
	}
}

func TestFreePiRefusalPeekDetectsRefusalAcrossChunks(t *testing.T) {
	src := make(chan shinwayexecutor.StreamChunk, 3)
	src <- shinwayexecutor.StreamChunk{Payload: []byte(`data: {"choices":[{"delta":{"content":"This conversation bel`)}
	src <- shinwayexecutor.StreamChunk{Payload: []byte(`ongs to another free-pi account."}]}`)}
	src <- shinwayexecutor.StreamChunk{Payload: []byte("later junk")}
	close(src)

	buffered, refused, open := freePiRefusalPeek(src)
	if !refused {
		t.Fatalf("expected refusal to be detected")
	}
	if len(buffered) != 2 {
		t.Fatalf("expected 2 buffered chunks, got %d", len(buffered))
	}
	_ = open
}

func TestFreePiRefusalPeekPassesNormalStream(t *testing.T) {
	src := make(chan shinwayexecutor.StreamChunk, 1)
	src <- shinwayexecutor.StreamChunk{Payload: []byte(`data: {"choices":[{"delta":{"content":"Hello"}}]}`)}
	close(src)

	buffered, refused, open := freePiRefusalPeek(src)
	if refused {
		t.Fatalf("normal stream must not be flagged")
	}
	if open {
		t.Fatalf("closed source must report open=false")
	}
	if len(buffered) != 1 || string(buffered[0].Payload) != "data: {\"choices\":[{\"delta\":{\"content\":\"Hello\"}}]}" {
		t.Fatalf("buffered chunks wrong: %#v", buffered)
	}
}

func TestFreePiReplayChunksForwardsRest(t *testing.T) {
	rest := make(chan shinwayexecutor.StreamChunk, 1)
	rest <- shinwayexecutor.StreamChunk{Payload: []byte("tail")}
	close(rest)

	result := replayFreePiChunks(nil, []shinwayexecutor.StreamChunk{{Payload: []byte("head")}}, rest)
	var got []string
	for chunk := range result.Chunks {
		got = append(got, string(chunk.Payload))
	}
	if len(got) != 2 || got[0] != "head" || got[1] != "tail" {
		t.Fatalf("replay order wrong: %#v", got)
	}
}

type errString string

func (e errString) Error() string { return string(e) }

func TestFreePiCanRetryAnyErrorWithinBudget(t *testing.T) {
	ctx := context.Background()
	if !freePiCanRetry(ctx, 1) || !freePiCanRetry(ctx, freePiMaxAttempts-1) {
		t.Fatalf("attempts before the budget must retry")
	}
	if freePiCanRetry(ctx, freePiMaxAttempts) {
		t.Fatalf("attempt budget must stop the loop")
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if freePiCanRetry(cancelled, 1) {
		t.Fatalf("a cancelled context must not be retried")
	}
}

func TestFreePiEarlyStreamError(t *testing.T) {
	if err := freePiEarlyStreamError([]shinwayexecutor.StreamChunk{{Payload: []byte("ok")}}); err != nil {
		t.Fatalf("healthy chunks must not report an error, got %v", err)
	}
	want := errString("upstream exploded")
	got := freePiEarlyStreamError([]shinwayexecutor.StreamChunk{{Payload: []byte("partial")}, {Err: want}})
	if got != want {
		t.Fatalf("early stream error = %v, want %v", got, want)
	}
}

func TestFreePiRefusalErrorRequestsCredentialRotation(t *testing.T) {
	err := freePiRefusalError(&shinwayauth.Auth{ID: "account-a"})
	var retryErr shinwayexecutor.CredentialRetryError
	if !errors.As(err, &retryErr) || !retryErr.IsCredentialRetry() {
		t.Fatalf("refusal error must request credential rotation, got %v", err)
	}
	if !strings.Contains(err.Error(), "account-a") {
		t.Fatalf("refusal error must name the account, got %v", err)
	}
}
