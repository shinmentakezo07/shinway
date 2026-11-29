package handlers

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
)

type openAIResponsesStreamErrorChunk struct {
	Type           string `json:"type"`
	Code           string `json:"code"`
	Message        string `json:"message"`
	SequenceNumber int    `json:"sequence_number"`
}

// openAIResponsesFailedEvent is the terminal response.failed event. OpenAI SDK
// clients treat response.completed / response.incomplete / response.failed as
// the three terminal states of a Responses stream, so a mid-stream failure must
// emit response.failed rather than only a bare "error" event.
type openAIResponsesFailedEvent struct {
	Type           string                      `json:"type"`
	SequenceNumber int                         `json:"sequence_number"`
	Response       openAIResponsesFailedRecord `json:"response"`
}

type openAIResponsesFailedRecord struct {
	ID     string                       `json:"id"`
	Object string                       `json:"object"`
	Status string                       `json:"status"`
	Error  openAIResponsesFailedDetails `json:"error"`
}

type openAIResponsesFailedDetails struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

// BuildOpenAIResponsesFailedEvent builds a terminal response.failed event for a
// stream that failed after headers were committed.
func BuildOpenAIResponsesFailedEvent(status int, errText string, sequenceNumber int, responseID string) []byte {
	if status <= 0 {
		status = http.StatusInternalServerError
	}
	if sequenceNumber < 0 {
		sequenceNumber = 0
	}

	message := strings.TrimSpace(errText)
	if message == "" {
		message = http.StatusText(status)
	}
	code := openAIResponsesStreamErrorCode(status)

	// Reuse the error-chunk parser so structured upstream errors keep their
	// original code and message.
	if parsed := BuildOpenAIResponsesStreamErrorChunk(status, errText, sequenceNumber); len(parsed) > 0 {
		var chunk openAIResponsesStreamErrorChunk
		if json.Unmarshal(parsed, &chunk) == nil {
			if strings.TrimSpace(chunk.Message) != "" {
				message = chunk.Message
			}
			if strings.TrimSpace(chunk.Code) != "" {
				code = chunk.Code
			}
		}
	}

	event := openAIResponsesFailedEvent{
		Type:           "response.failed",
		SequenceNumber: sequenceNumber,
		Response: openAIResponsesFailedRecord{
			ID:     responseID,
			Object: "response",
			Status: "failed",
			Error:  openAIResponsesFailedDetails{Code: code, Message: message},
		},
	}
	if data, err := json.Marshal(event); err == nil {
		return data
	}
	return []byte(`{"type":"response.failed","sequence_number":0,"response":{"id":"","object":"response","status":"failed","error":{"code":"internal_server_error","message":"internal error"}}}`)
}

func openAIResponsesStreamErrorCode(status int) string {
	switch status {
	case http.StatusUnauthorized:
		return "invalid_api_key"
	case http.StatusForbidden:
		return "insufficient_quota"
	case http.StatusTooManyRequests:
		return "rate_limit_exceeded"
	case http.StatusNotFound:
		return "model_not_found"
	case http.StatusRequestTimeout:
		return "request_timeout"
	default:
		if status >= http.StatusInternalServerError {
			return "internal_server_error"
		}
		if status >= http.StatusBadRequest {
			return "invalid_request_error"
		}
		return "unknown_error"
	}
}

// BuildOpenAIResponsesStreamErrorChunk builds an OpenAI Responses streaming error chunk.
//
// Important: OpenAI's HTTP error bodies are shaped like {"error":{...}}; those are valid for
// non-streaming responses, but streaming clients validate SSE `data:` payloads against a union
// of chunks that requires a top-level `type` field.
func BuildOpenAIResponsesStreamErrorChunk(status int, errText string, sequenceNumber int) []byte {
	if status <= 0 {
		status = http.StatusInternalServerError
	}
	if sequenceNumber < 0 {
		sequenceNumber = 0
	}

	message := strings.TrimSpace(errText)
	if message == "" {
		message = http.StatusText(status)
	}

	code := openAIResponsesStreamErrorCode(status)

	trimmed := strings.TrimSpace(errText)
	if trimmed != "" && json.Valid([]byte(trimmed)) {
		var payload map[string]any
		if err := json.Unmarshal([]byte(trimmed), &payload); err == nil {
			if t, ok := payload["type"].(string); ok && strings.TrimSpace(t) == "error" {
				if m, ok := payload["message"].(string); ok && strings.TrimSpace(m) != "" {
					message = strings.TrimSpace(m)
				}
				if v, ok := payload["code"]; ok && v != nil {
					if c, ok := v.(string); ok && strings.TrimSpace(c) != "" {
						code = strings.TrimSpace(c)
					} else {
						code = strings.TrimSpace(fmt.Sprint(v))
					}
				}
				if v, ok := payload["sequence_number"].(float64); ok && sequenceNumber == 0 {
					sequenceNumber = int(v)
				}
			}
			if e, ok := payload["error"].(map[string]any); ok {
				if m, ok := e["message"].(string); ok && strings.TrimSpace(m) != "" {
					message = strings.TrimSpace(m)
				}
				if v, ok := e["code"]; ok && v != nil {
					if c, ok := v.(string); ok && strings.TrimSpace(c) != "" {
						code = strings.TrimSpace(c)
					} else {
						code = strings.TrimSpace(fmt.Sprint(v))
					}
				}
			}
		}
	}

	if strings.TrimSpace(code) == "" {
		code = "unknown_error"
	}

	data, err := json.Marshal(openAIResponsesStreamErrorChunk{
		Type:           "error",
		Code:           code,
		Message:        message,
		SequenceNumber: sequenceNumber,
	})
	if err == nil {
		return data
	}

	// Extremely defensive fallback.
	data, _ = json.Marshal(openAIResponsesStreamErrorChunk{
		Type:           "error",
		Code:           "internal_server_error",
		Message:        message,
		SequenceNumber: sequenceNumber,
	})
	if len(data) > 0 {
		return data
	}
	return []byte(`{"type":"error","code":"internal_server_error","message":"internal error","sequence_number":0}`)
}
