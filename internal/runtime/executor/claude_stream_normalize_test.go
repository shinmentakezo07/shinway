package executor

import (
	"testing"

	"github.com/tidwall/gjson"
)

func TestNormalizeClaudeEventPayloadInjectsMissingType(t *testing.T) {
	got := normalizeClaudeEventPayload(
		"content_block_delta",
		[]byte(`{"index":0,"delta":{"type":"text_delta","text":"hi"}}`),
	)

	if gotType := gjson.GetBytes(got, "type").String(); gotType != "content_block_delta" {
		t.Fatalf("type = %q, want content_block_delta", gotType)
	}
	if gotText := gjson.GetBytes(got, "delta.text").String(); gotText != "hi" {
		t.Fatalf("delta.text = %q, want hi", gotText)
	}
}

func TestNormalizeClaudeEventPayloadKeepsExistingType(t *testing.T) {
	got := normalizeClaudeEventPayload(
		"content_block_start",
		[]byte(`{"type":"message_start","message":{"id":"msg_1"}}`),
	)

	if gotType := gjson.GetBytes(got, "type").String(); gotType != "message_start" {
		t.Fatalf("type = %q, want message_start", gotType)
	}
}

func TestNormalizeClaudeEventPayloadIgnoresInvalidJSON(t *testing.T) {
	payload := []byte(`not-json`)
	got := normalizeClaudeEventPayload("ping", payload)
	if string(got) != string(payload) {
		t.Fatalf("invalid payload must pass through unchanged")
	}
}
