package handlers

import (
	"encoding/json"
	"testing"

	"github.com/tidwall/gjson"
)

func TestBuildOpenAIResponsesFailedEvent(t *testing.T) {
	got := BuildOpenAIResponsesFailedEvent(500, "boom", 7, "resp_123")

	if typ := gjson.GetBytes(got, "type").String(); typ != "response.failed" {
		t.Fatalf("type = %q, want response.failed", typ)
	}
	if id := gjson.GetBytes(got, "response.id").String(); id != "resp_123" {
		t.Fatalf("response.id = %q, want resp_123", id)
	}
	if status := gjson.GetBytes(got, "response.status").String(); status != "failed" {
		t.Fatalf("response.status = %q, want failed", status)
	}
	if seq := gjson.GetBytes(got, "sequence_number").Int(); seq != 7 {
		t.Fatalf("sequence_number = %d, want 7", seq)
	}
	if code := gjson.GetBytes(got, "response.error.code").String(); code != "internal_server_error" {
		t.Fatalf("error.code = %q, want internal_server_error", code)
	}
	if !json.Valid(got) {
		t.Fatalf("event is not valid JSON: %s", got)
	}
}

func TestBuildOpenAIResponsesFailedEventPreservesStructuredUpstreamError(t *testing.T) {
	upstream := `{"type":"error","code":"rate_limit_exceeded","message":"slow down"}`
	got := BuildOpenAIResponsesFailedEvent(429, upstream, 0, "")

	if code := gjson.GetBytes(got, "response.error.code").String(); code != "rate_limit_exceeded" {
		t.Fatalf("error.code = %q, want rate_limit_exceeded", code)
	}
	if msg := gjson.GetBytes(got, "response.error.message").String(); msg != "slow down" {
		t.Fatalf("error.message = %q, want slow down", msg)
	}
}
