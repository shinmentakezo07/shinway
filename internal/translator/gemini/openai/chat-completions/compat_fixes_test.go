package chat_completions

import (
	"context"
	"testing"

	"github.com/tidwall/gjson"
)

func TestConvertOpenAIRequestToGeminiSamplingControls(t *testing.T) {
	input := `{
		"model":"gemini","messages":[{"role":"user","content":"hi"}],
		"stop":["END"],"presence_penalty":0.5,"frequency_penalty":0.25,
		"seed":42,"logprobs":true,"top_logprobs":3
	}`
	out := ConvertOpenAIRequestToGemini("gemini-3-pro", []byte(input), false)

	if got := gjson.GetBytes(out, "generationConfig.stopSequences.0").String(); got != "END" {
		t.Fatalf("stopSequences.0 = %q, want END", got)
	}
	if got := gjson.GetBytes(out, "generationConfig.presencePenalty").Float(); got != 0.5 {
		t.Fatalf("presencePenalty = %v, want 0.5", got)
	}
	if got := gjson.GetBytes(out, "generationConfig.frequencyPenalty").Float(); got != 0.25 {
		t.Fatalf("frequencyPenalty = %v, want 0.25", got)
	}
	if got := gjson.GetBytes(out, "generationConfig.seed").Int(); got != 42 {
		t.Fatalf("seed = %d, want 42", got)
	}
	if !gjson.GetBytes(out, "generationConfig.responseLogprobs").Bool() {
		t.Fatalf("responseLogprobs must be true: %s", out)
	}
	if got := gjson.GetBytes(out, "generationConfig.logprobs").Int(); got != 3 {
		t.Fatalf("logprobs = %d, want 3", got)
	}
}

func TestConvertOpenAIRequestToGeminiToolChoice(t *testing.T) {
	input := `{
		"model":"gemini","messages":[{"role":"user","content":"hi"}],
		"tools":[{"type":"function","function":{"name":"lookup","parameters":{"type":"object","properties":{}}}}],
		"tool_choice":"required"
	}`
	out := ConvertOpenAIRequestToGemini("gemini-3-pro", []byte(input), false)

	if got := gjson.GetBytes(out, "toolConfig.functionCallingConfig.mode").String(); got != "ANY" {
		t.Fatalf("functionCallingConfig.mode = %q, want ANY", got)
	}
}

func TestConvertOpenAIRequestToGeminiSpecificToolChoice(t *testing.T) {
	input := `{
		"model":"gemini","messages":[{"role":"user","content":"hi"}],
		"tools":[{"type":"function","function":{"name":"lookup","parameters":{"type":"object","properties":{}}}}],
		"tool_choice":{"type":"function","function":{"name":"lookup"}}
	}`
	out := ConvertOpenAIRequestToGemini("gemini-3-pro", []byte(input), false)

	if got := gjson.GetBytes(out, "toolConfig.functionCallingConfig.mode").String(); got != "ANY" {
		t.Fatalf("functionCallingConfig.mode = %q, want ANY", got)
	}
	if got := gjson.GetBytes(out, "toolConfig.functionCallingConfig.allowedFunctionNames.0").String(); got != "lookup" {
		t.Fatalf("allowedFunctionNames.0 = %q, want lookup", got)
	}
}

func TestConvertGeminiResponseToOpenAINonStreamFinishReasons(t *testing.T) {
	raw := []byte(`{
		"candidates":[{"index":0,"finishReason":"MAX_TOKENS","content":{"parts":[{"text":"hi"}]}}],
		"usageMetadata":{"promptTokenCount":1,"candidatesTokenCount":2,"totalTokenCount":3}
	}`)
	out := ConvertGeminiResponseToOpenAINonStream(context.Background(), "", nil, nil, raw, nil)
	if got := gjson.GetBytes(out, "choices.0.finish_reason").String(); got != "length" {
		t.Fatalf("finish_reason = %q, want length", got)
	}

	rawSafety := []byte(`{
		"candidates":[{"index":0,"finishReason":"SAFETY","content":{"parts":[{"text":""}]}}],
		"usageMetadata":{"promptTokenCount":1,"candidatesTokenCount":0,"totalTokenCount":1}
	}`)
	out = ConvertGeminiResponseToOpenAINonStream(context.Background(), "", nil, nil, rawSafety, nil)
	if got := gjson.GetBytes(out, "choices.0.finish_reason").String(); got != "content_filter" {
		t.Fatalf("finish_reason = %q, want content_filter", got)
	}
}

func TestConvertGeminiResponseToOpenAINonStreamGroundingAnnotations(t *testing.T) {
	raw := []byte(`{
		"candidates":[{
			"index":0,"finishReason":"STOP",
			"content":{"parts":[{"text":"answer"}]},
			"groundingMetadata":{"groundingChunks":[
				{"web":{"uri":"https://example.com","title":"Example"}},
				{"web":{"uri":"https://second.example","title":"Second"}}
			]}
		}],
		"usageMetadata":{"promptTokenCount":1,"candidatesTokenCount":1,"totalTokenCount":2}
	}`)
	out := ConvertGeminiResponseToOpenAINonStream(context.Background(), "", nil, nil, raw, nil)

	annotations := gjson.GetBytes(out, "choices.0.message.annotations")
	if !annotations.IsArray() || len(annotations.Array()) != 2 {
		t.Fatalf("annotations = %s, want 2 url citations", annotations.Raw)
	}
	if got := annotations.Array()[0].Get("url").String(); got != "https://example.com" {
		t.Fatalf("annotation url = %q, want https://example.com", got)
	}
	if got := annotations.Array()[0].Get("type").String(); got != "url_citation" {
		t.Fatalf("annotation type = %q, want url_citation", got)
	}
}
