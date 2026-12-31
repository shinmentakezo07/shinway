# [Bug] Streaming tool_calls use Claude content-block indexes instead of dense OpenAI tool-call indexes — opencode / AI-SDK clients skip tool calls before execution

## Summary

When an OpenAI chat-completions client (opencode, and other AI-SDK-based coding agents) is pointed at shinway's `/v1` and the request is served by a Claude upstream, tool calls emitted by the model are **skipped before execution** by the client. The root cause is in the Claude→OpenAI streaming response translation: shinway passes Anthropic **content-block indexes** straight through as OpenAI `delta.tool_calls[].index`, which violates OpenAI streaming semantics (dense, 0-based *tool-call ordinals*) and is inconsistent with shinway's own non-streaming path.

## Environment

- shinway v7, OpenAI-compatible endpoint `/v1` (`chat/completions`)
- Upstream: Claude (OAuth executor), i.e. translation pair `OpenAI → Claude` / `Claude → OpenAI`
- Client: opencode (or any Vercel-AI-SDK-based agent) configured with shinway as an OpenAI-compatible provider

## Reproduction

1. Configure opencode with a custom OpenAI-compatible provider whose baseURL is `http://<shinway>:8317/v1` and a Claude-backed model.
2. Ask the agent to read a file (any prompt that triggers a `read`/`bash` tool call).
3. Claude's typical reply contains a text block first ("Let me check that file…"), then a `tool_use` block. In the Anthropic SSE these are content blocks **index 0 (text)** and **index 1 (tool_use)**.
4. shinway emits to the client:

```json
{"choices":[{"index":0,"delta":{"tool_calls":[{"index":1,"id":"toolu_...","type":"function","function":{"name":"read","arguments":""}}]}}]}
{"choices":[{"index":0,"delta":{"tool_calls":[{"index":1,"function":{"arguments":"{\"path\":...}"}}]}}]}
```

5. The client accumulates tool calls keyed by `index`. Because the index never starts at 0 (and has gaps once text/thinking blocks precede tool blocks), the reconstructed `tool_calls` array contains nulls/gaps or the fragment grouping is rejected, and opencode drops the tool call **before executing it** (tool part marked skipped / invalid arguments).

## Root cause

`internal/translator/claude/openai/chat-completions/claude_openai_response.go`:

- `content_block_start` (tool_use): `index := int(root.Get("index").Int())` — the **Anthropic content-block index** — is written to `choices.0.delta.tool_calls.0.index`.
- `content_block_delta` (`input_json_delta`) and the empty-argument fallback in `content_block_stop` do the same.
- The JSON payload is always written at array position `tool_calls.0` while the `index` field says something else, so the emitted stream contradicts itself.

Evidence that this is a bug and not a design choice:

- The **non-streaming** path in the same file (`ConvertClaudeResponseToOpenAINonStream`) renumbers tool calls into a dense sequence (`toolCallsCount`) before writing `choices.0.message.tool_calls.N` — so stream and non-stream disagree for the same upstream response.
- The reverse translator (`internal/translator/openai/claude/openai_claude_response.go`) already implements exactly the correct pattern: `ToolCallBlockIndexes map[int]int` + `NextContentBlockIndex` remap OpenAI tool-call indexes to dense Claude content-block indexes. The Claude→OpenAI direction is missing the same remap.
- `claude_openai_response_test.go` has **no streaming tool-call tests at all**, which is why this went unnoticed.

## Suggested fix

In `ConvertClaudeResponseToOpenAI` (streaming):

1. Keep a `ToolCallOrdinal map[int]int` + counter in `ConvertAnthropicResponseToOpenAIParams`.
2. On `content_block_start` (tool_use), assign the block a dense ordinal (0, 1, 2, … per message) and use it for `tool_calls.0.index`, in `input_json_delta`, and in the empty-args fallback at `content_block_stop`.
3. Add table-driven streaming tests covering: text-then-tool (index 0 text + index 1 tool → tool_calls index 0), multiple parallel tool calls, thinking-then-tool, empty-argument tool calls, and verify against the non-streaming output for the same input.

Note: `internal/translator/**` changes are blocked by `pr-path-guard.yml`, so a maintainer issue/approval is required — this issue is that request.

## Fix (implemented)

The fix is implemented in this working tree:

- New reusable helper module: `internal/translator/common/tool_call_index.go` — `ToolCallIndexMapper` assigns dense, zero-based tool-call ordinals to upstream content-block indexes (`Assign` is idempotent per block, `Lookup` for read-only use), with unit tests in `tool_call_index_test.go`.
- `internal/translator/claude/openai/chat-completions/claude_openai_response.go` now keeps a `ToolCallIndexes *common.ToolCallIndexMapper` in the streaming params and emits the dense ordinal in `content_block_start` (tool_use), every `input_json_delta`, and the empty-arguments fallback at `content_block_stop`.
- New streaming tests in `claude_openai_response_test.go` cover text-then-tool (index 0), thinking + parallel tool calls (ordinals 0 and 1), and empty-argument tool calls.

Verified with `go build ./...` and `go test` on `internal/translator/...`, `internal/api`, `sdk/...`, `internal/runtime/executor/...`, and the `test` E2E package — all green.

## Workarounds (for affected users, until the fix lands)

- Point opencode at shinway's **Anthropic-protocol** endpoint (`/v1/messages`) using an Anthropic-type custom provider: that path is passthrough for Claude upstreams and does not use the affected translator.
- Or route opencode to models served by OpenAI-compatible upstreams (e.g. the Zen executor), whose response translation is a passthrough.

## Impact

Every OpenAI-protocol client backed by a Claude upstream loses tool calls whenever Claude emits any non-tool content block before the tool_use block — which is the common case for coding agents ("Let me read that file…" → tool call). This breaks the primary use case of the gateway for agentic clients.
