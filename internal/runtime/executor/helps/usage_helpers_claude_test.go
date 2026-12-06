package helps

import "testing"

func TestClaudeStreamUsageMergesStartAndDelta(t *testing.T) {
	start := []byte(`data: {"type":"message_start","message":{"usage":{"input_tokens":10,"cache_read_input_tokens":4,"cache_creation_input_tokens":2}}}`)
	delta := []byte(`data: {"type":"message_delta","usage":{"output_tokens":7}}`)

	startDetail, ok := ParseClaudeStreamUsage(start)
	if !ok {
		t.Fatal("ParseClaudeStreamUsage(message_start) = false")
	}
	deltaDetail, ok := ParseClaudeStreamUsage(delta)
	if !ok {
		t.Fatal("ParseClaudeStreamUsage(message_delta) = false")
	}
	merged := MergeClaudeStreamUsageDetails(startDetail, deltaDetail)
	if merged.InputTokens != 10 || merged.OutputTokens != 7 {
		t.Fatalf("merged tokens = input %d output %d, want 10/7", merged.InputTokens, merged.OutputTokens)
	}
	if merged.CacheReadTokens != 4 || merged.CacheCreationTokens != 2 {
		t.Fatalf("merged cache = read %d creation %d, want 4/2", merged.CacheReadTokens, merged.CacheCreationTokens)
	}
	if merged.TotalTokens != 23 {
		t.Fatalf("merged total = %d, want 23", merged.TotalTokens)
	}
}
