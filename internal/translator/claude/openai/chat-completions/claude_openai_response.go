// Package openai provides response translation functionality for Claude Code to OpenAI API compatibility.
// This package handles the conversion of Claude Code API responses into OpenAI Chat Completions-compatible
// JSON format, transforming streaming events and non-streaming responses into the format
// expected by OpenAI API clients. It supports both streaming and non-streaming modes,
// handling text content, tool calls, reasoning content, and usage metadata appropriately.
package chat_completions

import (
	"bytes"
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/shinmentakezo07/shinway/v7/internal/translator/common"
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

var (
	dataTag = []byte("data:")
)

// ConvertAnthropicResponseToOpenAIParams holds parameters for response conversion
type ConvertAnthropicResponseToOpenAIParams struct {
	CreatedAt    int64
	ResponseID   string
	FinishReason string
	Usage        claudeUsageTokens
	// Tool calls accumulator for streaming
	ToolCallsAccumulator map[int]*ToolCallAccumulator
	// ToolCallIndexes remaps Anthropic content-block indexes to dense OpenAI
	// tool-call ordinals (0, 1, 2, ...) for the streaming path. Anthropic
	// numbers every content block in a message, so a tool_use block that
	// follows a text block has block index 1; OpenAI clients accumulate
	// delta.tool_calls keyed by index and expect the ordinals to start at 0
	// with no gaps, or they drop the tool call before executing it.
	ToolCallIndexes *common.ToolCallIndexMapper
	// IncludeUsage mirrors OpenAI stream_options.include_usage. When true the
	// translator emits a final choices:[] chunk carrying the usage totals.
	IncludeUsage bool
	// Signature is the last thinking signature_delta seen on the stream.
	Signature string
	// Annotations collects citations and server-tool metadata for the
	// non-streaming response.
	Annotations []string
}

type claudeUsageTokens struct {
	InputTokens              int64
	OutputTokens             int64
	CacheCreationInputTokens int64
	CacheReadInputTokens     int64
	HasUsage                 bool
}

// ToolCallAccumulator holds the state for accumulating tool call data
type ToolCallAccumulator struct {
	ID        string
	Name      string
	Arguments strings.Builder
}

func (u *claudeUsageTokens) Merge(usage gjson.Result) {
	if !usage.Exists() {
		return
	}
	u.HasUsage = true
	if inputTokens := usage.Get("input_tokens"); inputTokens.Exists() {
		u.InputTokens = inputTokens.Int()
	}
	if outputTokens := usage.Get("output_tokens"); outputTokens.Exists() {
		u.OutputTokens = outputTokens.Int()
	}
	if cacheCreationInputTokens := usage.Get("cache_creation_input_tokens"); cacheCreationInputTokens.Exists() {
		u.CacheCreationInputTokens = cacheCreationInputTokens.Int()
	}
	if cacheReadInputTokens := usage.Get("cache_read_input_tokens"); cacheReadInputTokens.Exists() {
		u.CacheReadInputTokens = cacheReadInputTokens.Int()
	}
}

func (u claudeUsageTokens) OpenAIUsage() (promptTokens, completionTokens, totalTokens, cachedTokens int64) {
	cachedTokens = u.CacheReadInputTokens
	promptTokens = u.InputTokens + u.CacheCreationInputTokens + cachedTokens
	completionTokens = u.OutputTokens
	totalTokens = promptTokens + completionTokens
	return promptTokens, completionTokens, totalTokens, cachedTokens
}

// ConvertClaudeResponseToOpenAI converts Claude Code streaming response format to OpenAI Chat Completions format.
// This function processes various Claude Code event types and transforms them into OpenAI-compatible JSON responses.
// It handles text content, tool calls, reasoning content, and usage metadata, outputting responses that match
// the OpenAI API format. The function supports incremental updates for streaming responses.
//
// Parameters:
//   - ctx: The context for the request, used for cancellation and timeout handling
//   - modelName: The name of the model being used for the response
//   - rawJSON: The raw JSON response from the Claude Code API
//   - param: A pointer to a parameter object for maintaining state between calls
//
// Returns:
//   - [][]byte: A slice of OpenAI-compatible JSON responses
func ConvertClaudeResponseToOpenAI(_ context.Context, modelName string, originalRequestRawJSON, requestRawJSON, rawJSON []byte, param *any) [][]byte {
	if *param == nil {
		*param = &ConvertAnthropicResponseToOpenAIParams{
			CreatedAt:       0,
			ResponseID:      "",
			FinishReason:    "",
			ToolCallIndexes: common.NewToolCallIndexMapper(),
			IncludeUsage:    gjson.GetBytes(originalRequestRawJSON, "stream_options.include_usage").Bool(),
		}
	}

	if !bytes.HasPrefix(rawJSON, dataTag) {
		return [][]byte{}
	}
	rawJSON = bytes.TrimSpace(rawJSON[5:])

	root := gjson.ParseBytes(rawJSON)
	eventType := root.Get("type").String()

	// Base OpenAI streaming response template
	template := []byte(`{"id":"","object":"chat.completion.chunk","created":0,"model":"","choices":[{"index":0,"delta":{},"finish_reason":null}]}`)

	// Set model
	if modelName != "" {
		template, _ = sjson.SetBytes(template, "model", modelName)
	}

	// Set response ID and creation time
	if (*param).(*ConvertAnthropicResponseToOpenAIParams).ResponseID != "" {
		template, _ = sjson.SetBytes(template, "id", (*param).(*ConvertAnthropicResponseToOpenAIParams).ResponseID)
	}
	if (*param).(*ConvertAnthropicResponseToOpenAIParams).CreatedAt > 0 {
		template, _ = sjson.SetBytes(template, "created", (*param).(*ConvertAnthropicResponseToOpenAIParams).CreatedAt)
	}

	switch eventType {
	case "message_start":
		// Initialize response with message metadata when a new message begins
		if message := root.Get("message"); message.Exists() {
			(*param).(*ConvertAnthropicResponseToOpenAIParams).ResponseID = message.Get("id").String()
			(*param).(*ConvertAnthropicResponseToOpenAIParams).CreatedAt = time.Now().Unix()

			template, _ = sjson.SetBytes(template, "id", (*param).(*ConvertAnthropicResponseToOpenAIParams).ResponseID)
			template, _ = sjson.SetBytes(template, "model", modelName)
			template, _ = sjson.SetBytes(template, "created", (*param).(*ConvertAnthropicResponseToOpenAIParams).CreatedAt)

			// Set initial role to assistant for the response
			template, _ = sjson.SetBytes(template, "choices.0.delta.role", "assistant")

			// Initialize tool calls accumulator for tracking tool call progress
			if (*param).(*ConvertAnthropicResponseToOpenAIParams).ToolCallsAccumulator == nil {
				(*param).(*ConvertAnthropicResponseToOpenAIParams).ToolCallsAccumulator = make(map[int]*ToolCallAccumulator)
			}
			if (*param).(*ConvertAnthropicResponseToOpenAIParams).ToolCallIndexes == nil {
				(*param).(*ConvertAnthropicResponseToOpenAIParams).ToolCallIndexes = common.NewToolCallIndexMapper()
			}
			(*param).(*ConvertAnthropicResponseToOpenAIParams).Usage.Merge(message.Get("usage"))
		}
		return [][]byte{template}

	case "content_block_start":
		// Start of a content block (text, tool use, or reasoning)
		if contentBlock := root.Get("content_block"); contentBlock.Exists() {
			blockType := contentBlock.Get("type").String()

			if blockType == "tool_use" {
				// Start of tool call - initialize accumulator to track arguments
				toolCallID := contentBlock.Get("id").String()
				toolName := contentBlock.Get("name").String()
				index := int(root.Get("index").Int())

				if (*param).(*ConvertAnthropicResponseToOpenAIParams).ToolCallsAccumulator == nil {
					(*param).(*ConvertAnthropicResponseToOpenAIParams).ToolCallsAccumulator = make(map[int]*ToolCallAccumulator)
				}

				(*param).(*ConvertAnthropicResponseToOpenAIParams).ToolCallsAccumulator[index] = &ToolCallAccumulator{
					ID:   toolCallID,
					Name: toolName,
				}

				// Anthropic block indexes count text/thinking blocks too, so
				// they cannot be used as OpenAI tool_calls indexes: clients
				// accumulate delta.tool_calls keyed by index and expect dense
				// zero-based tool-call ordinals. Remap the block index to the
				// next dense ordinal instead.
				toolCallIndex := (*param).(*ConvertAnthropicResponseToOpenAIParams).ToolCallIndexes.Assign(index)

				// Emit the id/type/name immediately, matching OpenAI's real
				// streaming shape: the first tool_calls delta chunk carries
				// id+type+function.name with empty arguments; argument text
				// arrives in later chunks keyed by the same index.
				template, _ = sjson.SetBytes(template, "choices.0.delta.tool_calls.0.index", toolCallIndex)
				template, _ = sjson.SetBytes(template, "choices.0.delta.tool_calls.0.id", toolCallID)
				template, _ = sjson.SetBytes(template, "choices.0.delta.tool_calls.0.type", "function")
				template, _ = sjson.SetBytes(template, "choices.0.delta.tool_calls.0.function.name", toolName)
				template, _ = sjson.SetBytes(template, "choices.0.delta.tool_calls.0.function.arguments", "")
				return [][]byte{template}
			}

			if blockType == "thinking" {
				if signature := contentBlock.Get("signature"); signature.Exists() && signature.String() != "" {
					(*param).(*ConvertAnthropicResponseToOpenAIParams).Signature = signature.String()
				}
				return [][]byte{}
			}

			// Server-side tools (web search, etc.) and their results have no
			// OpenAI chat-completions equivalent. Preserve them as annotations so
			// clients can inspect the activity instead of losing it silently.
			if blockType == "server_tool_use" || blockType == "web_search_tool_result" {
				annotation := buildServerToolAnnotation(blockType, contentBlock)
				if annotation != "" {
					st := (*param).(*ConvertAnthropicResponseToOpenAIParams)
					st.Annotations = append(st.Annotations, annotation)
					template, _ = sjson.SetRawBytes(template, "choices.0.delta.annotations", []byte("["+annotation+"]"))
					return [][]byte{template}
				}
				return [][]byte{}
			}

			if blockType == "redacted_thinking" {
				// Surface a marker so clients know reasoning existed but was
				// withheld, without inventing thinking text.
				template, _ = sjson.SetBytes(template, "choices.0.delta.reasoning_redacted", true)
				return [][]byte{template}
			}
		}
		return [][]byte{}

	case "content_block_delta":
		// Handle content delta (text, tool use arguments, or reasoning content)
		hasContent := false
		if delta := root.Get("delta"); delta.Exists() {
			deltaType := delta.Get("type").String()

			switch deltaType {
			case "text_delta":
				// Text content delta - send incremental text updates
				if text := delta.Get("text"); text.Exists() {
					template, _ = sjson.SetBytes(template, "choices.0.delta.content", text.String())
					hasContent = true
				}
			case "thinking_delta":
				// Accumulate reasoning/thinking content
				if thinking := delta.Get("thinking"); thinking.Exists() {
					template, _ = sjson.SetBytes(template, "choices.0.delta.reasoning_content", thinking.String())
					hasContent = true
				}
			case "input_json_delta":
				// Tool use input delta - stream the partial JSON fragment
				// immediately as an OpenAI-style tool_calls.function.arguments
				// delta, keyed by index, matching real OpenAI streaming
				// behavior. Still track the full string in the accumulator so
				// the non-streaming path and any downstream consumers that
				// need the complete arguments can use it.
				if partialJSON := delta.Get("partial_json"); partialJSON.Exists() {
					index := int(root.Get("index").Int())
					accumulator := (*param).(*ConvertAnthropicResponseToOpenAIParams).ToolCallsAccumulator[index]
					if accumulator == nil {
						// Server tool blocks (web_search, etc.) stream their input
						// here too. They are surfaced as annotations, not client
						// tool calls, so do not emit an anonymous tool_call delta.
						return [][]byte{}
					}
					accumulator.Arguments.WriteString(partialJSON.String())
					if partialJSON.String() != "" {
						// Emit the dense tool-call ordinal, not the Anthropic
						// content-block index, so clients concatenating
						// arguments by index see a gap-free sequence.
						toolCallIndex := (*param).(*ConvertAnthropicResponseToOpenAIParams).ToolCallIndexes.Assign(index)
						template, _ = sjson.SetBytes(template, "choices.0.delta.tool_calls.0.index", toolCallIndex)
						template, _ = sjson.SetBytes(template, "choices.0.delta.tool_calls.0.function.arguments", partialJSON.String())
						return [][]byte{template}
					}
				}
				return [][]byte{}
			case "signature_delta":
				if signature := delta.Get("signature"); signature.Exists() && signature.String() != "" {
					st := (*param).(*ConvertAnthropicResponseToOpenAIParams)
					st.Signature = signature.String()
					template, _ = sjson.SetBytes(template, "choices.0.delta.reasoning_signature", signature.String())
					return [][]byte{template}
				}
				return [][]byte{}
			case "citations_delta":
				if citation := delta.Get("citation"); citation.Exists() && citation.IsObject() {
					st := (*param).(*ConvertAnthropicResponseToOpenAIParams)
					st.Annotations = append(st.Annotations, citation.Raw)
					template, _ = sjson.SetRawBytes(template, "choices.0.delta.annotations", []byte("["+citation.Raw+"]"))
					return [][]byte{template}
				}
				return [][]byte{}
			}
		}
		if hasContent {
			return [][]byte{template}
		} else {
			return [][]byte{}
		}

	case "content_block_stop":
		// End of content block. Tool call id/name and argument fragments were
		// already streamed incrementally (content_block_start and each
		// input_json_delta above), matching real OpenAI streaming behavior
		// where a client concatenates tool_calls[].function.arguments by
		// index as chunks arrive. Re-emitting the full accumulated arguments
		// here would duplicate them for any client that does that
		// concatenation. If a tool call never received any input_json_delta
		// (empty-argument tool call), emit the empty-object arguments once so
		// the client still ends up with valid, parseable JSON.
		index := int(root.Get("index").Int())
		if (*param).(*ConvertAnthropicResponseToOpenAIParams).ToolCallsAccumulator != nil {
			if accumulator, exists := (*param).(*ConvertAnthropicResponseToOpenAIParams).ToolCallsAccumulator[index]; exists {
				delete((*param).(*ConvertAnthropicResponseToOpenAIParams).ToolCallsAccumulator, index)
				if accumulator.Arguments.Len() == 0 {
					toolCallIndex := (*param).(*ConvertAnthropicResponseToOpenAIParams).ToolCallIndexes.Assign(index)
					template, _ = sjson.SetBytes(template, "choices.0.delta.tool_calls.0.index", toolCallIndex)
					template, _ = sjson.SetBytes(template, "choices.0.delta.tool_calls.0.function.arguments", "{}")
					return [][]byte{template}
				}
			}
		}
		return [][]byte{}

	case "message_delta":
		// Handle message-level changes including stop reason and usage
		if delta := root.Get("delta"); delta.Exists() {
			if stopReason := delta.Get("stop_reason"); stopReason.Exists() && stopReason.String() != "" {
				(*param).(*ConvertAnthropicResponseToOpenAIParams).FinishReason = mapAnthropicStopReasonToOpenAI(stopReason.String())
				template, _ = sjson.SetBytes(template, "choices.0.finish_reason", (*param).(*ConvertAnthropicResponseToOpenAIParams).FinishReason)
			}
		}

		// Handle usage information for token counts
		if usage := root.Get("usage"); usage.Exists() {
			(*param).(*ConvertAnthropicResponseToOpenAIParams).Usage.Merge(usage)
			promptTokens, completionTokens, totalTokens, cachedTokens := (*param).(*ConvertAnthropicResponseToOpenAIParams).Usage.OpenAIUsage()
			template, _ = sjson.SetBytes(template, "usage.prompt_tokens", promptTokens)
			template, _ = sjson.SetBytes(template, "usage.completion_tokens", completionTokens)
			template, _ = sjson.SetBytes(template, "usage.total_tokens", totalTokens)
			template, _ = sjson.SetBytes(template, "usage.prompt_tokens_details.cached_tokens", cachedTokens)
		}
		return [][]byte{template}

	case "message_stop":
		st := (*param).(*ConvertAnthropicResponseToOpenAIParams)
		if !st.IncludeUsage || !st.Usage.HasUsage {
			return [][]byte{}
		}
		// OpenAI emits a dedicated final chunk with an empty choices array when
		// stream_options.include_usage is set.
		usageChunk := []byte(`{"id":"","object":"chat.completion.chunk","created":0,"model":"","choices":[],"usage":{}}`)
		usageChunk, _ = sjson.SetBytes(usageChunk, "id", st.ResponseID)
		usageChunk, _ = sjson.SetBytes(usageChunk, "created", st.CreatedAt)
		usageChunk, _ = sjson.SetBytes(usageChunk, "model", modelName)
		promptTokens, completionTokens, totalTokens, cachedTokens := st.Usage.OpenAIUsage()
		usageChunk, _ = sjson.SetBytes(usageChunk, "usage.prompt_tokens", promptTokens)
		usageChunk, _ = sjson.SetBytes(usageChunk, "usage.completion_tokens", completionTokens)
		usageChunk, _ = sjson.SetBytes(usageChunk, "usage.total_tokens", totalTokens)
		usageChunk, _ = sjson.SetBytes(usageChunk, "usage.prompt_tokens_details.cached_tokens", cachedTokens)
		return [][]byte{usageChunk}

	case "ping":
		// Ping events for keeping connection alive - no output needed
		return [][]byte{}

	case "error":
		// Error event - format and return error response
		if errorData := root.Get("error"); errorData.Exists() {
			errorJSON := []byte(`{"error":{"message":"","type":""}}`)
			errorJSON, _ = sjson.SetBytes(errorJSON, "error.message", errorData.Get("message").String())
			errorJSON, _ = sjson.SetBytes(errorJSON, "error.type", errorData.Get("type").String())
			return [][]byte{errorJSON}
		}
		return [][]byte{}

	default:
		// Unknown event type - ignore
		return [][]byte{}
	}
}

// mapAnthropicStopReasonToOpenAI maps Anthropic stop reasons to OpenAI stop reasons
func mapAnthropicStopReasonToOpenAI(anthropicReason string) string {
	switch anthropicReason {
	case "end_turn":
		return "stop"
	case "tool_use":
		return "tool_calls"
	case "max_tokens", "model_context_window_exceeded":
		return "length"
	case "stop_sequence":
		return "stop"
	case "refusal":
		return "content_filter"
	case "pause_turn":
		// The model paused a long-running turn. OpenAI has no equivalent, so
		// report a normal stop; callers may resend to continue.
		return "stop"
	default:
		return "stop"
	}
}

// buildServerToolAnnotation converts an Anthropic server-tool block into a
// compact annotation object. OpenAI chat completions has no server-tool concept,
// so annotations preserve the activity without fabricating client tool calls.
func buildServerToolAnnotation(blockType string, block gjson.Result) string {
	if blockType == "server_tool_use" {
		annotation := []byte(`{"type":"server_tool_use","name":""}`)
		annotation, _ = sjson.SetBytes(annotation, "name", block.Get("name").String())
		if id := block.Get("id").String(); id != "" {
			annotation, _ = sjson.SetBytes(annotation, "id", id)
		}
		if input := block.Get("input"); input.Exists() {
			annotation, _ = sjson.SetRawBytes(annotation, "input", []byte(input.Raw))
		}
		return string(annotation)
	}
	results := block.Get("content")
	if !results.IsArray() || len(results.Array()) == 0 {
		return ""
	}
	annotation := []byte(`{"type":"web_search_result","results":[]}`)
	var items []string
	results.ForEach(func(_, item gjson.Result) bool {
		if item.Get("type").String() != "web_search_result" {
			return true
		}
		result := []byte(`{"type":"url_citation","url":"","title":""}`)
		result, _ = sjson.SetBytes(result, "url", item.Get("url").String())
		result, _ = sjson.SetBytes(result, "title", item.Get("title").String())
		items = append(items, string(result))
		return true
	})
	if len(items) == 0 {
		return ""
	}
	annotation, _ = sjson.SetRawBytes(annotation, "results", []byte("["+strings.Join(items, ",")+"]"))
	return string(annotation)
}

// ConvertClaudeResponseToOpenAINonStream converts a non-streaming Claude Code response to a non-streaming OpenAI response.
// This function processes the complete Claude Code response and transforms it into a single OpenAI-compatible
// JSON response. It handles message content, tool calls, reasoning content, and usage metadata, combining all
// the information into a single response that matches the OpenAI API format.
//
// Parameters:
//   - ctx: The context for the request, used for cancellation and timeout handling
//   - modelName: The name of the model being used for the response (unused in current implementation)
//   - rawJSON: The raw JSON response from the Claude Code API
//   - param: A pointer to a parameter object for the conversion (unused in current implementation)
//
// Returns:
//   - []byte: An OpenAI-compatible JSON response containing all message content and metadata
func ConvertClaudeResponseToOpenAINonStream(_ context.Context, _ string, originalRequestRawJSON, requestRawJSON, rawJSON []byte, _ *any) []byte {
	chunks := make([][]byte, 0)

	lines := bytes.Split(rawJSON, []byte("\n"))
	for _, line := range lines {
		if !bytes.HasPrefix(line, dataTag) {
			continue
		}
		chunks = append(chunks, bytes.TrimSpace(line[5:]))
	}

	// Base OpenAI non-streaming response template
	out := []byte(`{"id":"","object":"chat.completion","created":0,"model":"","choices":[{"index":0,"message":{"role":"assistant","content":""},"finish_reason":"stop"}],"usage":{"prompt_tokens":0,"completion_tokens":0,"total_tokens":0}}`)

	var messageID string
	var model string
	var createdAt int64
	var stopReason string
	var contentParts []string
	var reasoningParts []string
	var signature string
	var annotations []string
	usageTokens := claudeUsageTokens{}
	toolCallsAccumulator := make(map[int]*ToolCallAccumulator)

	for _, chunk := range chunks {
		root := gjson.ParseBytes(chunk)
		eventType := root.Get("type").String()

		switch eventType {
		case "message_start":
			// Extract initial message metadata including ID, model, and input token count
			if message := root.Get("message"); message.Exists() {
				messageID = message.Get("id").String()
				model = message.Get("model").String()
				createdAt = time.Now().Unix()
				usageTokens.Merge(message.Get("usage"))
			}

		case "content_block_start":
			// Handle different content block types at the beginning
			if contentBlock := root.Get("content_block"); contentBlock.Exists() {
				blockType := contentBlock.Get("type").String()
				if blockType == "thinking" {
					if sig := contentBlock.Get("signature"); sig.Exists() && sig.String() != "" {
						signature = sig.String()
					}
					continue
				} else if blockType == "tool_use" {
					// Initialize tool call accumulator for this index
					index := int(root.Get("index").Int())
					toolCallsAccumulator[index] = &ToolCallAccumulator{
						ID:   contentBlock.Get("id").String(),
						Name: contentBlock.Get("name").String(),
					}
				} else if blockType == "server_tool_use" || blockType == "web_search_tool_result" {
					if annotation := buildServerToolAnnotation(blockType, contentBlock); annotation != "" {
						annotations = append(annotations, annotation)
					}
				}
			}

		case "content_block_delta":
			// Process incremental content updates
			if delta := root.Get("delta"); delta.Exists() {
				deltaType := delta.Get("type").String()
				switch deltaType {
				case "text_delta":
					// Accumulate text content
					if text := delta.Get("text"); text.Exists() {
						contentParts = append(contentParts, text.String())
					}
				case "thinking_delta":
					// Accumulate reasoning/thinking content
					if thinking := delta.Get("thinking"); thinking.Exists() {
						reasoningParts = append(reasoningParts, thinking.String())
					}
				case "input_json_delta":
					// Accumulate tool call arguments
					if partialJSON := delta.Get("partial_json"); partialJSON.Exists() {
						index := int(root.Get("index").Int())
						if accumulator, exists := toolCallsAccumulator[index]; exists {
							accumulator.Arguments.WriteString(partialJSON.String())
						}
					}
				case "signature_delta":
					if sig := delta.Get("signature"); sig.Exists() && sig.String() != "" {
						signature = sig.String()
					}
				case "citations_delta":
					if citation := delta.Get("citation"); citation.Exists() && citation.IsObject() {
						annotations = append(annotations, citation.Raw)
					}
				}
			}

		case "content_block_stop":
			// Finalize tool call arguments for this index when content block ends
			index := int(root.Get("index").Int())
			if accumulator, exists := toolCallsAccumulator[index]; exists {
				if accumulator.Arguments.Len() == 0 {
					accumulator.Arguments.WriteString("{}")
				}
			}

		case "message_delta":
			// Extract stop reason and output token count when message ends
			if delta := root.Get("delta"); delta.Exists() {
				if sr := delta.Get("stop_reason"); sr.Exists() && sr.String() != "" {
					stopReason = sr.String()
				}
			}
			if usage := root.Get("usage"); usage.Exists() {
				usageTokens.Merge(usage)
			}
		}
	}

	if usageTokens.HasUsage {
		promptTokens, completionTokens, totalTokens, cachedTokens := usageTokens.OpenAIUsage()
		out, _ = sjson.SetBytes(out, "usage.prompt_tokens", promptTokens)
		out, _ = sjson.SetBytes(out, "usage.completion_tokens", completionTokens)
		out, _ = sjson.SetBytes(out, "usage.total_tokens", totalTokens)
		out, _ = sjson.SetBytes(out, "usage.prompt_tokens_details.cached_tokens", cachedTokens)
	}

	// Set basic response fields including message ID, creation time, and model
	out, _ = sjson.SetBytes(out, "id", messageID)
	out, _ = sjson.SetBytes(out, "created", createdAt)
	out, _ = sjson.SetBytes(out, "model", model)

	// Set message content by combining all text parts
	messageContent := strings.Join(contentParts, "")
	out, _ = sjson.SetBytes(out, "choices.0.message.content", messageContent)

	// Add reasoning content if available (following OpenAI reasoning format)
	if len(reasoningParts) > 0 {
		reasoningContent := strings.Join(reasoningParts, "")
		// Emit both names: reasoning_content is the widely used OpenAI-compatible
		// convention and matches the streaming path; reasoning is kept as an alias
		// for clients that read the older field.
		out, _ = sjson.SetBytes(out, "choices.0.message.reasoning_content", reasoningContent)
		out, _ = sjson.SetBytes(out, "choices.0.message.reasoning", reasoningContent)
	}

	if signature != "" {
		out, _ = sjson.SetBytes(out, "choices.0.message.reasoning_signature", signature)
	}
	if len(annotations) > 0 {
		out, _ = sjson.SetRawBytes(out, "choices.0.message.annotations", []byte("["+strings.Join(annotations, ",")+"]"))
	}

	// Set tool calls if any were accumulated during processing
	if len(toolCallsAccumulator) > 0 {
		toolCallsCount := 0
		maxIndex := -1
		for index := range toolCallsAccumulator {
			if index > maxIndex {
				maxIndex = index
			}
		}

		for i := 0; i <= maxIndex; i++ {
			accumulator, exists := toolCallsAccumulator[i]
			if !exists {
				continue
			}

			arguments := accumulator.Arguments.String()

			idPath := fmt.Sprintf("choices.0.message.tool_calls.%d.id", toolCallsCount)
			typePath := fmt.Sprintf("choices.0.message.tool_calls.%d.type", toolCallsCount)
			namePath := fmt.Sprintf("choices.0.message.tool_calls.%d.function.name", toolCallsCount)
			argumentsPath := fmt.Sprintf("choices.0.message.tool_calls.%d.function.arguments", toolCallsCount)

			out, _ = sjson.SetBytes(out, idPath, accumulator.ID)
			out, _ = sjson.SetBytes(out, typePath, "function")
			out, _ = sjson.SetBytes(out, namePath, accumulator.Name)
			out, _ = sjson.SetBytes(out, argumentsPath, arguments)
			toolCallsCount++
		}
		if toolCallsCount > 0 {
			out, _ = sjson.SetBytes(out, "choices.0.finish_reason", "tool_calls")
		} else if finishReason := mapAnthropicStopReasonToOpenAI(stopReason); finishReason != "stop" {
			out, _ = sjson.SetBytes(out, "choices.0.finish_reason", finishReason)
		}
	} else if finishReason := mapAnthropicStopReasonToOpenAI(stopReason); finishReason != "stop" {
		out, _ = sjson.SetBytes(out, "choices.0.finish_reason", finishReason)
	}

	return out
}
