package executor

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/shinmentakezo07/shinway/v7/internal/config"
	shinwayauth "github.com/shinmentakezo07/shinway/v7/sdk/shinway/auth"
	shinwayexecutor "github.com/shinmentakezo07/shinway/v7/sdk/shinway/executor"
	sdktranslator "github.com/shinmentakezo07/shinway/v7/sdk/translator"
)

func TestOpenAICompatExecutorRejectsNonSSEStream(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, "<html><body>upstream blocked</body></html>")
	}))
	defer server.Close()

	executor := NewOpenAICompatExecutor("test-provider", &config.Config{})
	auth := &shinwayauth.Auth{
		ID:       "test-auth",
		Provider: "test-provider",
		Attributes: map[string]string{
			"base_url": server.URL + "/v1",
			"api_key":  "test-key",
		},
	}

	result, err := executor.ExecuteStream(context.Background(), auth, shinwayexecutor.Request{
		Model:   "gpt-test",
		Payload: []byte(`{"model":"gpt-test","stream":true,"messages":[{"role":"user","content":"hi"}]}`),
	}, shinwayexecutor.Options{
		SourceFormat: sdktranslator.FromString("openai"),
		Stream:       true,
	})
	if err != nil {
		t.Fatalf("ExecuteStream() error = %v, want a stream result", err)
	}
	if result == nil || result.Chunks == nil {
		t.Fatal("ExecuteStream() returned no chunks")
	}

	var streamErr error
	for chunk := range result.Chunks {
		if chunk.Err != nil {
			streamErr = chunk.Err
		}
	}
	if streamErr == nil {
		t.Fatal("stream error = nil, want a non-SSE error")
	}
	status, ok := streamErr.(interface{ StatusCode() int })
	if !ok || status.StatusCode() != http.StatusBadGateway {
		t.Fatalf("stream error status = %v, want %d", streamErr, http.StatusBadGateway)
	}
	if !strings.Contains(streamErr.Error(), "non-SSE") {
		t.Fatalf("stream error = %q, want it to mention non-SSE", streamErr.Error())
	}
}

func TestOpenAICompatExecutorAcceptsSSEStream(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, "data: {\"id\":\"chatcmpl-1\",\"object\":\"chat.completion.chunk\",\"created\":1,\"model\":\"gpt-test\",\"choices\":[{\"index\":0,\"delta\":{\"content\":\"hi\"},\"finish_reason\":null}]}\n\n")
		_, _ = io.WriteString(w, "data: [DONE]\n\n")
	}))
	defer server.Close()

	executor := NewOpenAICompatExecutor("test-provider", &config.Config{})
	auth := &shinwayauth.Auth{
		ID:       "test-auth",
		Provider: "test-provider",
		Attributes: map[string]string{
			"base_url": server.URL + "/v1",
			"api_key":  "test-key",
		},
	}

	result, err := executor.ExecuteStream(context.Background(), auth, shinwayexecutor.Request{
		Model:   "gpt-test",
		Payload: []byte(`{"model":"gpt-test","stream":true,"messages":[{"role":"user","content":"hi"}]}`),
	}, shinwayexecutor.Options{
		SourceFormat: sdktranslator.FromString("openai"),
		Stream:       true,
	})
	if err != nil {
		t.Fatalf("ExecuteStream() error = %v, want a stream result", err)
	}
	if result == nil || result.Chunks == nil {
		t.Fatal("ExecuteStream() returned no chunks")
	}

	var payloads int
	for chunk := range result.Chunks {
		if chunk.Err != nil {
			t.Fatalf("stream error = %v, want a successful SSE stream", chunk.Err)
		}
		if len(chunk.Payload) > 0 {
			payloads++
		}
	}
	if payloads == 0 {
		t.Fatal("stream produced no payloads")
	}
}

func TestOpenAICompatExecutorSurfacesInBandSSEError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, "data: {\"error\":{\"message\":\"quota exceeded in stream\"}}\n\n")
		_, _ = io.WriteString(w, "data: [DONE]\n\n")
	}))
	defer server.Close()

	executor := NewOpenAICompatExecutor("test-provider", &config.Config{})
	auth := &shinwayauth.Auth{
		ID:       "test-auth",
		Provider: "test-provider",
		Attributes: map[string]string{
			"base_url": server.URL + "/v1",
			"api_key":  "test-key",
		},
	}

	result, err := executor.ExecuteStream(context.Background(), auth, shinwayexecutor.Request{
		Model:   "gpt-test",
		Payload: []byte(`{"model":"gpt-test","stream":true,"messages":[{"role":"user","content":"hi"}]}`),
	}, shinwayexecutor.Options{
		SourceFormat: sdktranslator.FromString("openai"),
		Stream:       true,
	})
	if err != nil {
		t.Fatalf("ExecuteStream() error = %v, want a stream result", err)
	}
	if result == nil || result.Chunks == nil {
		t.Fatal("ExecuteStream() returned no chunks")
	}

	var streamErr error
	for chunk := range result.Chunks {
		if chunk.Err != nil {
			streamErr = chunk.Err
		}
	}
	if streamErr == nil {
		t.Fatal("stream error = nil, want an in-band SSE error")
	}
	if !strings.Contains(streamErr.Error(), "quota exceeded in stream") {
		t.Fatalf("stream error = %q, want the upstream message", streamErr.Error())
	}
}
