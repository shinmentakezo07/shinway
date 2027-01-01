package handlers

import (
	"testing"
)

func TestSSEDataJSONValidatorMultilineEvent(t *testing.T) {
	v := &sseDataJSONValidator{}
	chunk := []byte("data: {\"type\":\"response.completed\",\ndata: \"response\":{\"id\":\"resp-1\"}}\n\n")
	if err := v.Validate(chunk); err != nil {
		t.Fatalf("Validate() error = %v, want nil", err)
	}
	if v.PendingDataIncomplete() {
		t.Fatalf("PendingDataIncomplete() = true after terminated event")
	}
	if err := v.Flush(); err != nil {
		t.Fatalf("Flush() error = %v, want nil", err)
	}
}

func TestSSEDataJSONValidatorMultilineEventSplitAcrossChunks(t *testing.T) {
	v := &sseDataJSONValidator{}
	chunks := []string{
		"data: {\"type\":\"response.completed\",\n",
		"data: \"response\":{\"id\":\"resp-1\"}}\n\n",
	}
	for i, chunk := range chunks {
		if err := v.Validate([]byte(chunk)); err != nil {
			t.Fatalf("chunk %d: Validate() error = %v, want nil", i, err)
		}
	}
	if err := v.Flush(); err != nil {
		t.Fatalf("Flush() error = %v", err)
	}
}

func TestSSEDataJSONValidatorRejectsInvalidEventAtTerminator(t *testing.T) {
	v := &sseDataJSONValidator{}
	if err := v.Validate([]byte("data: {\"broken\":\n\n")); err == nil {
		t.Fatalf("Validate() = nil, want invalid SSE data JSON error")
	}
}

func TestSSEDataJSONValidatorSplitLineAcrossChunks(t *testing.T) {
	v := &sseDataJSONValidator{}
	if err := v.Validate([]byte("data: {\"a\":")); err != nil {
		t.Fatalf("Validate(1) error = %v", err)
	}
	if !v.PendingDataIncomplete() {
		t.Fatalf("PendingDataIncomplete() = false, want true")
	}
	if err := v.Validate([]byte("1}\n\n")); err != nil {
		t.Fatalf("Validate(2) error = %v", err)
	}
	if v.PendingDataIncomplete() {
		t.Fatalf("PendingDataIncomplete() = true after completion")
	}
	if err := v.Flush(); err != nil {
		t.Fatalf("Flush() error = %v", err)
	}
}

func TestValidateSSEDataJSONAcceptsMultilineEvent(t *testing.T) {
	chunk := []byte("event: response.completed\ndata: {\"type\":\"response.completed\",\ndata: \"response\":{\"id\":\"resp-1\"}}\n\n")
	if err := validateSSEDataJSON(chunk); err != nil {
		t.Fatalf("validateSSEDataJSON() error = %v", err)
	}
}
