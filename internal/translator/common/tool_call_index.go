package common

// ToolCallIndexMapper remaps provider content-block indexes to the dense,
// zero-based tool-call ordinals the OpenAI chat-completions streaming
// protocol requires.
//
// Upstream protocols such as Anthropic's number every content block in a
// message (text, thinking, and tool_use alike), so a tool_use block commonly
// starts at index 1 or higher. OpenAI clients accumulate
// delta.tool_calls[].function.arguments keyed by delta.tool_calls[].index
// and expect those indexes to be dense tool-call ordinals: the first tool
// call is 0, the second 1, and so on. Emitting the raw block index produces
// gaps that make strict clients (opencode and other AI-SDK based agents)
// drop the tool call before executing it.
//
// The mapper is stateful and must live for the whole stream: keep it in the
// conversion params created for the response.
type ToolCallIndexMapper struct {
	assigned map[int]int
	next     int
}

// NewToolCallIndexMapper creates an empty mapper.
func NewToolCallIndexMapper() *ToolCallIndexMapper {
	return &ToolCallIndexMapper{assigned: make(map[int]int)}
}

// Assign returns the dense tool-call ordinal for the upstream content block
// at blockIndex, allocating the next ordinal on first sight. Repeated calls
// with the same blockIndex return the same ordinal, so it is safe to call
// from both the block-start and block-delta handlers.
func (m *ToolCallIndexMapper) Assign(blockIndex int) int {
	if m == nil {
		return blockIndex
	}
	if m.assigned == nil {
		m.assigned = make(map[int]int)
	}
	if ordinal, ok := m.assigned[blockIndex]; ok {
		return ordinal
	}
	ordinal := m.next
	m.assigned[blockIndex] = ordinal
	m.next++
	return ordinal
}

// Lookup returns the dense tool-call ordinal previously assigned to the
// content block at blockIndex. The second result reports whether the block
// was ever assigned.
func (m *ToolCallIndexMapper) Lookup(blockIndex int) (int, bool) {
	if m == nil {
		return blockIndex, false
	}
	ordinal, ok := m.assigned[blockIndex]
	return ordinal, ok
}
