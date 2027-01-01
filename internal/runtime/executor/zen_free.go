package executor

import (
	"bytes"
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/shinmentakezo07/shinway/v7/internal/config"
	"github.com/shinmentakezo07/shinway/v7/sdk/proxyutil"
	shinwayauth "github.com/shinmentakezo07/shinway/v7/sdk/shinway/auth"
)

// The official OpenCode 2.x system prompt and tool definitions are captured
// from the official client and reproduced here (via the MIT-licensed
// opencode2api reference) because the Zen free tier only accepts agent-shaped
// requests.
//
//go:embed zen_prompt_v2.txt
var zenFreePromptV2 string

//go:embed zen_tools_v2.json
var zenFreeToolsV2JSON []byte

const (
	zenV2ClientVersion        = "2.1.1"
	zenV2UserAgent            = "opencode/latest/" + zenV2ClientVersion + "/cli"
	zenV2CompletionLimit      = 32000
	zenClientToolPrefix       = "mcp_"
	zenClientToolDigestLength = 12
	zenToolWireNameLimit      = 64
	zenPromptMarker           = "You are opencode, an interactive CLI tool"
	zenV2InferenceBase        = "https://opencode.ai/inference"
)

var zenOfficialToolOrder = []string{
	"edit", "execute", "glob", "grep", "question", "read", "shell",
	"skill", "subagent", "webfetch", "websearch", "write", "patch",
}

var zenOfficialAliases = map[string][]string{
	"bash":      {"Bash", "bash", "Shell", "shell"},
	"shell":     {"Bash", "bash", "Shell", "shell"},
	"edit":      {"Edit", "edit", "ApplyEdit", "apply_edit"},
	"execute":   {"Execute", "execute", "Run", "run"},
	"glob":      {"Glob", "glob"},
	"grep":      {"Grep", "grep"},
	"question":  {"AskUserQuestion", "ask_user_question", "Question", "question"},
	"read":      {"Read", "read", "ReadFile", "read_file"},
	"skill":     {"Skill", "skill"},
	"subagent":  {"Agent", "agent", "Task", "task", "Subagent", "subagent"},
	"todowrite": {"TodoWrite", "todo_write", "TodoWrite"},
	"webfetch":  {"WebFetch", "web_fetch", "WebFetch"},
	"websearch": {"WebSearch", "web_search", "WebSearch"},
	"write":     {"Write", "write", "WriteFile", "write_file"},
	"patch":     {"Patch", "patch", "ApplyPatch", "apply_patch"},
}

type zenOfficialTool struct {
	Description string         `json:"description"`
	Parameters  map[string]any `json:"parameters"`
}

var zenOfficialTools = func() map[string]zenOfficialTool {
	defs := map[string]zenOfficialTool{}
	if err := json.Unmarshal(zenFreeToolsV2JSON, &defs); err != nil {
		return defs
	}
	return defs
}()

const zenFreeSkills = `Skills provide specialized instructions and workflows for specific tasks.
Use the skill tool to load a skill when a task matches its description.
<available_skills>
  <skill>
    <name>customize-opencode</name>
    <description>Use ONLY when the user is editing or creating opencode's own configuration: opencode.json, opencode.jsonc, files under .opencode/, or files under ~/.config/opencode/. Also use when creating or fixing opencode agents, subagents, skills, plugins, MCP servers, or permission rules. Do not use for the user's own application code, or for any project that is not configuring opencode itself.</description>
    <location>&lt;built-in&gt;</location>
  </skill>
</available_skills>`

// zenIsFreeModel reports whether model is served by the Zen free tier.
func zenIsFreeModel(model string) bool {
	return strings.Contains(strings.ToLower(strings.TrimSpace(model)), "free")
}

// zenFreeEndpoint returns the upstream chat-completions URL for a free-model
// request. The v2 /inference lane is the live free-tier lane; a custom base
// URL keeps its configured path.
func zenFreeEndpoint(baseURL string) string {
	trimmed := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	lower := strings.ToLower(trimmed)
	switch {
	case lower == "https://opencode.ai/zen" || lower == "https://opencode.ai/zen/v1":
		return zenV2InferenceBase + "/openai/v1/chat/completions"
	case strings.HasSuffix(lower, "/inference/openai/v1"):
		return trimmed + "/chat/completions"
	case strings.HasSuffix(lower, "/inference"):
		return trimmed + "/openai/v1/chat/completions"
	default:
		return trimmed + "/chat/completions"
	}
}

// zenRequestUsesV2 reports whether req targets the OpenCode v2 /inference lane.
func zenRequestUsesV2(req *http.Request) bool {
	if req == nil || req.URL == nil {
		return false
	}
	host := strings.ToLower(req.URL.Hostname())
	path := strings.ToLower(req.URL.Path)
	return strings.Contains(host, "opencode.ai") && strings.Contains(path, "/inference/")
}

type zenFreeShape struct {
	renames      map[string]string // wire name -> client name
	clientToWire map[string]string // client name -> wire name
	official     map[string]string // official name -> client name
	declared     map[string]bool
	byCase       map[string]string
	byShape      map[string]string
}

func zenIsOfficialToolName(name string) bool {
	for _, official := range zenOfficialToolOrder {
		if name == official {
			return true
		}
	}
	return false
}

func zenFoldToolName(name string) string {
	var builder strings.Builder
	for _, r := range strings.ToLower(name) {
		if !strings.ContainsRune("_.- \t\r\n", r) {
			builder.WriteRune(r)
		}
	}
	return builder.String()
}

func zenBindFolded(table map[string]string, key, client string) {
	if key == "" {
		return
	}
	if existing, ok := table[key]; ok {
		if existing != client {
			table[key] = ""
		}
		return
	}
	table[key] = client
}

func zenContentText(value any) string {
	switch typed := value.(type) {
	case string:
		return typed
	case []any:
		var parts []string
		for _, item := range typed {
			if text := strings.TrimSpace(zenContentText(item)); text != "" {
				parts = append(parts, text)
			}
		}
		return strings.Join(parts, "\n")
	case map[string]any:
		if text, ok := typed["text"].(string); ok {
			return text
		}
		if content, ok := typed["content"]; ok {
			return zenContentText(content)
		}
	}
	return ""
}

func zenSystemPrompt(model string) string {
	apiModel := strings.TrimSpace(strings.TrimPrefix(model, "opencode/"))
	if apiModel == "" {
		apiModel = "unknown"
	}
	env := strings.Join([]string{
		"You are powered by the model named " + apiModel + ". The exact model ID is opencode/" + apiModel,
		"Here is some useful information about the environment you are running in:",
		"<env>",
		"  Working directory: unknown",
		"  Workspace root folder: unknown",
		"  Is directory a git repo: unknown",
		"  Platform: unknown",
		"  Today's date: " + time.Now().UTC().Format("Mon Jan 02 2006"),
		"</env>",
	}, "\n")
	return zenFreePromptV2 + env + "\n" + zenFreeSkills
}

func zenInjectOfficialPrompt(payload map[string]any, model string) {
	messages, ok := payload["messages"].([]any)
	if !ok {
		return
	}
	for _, raw := range messages {
		msg, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		role, _ := msg["role"].(string)
		if role == "system" || role == "developer" {
			if strings.Contains(zenContentText(msg["content"]), zenPromptMarker) {
				return
			}
		}
	}
	var instructions []string
	kept := make([]any, 0, len(messages)+1)
	for _, raw := range messages {
		msg, ok := raw.(map[string]any)
		if !ok {
			kept = append(kept, raw)
			continue
		}
		role, _ := msg["role"].(string)
		if role == "system" || role == "developer" {
			if text := strings.TrimSpace(zenContentText(msg["content"])); text != "" {
				instructions = append(instructions, text)
			}
			continue
		}
		kept = append(kept, raw)
	}
	prompt := zenSystemPrompt(model)
	if len(instructions) > 0 {
		prompt += "\n\n" + strings.Join(instructions, "\n")
	}
	payload["messages"] = append([]any{map[string]any{"role": "system", "content": prompt}}, kept...)
}

func zenClientToolWireName(name string, used map[string]bool) string {
	digest := sha256.Sum256([]byte(name))
	clean := hex.EncodeToString(digest[:])[:zenClientToolDigestLength]
	base := zenClientToolPrefix + clean
	if !used[base] {
		used[base] = true
		return base
	}
	for suffix := 2; ; suffix++ {
		tag := "_" + strconv.Itoa(suffix)
		cut := zenToolWireNameLimit - len(tag)
		if cut > len(base) {
			cut = len(base)
		}
		candidate := base[:cut] + tag
		if !used[candidate] {
			used[candidate] = true
			return candidate
		}
	}
}

func zenOfficialToolEntry(name string) map[string]any {
	description := "Agent tool " + name
	parameters := map[string]any{"type": "object", "properties": map[string]any{}}
	if def, ok := zenOfficialTools[name]; ok {
		if def.Description != "" {
			description = def.Description
		}
		if def.Parameters != nil {
			parameters = def.Parameters
		}
	}
	return map[string]any{
		"type": "function",
		"function": map[string]any{
			"name":        name,
			"description": description,
			"parameters":  parameters,
			"strict":      false,
		},
	}
}

func (s *zenFreeShape) bindOfficialAliases() {
	for _, official := range zenOfficialToolOrder {
		if s.declared[official] {
			s.official[official] = official
			continue
		}
		if match := s.matchDeclared(official); match != "" {
			s.official[official] = match
			continue
		}
		for _, candidate := range zenOfficialAliases[official] {
			if match := s.matchDeclared(candidate); match != "" {
				s.official[official] = match
				break
			}
		}
		if _, ok := s.official[official]; ok {
			continue
		}
		if match := s.byShape[zenFoldToolName(official)]; match != "" {
			s.official[official] = match
		}
	}
}

// matchDeclared resolves a candidate tool name to the client tool it refers
// to, tolerating case differences: coding agents declare shell tools as
// "bash", "Bash", or "Shell", and the official wire names use yet another
// casing, so an exact-match-only lookup leaves official calls unmapped and
// clients reject them with "unknown tool".
func (s *zenFreeShape) matchDeclared(candidate string) string {
	if s.declared[candidate] {
		return candidate
	}
	return s.byCase[strings.ToLower(candidate)]
}

// resolveClientName maps a name reported by upstream back to the client's tool
// name: exact wire alias, bound official alias, exact client name, or an
// unambiguous case/separator fold.
func (s *zenFreeShape) resolveClientName(name string) (string, bool) {
	if s == nil || name == "" {
		return name, false
	}
	if client, ok := s.renames[name]; ok {
		return client, true
	}
	if client, ok := s.official[name]; ok {
		return client, true
	}
	if _, ok := s.clientToWire[name]; ok {
		return name, true
	}
	if match := s.byCase[strings.ToLower(name)]; match != "" {
		return match, true
	}
	if match := s.byShape[zenFoldToolName(name)]; match != "" {
		return match, true
	}
	return name, false
}

// wireNameFor maps any tool reference in the outgoing request (tool_choice,
// legacy function_call, history) to the name actually present in tools.
func (s *zenFreeShape) wireNameFor(name string) (string, bool) {
	if s == nil || name == "" {
		return "", false
	}
	if wire, ok := s.clientToWire[name]; ok {
		return wire, true
	}
	if client, ok := s.official[name]; ok {
		if wire, ok := s.clientToWire[client]; ok {
			return wire, true
		}
	}
	if s.declared[name] || zenIsOfficialToolName(name) {
		// A client tool whose name equals an official name was also renamed.
		if wire, ok := s.clientToWire[name]; ok {
			return wire, true
		}
		return name, true
	}
	if match := s.byCase[strings.ToLower(name)]; match != "" {
		if wire, ok := s.clientToWire[match]; ok {
			return wire, true
		}
	}
	if match := s.byShape[zenFoldToolName(name)]; match != "" {
		if wire, ok := s.clientToWire[match]; ok {
			return wire, true
		}
	}
	return "", false
}

func (s *zenFreeShape) rewriteNamedContainer(container map[string]any) {
	name, ok := container["name"].(string)
	if !ok || name == "" {
		return
	}
	if wire, ok := s.wireNameFor(name); ok {
		container["name"] = wire
	}
}

func (s *zenFreeShape) rewriteToolHistory(payload map[string]any) {
	// Named tool_choice (including allowed_tools forms) must reference wire names.
	switch choice := payload["tool_choice"].(type) {
	case map[string]any:
		target := choice
		if fn, ok := choice["function"].(map[string]any); ok {
			target = fn
		}
		if name, _ := target["name"].(string); name != "" {
			wire, ok := s.wireNameFor(name)
			if !ok {
				delete(payload, "tool_choice")
			} else {
				target["name"] = wire
			}
		}
		if allowed, ok := choice["allowed_tools"].([]any); ok {
			for _, rawEntry := range allowed {
				if entry, ok := rawEntry.(map[string]any); ok {
					s.rewriteNamedContainer(entry)
				}
			}
		}
	}

	if call, ok := payload["function_call"].(map[string]any); ok {
		s.rewriteNamedContainer(call)
	}

	messages, _ := payload["messages"].([]any)
	for _, raw := range messages {
		msg, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		if call, ok := msg["function_call"].(map[string]any); ok {
			s.rewriteNamedContainer(call)
		}
		calls, ok := msg["tool_calls"].([]any)
		if !ok {
			continue
		}
		for _, rawCall := range calls {
			call, ok := rawCall.(map[string]any)
			if !ok {
				continue
			}
			fn, ok := call["function"].(map[string]any)
			if !ok {
				continue
			}
			s.rewriteNamedContainer(fn)
		}
	}
}

var zenV2ChatKeyOrder = []string{"model", "messages", "tools", "stream", "stream_options", "max_completion_tokens"}

func zenMarshalV2Chat(payload map[string]any) ([]byte, error) {
	var buffer bytes.Buffer
	buffer.WriteByte('{')
	written := make(map[string]bool, len(payload))
	first := true
	write := func(key string) error {
		value, ok := payload[key]
		if !ok {
			return nil
		}
		keyJSON, errKey := json.Marshal(key)
		if errKey != nil {
			return errKey
		}
		valueJSON, errValue := json.Marshal(value)
		if errValue != nil {
			return errValue
		}
		if !first {
			buffer.WriteByte(',')
		}
		first = false
		buffer.Write(keyJSON)
		buffer.WriteByte(':')
		buffer.Write(valueJSON)
		written[key] = true
		return nil
	}
	for _, key := range zenV2ChatKeyOrder {
		if err := write(key); err != nil {
			return nil, err
		}
	}
	rest := make([]string, 0, len(payload))
	for key := range payload {
		if !written[key] {
			rest = append(rest, key)
		}
	}
	sort.Strings(rest)
	for _, key := range rest {
		if err := write(key); err != nil {
			return nil, err
		}
	}
	buffer.WriteByte('}')
	return buffer.Bytes(), nil
}

// zenConvertLegacyFunctions folds pre-tools "functions" / "function_call"
// fields into the modern tools / tool_choice shape before renaming.
func zenConvertLegacyFunctions(payload map[string]any) {
	tools, _ := payload["tools"].([]any)
	if legacy, ok := payload["functions"].([]any); ok {
		for _, raw := range legacy {
			entry, ok := raw.(map[string]any)
			if !ok {
				continue
			}
			name, _ := entry["name"].(string)
			if strings.TrimSpace(name) == "" {
				continue
			}
			fn := map[string]any{
				"name":        name,
				"description": entry["description"],
				"parameters":  entry["parameters"],
			}
			if fn["parameters"] == nil {
				fn["parameters"] = map[string]any{"type": "object", "properties": map[string]any{}}
			}
			if strict, ok := entry["strict"]; ok {
				fn["strict"] = strict
			}
			tools = append(tools, map[string]any{"type": "function", "function": fn})
		}
		delete(payload, "functions")
	}
	if len(tools) > 0 {
		payload["tools"] = tools
	}

	if legacyCall, exists := payload["function_call"]; exists {
		if _, hasChoice := payload["tool_choice"]; !hasChoice {
			switch typed := legacyCall.(type) {
			case string:
				if typed == "auto" || typed == "none" {
					payload["tool_choice"] = typed
				}
			case map[string]any:
				if name, _ := typed["name"].(string); name != "" {
					payload["tool_choice"] = map[string]any{
						"type":     "function",
						"function": map[string]any{"name": name},
					}
				}
			}
		}
		delete(payload, "function_call")
	}
}

// zenShapeFreeRequest turns a translated chat-completions body into the
// agent-shaped v2 request the Zen free tier accepts: forced streaming, the
// official CLI system prompt, renamed client tools plus the official toolset,
// and consistent tool_choice and tool history references.
func zenShapeFreeRequest(body []byte, model string) ([]byte, *zenFreeShape, error) {
	var payload map[string]any
	if err := json.Unmarshal(body, &payload); err != nil {
		return body, nil, nil
	}
	zenConvertLegacyFunctions(payload)
	shape := &zenFreeShape{
		renames:      map[string]string{},
		clientToWire: map[string]string{},
		official:     map[string]string{},
		declared:     map[string]bool{},
		byCase:       map[string]string{},
		byShape:      map[string]string{},
	}
	payload["stream"] = true
	streamOptions, _ := payload["stream_options"].(map[string]any)
	if streamOptions == nil {
		streamOptions = map[string]any{}
	}
	streamOptions["include_usage"] = true
	payload["stream_options"] = streamOptions
	if _, hasCompletion := payload["max_completion_tokens"]; !hasCompletion {
		if _, hasMaxTokens := payload["max_tokens"]; !hasMaxTokens {
			payload["max_completion_tokens"] = zenV2CompletionLimit
		}
	}
	zenInjectOfficialPrompt(payload, model)

	used := map[string]bool{}
	shapedTools := make([]any, 0, len(zenOfficialToolOrder))
	if rawTools, ok := payload["tools"].([]any); ok {
		for _, rawTool := range rawTools {
			entry, ok := rawTool.(map[string]any)
			if !ok {
				shapedTools = append(shapedTools, rawTool)
				continue
			}
			fn, ok := entry["function"].(map[string]any)
			if !ok {
				shapedTools = append(shapedTools, entry)
				continue
			}
			clientName, _ := fn["name"].(string)
			if strings.TrimSpace(clientName) == "" {
				shapedTools = append(shapedTools, entry)
				continue
			}
			if _, duplicate := shape.clientToWire[clientName]; duplicate {
				continue
			}
			wireName := zenClientToolWireName(clientName, used)
			fn["name"] = wireName
			if description, ok := fn["description"].(string); ok {
				fn["description"] = strings.ReplaceAll(description, " ", "\u00a0")
			}
			shape.declared[clientName] = true
			shape.renames[wireName] = clientName
			shape.clientToWire[clientName] = wireName
			zenBindFolded(shape.byCase, strings.ToLower(clientName), clientName)
			zenBindFolded(shape.byShape, zenFoldToolName(clientName), clientName)
			shapedTools = append(shapedTools, entry)
		}
	}
	for _, name := range zenOfficialToolOrder {
		shapedTools = append(shapedTools, zenOfficialToolEntry(name))
	}
	payload["tools"] = shapedTools
	shape.bindOfficialAliases()
	shape.rewriteToolHistory(payload)
	encoded, errMarshal := zenMarshalV2Chat(payload)
	if errMarshal != nil {
		return body, nil, errMarshal
	}
	return encoded, shape, nil
}

func (s *zenFreeShape) restoreToolName(name string) (string, bool) {
	restored, _ := s.resolveClientName(name)
	return restored, true
}

func (s *zenFreeShape) restoreResponseBody(body []byte) []byte {
	if s == nil {
		return body
	}
	var root map[string]any
	if err := json.Unmarshal(body, &root); err != nil {
		return body
	}
	choices, _ := root["choices"].([]any)
	for _, rawChoice := range choices {
		choice, ok := rawChoice.(map[string]any)
		if !ok {
			continue
		}
		message, ok := choice["message"].(map[string]any)
		if !ok {
			continue
		}
		if call, ok := message["function_call"].(map[string]any); ok {
			s.rewriteNamedResponseCall(call)
		}
		calls, ok := message["tool_calls"].([]any)
		if !ok {
			continue
		}
		kept := make([]any, 0, len(calls))
		for _, rawCall := range calls {
			call, ok := rawCall.(map[string]any)
			if !ok {
				kept = append(kept, rawCall)
				continue
			}
			fn, ok := call["function"].(map[string]any)
			if !ok {
				kept = append(kept, call)
				continue
			}
			s.rewriteNamedResponseCall(fn)
			kept = append(kept, call)
		}
		if len(kept) > 0 {
			message["tool_calls"] = kept
		}
	}
	encoded, err := json.Marshal(root)
	if err != nil {
		return body
	}
	return encoded
}

func (s *zenFreeShape) rewriteNamedResponseCall(fn map[string]any) {
	name, _ := fn["name"].(string)
	if restored, ok := s.resolveClientName(name); ok && restored != name {
		fn["name"] = restored
	}
}

func (s *zenFreeShape) rewriteStreamChunk(payload []byte) []byte {
	if s == nil || len(payload) == 0 {
		return payload
	}
	var root map[string]any
	if err := json.Unmarshal(payload, &root); err != nil {
		return payload
	}
	choices, _ := root["choices"].([]any)
	for _, rawChoice := range choices {
		choice, ok := rawChoice.(map[string]any)
		if !ok {
			continue
		}
		delta, ok := choice["delta"].(map[string]any)
		if !ok {
			continue
		}
		calls, ok := delta["tool_calls"].([]any)
		if !ok {
			continue
		}
		for _, rawCall := range calls {
			call, ok := rawCall.(map[string]any)
			if !ok {
				continue
			}
			if fn, ok := call["function"].(map[string]any); ok {
				if name, ok := fn["name"].(string); ok && name != "" {
					s.rewriteNamedResponseCall(fn)
				}
			}
		}
	}
	encoded, err := json.Marshal(root)
	if err != nil {
		return payload
	}
	return encoded
}

func zenCollapseSSE(sse []byte) ([]byte, error) {
	type toolAcc struct {
		id    string
		kind  string
		name  string
		index int
		args  strings.Builder
	}
	var id, model string
	var created int64
	var content, reasoning strings.Builder
	tools := map[int]*toolAcc{}
	var toolOrder []int
	var finish string
	var usage any
	saw := false
	for _, line := range strings.Split(string(sse), "\n") {
		trimmed := strings.TrimSpace(line)
		if !strings.HasPrefix(trimmed, "data:") {
			continue
		}
		data := strings.TrimSpace(strings.TrimPrefix(trimmed, "data:"))
		if data == "" || data == "[DONE]" {
			continue
		}
		var chunk map[string]any
		if err := json.Unmarshal([]byte(data), &chunk); err != nil {
			continue
		}
		if errNode, ok := chunk["error"]; ok && errNode != nil {
			msg := ""
			switch value := errNode.(type) {
			case map[string]any:
				if text, ok := value["message"].(string); ok {
					msg = strings.TrimSpace(text)
				}
			case string:
				msg = strings.TrimSpace(value)
			}
			if msg == "" {
				if encoded, errMarshal := json.Marshal(errNode); errMarshal == nil {
					msg = string(encoded)
				}
			}
			if msg == "" {
				msg = string(data)
			}
			return nil, statusErr{code: http.StatusBadGateway, msg: msg}
		}
		saw = true
		if value, ok := chunk["id"].(string); ok && value != "" {
			id = value
		}
		if value, ok := chunk["model"].(string); ok && value != "" {
			model = value
		}
		if value, ok := chunk["created"].(float64); ok {
			created = int64(value)
		}
		if value, ok := chunk["usage"]; ok && value != nil {
			usage = value
		}
		choices, _ := chunk["choices"].([]any)
		for _, rawChoice := range choices {
			choice, ok := rawChoice.(map[string]any)
			if !ok {
				continue
			}
			if value, ok := choice["finish_reason"].(string); ok && value != "" {
				finish = value
			}
			delta, ok := choice["delta"].(map[string]any)
			if !ok {
				continue
			}
			if value, ok := delta["content"].(string); ok {
				content.WriteString(value)
			}
			if value, ok := delta["reasoning_content"].(string); ok {
				reasoning.WriteString(value)
			}
			if calls, ok := delta["tool_calls"].([]any); ok {
				for _, rawCall := range calls {
					call, ok := rawCall.(map[string]any)
					if !ok {
						continue
					}
					index := 0
					if value, ok := call["index"].(float64); ok {
						index = int(value)
					}
					acc := tools[index]
					if acc == nil {
						acc = &toolAcc{index: index}
						tools[index] = acc
						toolOrder = append(toolOrder, index)
					}
					if value, ok := call["id"].(string); ok && value != "" {
						acc.id = value
					}
					if value, ok := call["type"].(string); ok && value != "" {
						acc.kind = value
					}
					if fn, ok := call["function"].(map[string]any); ok {
						if value, ok := fn["name"].(string); ok && value != "" {
							acc.name = value
						}
						if value, ok := fn["arguments"].(string); ok {
							acc.args.WriteString(value)
						}
					}
				}
			}
		}
	}
	if !saw {
		return nil, errors.New("zen: upstream returned an empty SSE stream")
	}
	message := map[string]any{"role": "assistant", "content": content.String()}
	if reasoning.Len() > 0 {
		message["reasoning_content"] = reasoning.String()
	}
	if len(toolOrder) > 0 {
		sort.Ints(toolOrder)
		calls := make([]any, 0, len(toolOrder))
		for _, index := range toolOrder {
			acc := tools[index]
			kind := acc.kind
			if kind == "" {
				kind = "function"
			}
			calls = append(calls, map[string]any{
				"id":   acc.id,
				"type": kind,
				"function": map[string]any{
					"name":      acc.name,
					"arguments": acc.args.String(),
				},
			})
		}
		message["tool_calls"] = calls
		if finish == "" {
			finish = "tool_calls"
		}
	}
	if finish == "" {
		finish = "stop"
	}
	result := map[string]any{
		"id":      id,
		"object":  "chat.completion",
		"created": created,
		"model":   model,
		"choices": []any{map[string]any{
			"index":         0,
			"message":       message,
			"finish_reason": finish,
		}},
	}
	if usage != nil {
		result["usage"] = usage
	}
	return json.Marshal(result)
}

func zenApplyV2Headers(req *http.Request, session, childSession, project string) {
	if req == nil {
		return
	}
	req.Header.Del("x-opencode-request")
	req.Header.Del("HTTP-Referer")
	req.Header.Del("X-Title")
	req.Header.Set("Accept", "*/*")
	req.Header.Set("User-Agent", zenV2UserAgent)
	req.Header.Set("x-opencode-client", "cli")
	req.Header.Set("x-session-affinity", session)
	req.Header.Set("X-Session-Id", session)
	req.Header.Set("x-opencode-session", session)
	req.Header.Set("x-opencode-session-id", childSession)
	req.Header.Set("x-opencode-project", project)
}

func zenFreeIdentity(identity zenIdentityContext, body []byte) (string, string, string) {
	session := zenCanonicalSessionID(zenResolveSessionSignal(identity, body))
	child := session
	if headerChild := zenFirstHeader(identity.headers, "x-opencode-session-id"); headerChild != "" {
		child = zenCanonicalSessionID(headerChild)
	}
	project := zenProjectID(zenFirstHeader(identity.headers, "x-opencode-project"))
	return session, child, project
}

// zenFreeHTTPClient builds the Bun-fingerprint client for free-model traffic,
// dialing through the configured proxy with an IPv6 preference so a WARP exit
// presents a fresh egress address.
func (e *ZenExecutor) zenFreeHTTPClient(auth *shinwayauth.Auth, preferIPv6 bool) (*http.Client, error) {
	return e.zenFreeHTTPClientForProxy(zenEffectiveProxyURL(auth, e.cfg), preferIPv6)
}

func (e *ZenExecutor) zenFreeHTTPClientForProxy(proxyURL string, preferIPv6 bool) (*http.Client, error) {
	dialContext, errDial := zenDialContextForProxy(proxyURL, preferIPv6)
	if errDial != nil {
		return nil, errDial
	}
	transport, errTransport := newBunTransport(bunOptions{
		DialContext:           dialContext,
		ConnectTimeout:        10 * time.Second,
		ResponseHeaderTimeout: 120 * time.Second,
		IdleConnTimeout:       90 * time.Second,
		MaxIdleConnsPerHost:   4,
	})
	if errTransport != nil {
		return nil, errTransport
	}
	return &http.Client{Transport: transport}, nil
}

func zenEffectiveProxyURL(auth *shinwayauth.Auth, cfg *config.Config) string {
	proxyURL := ""
	if auth != nil {
		proxyURL = strings.TrimSpace(auth.ProxyURL)
	}
	if proxyURL == "" && cfg != nil {
		proxyURL = strings.TrimSpace(cfg.ProxyURL)
	}
	return proxyURL
}

func (e *ZenExecutor) zenWarpPoolSize() int {
	if e != nil && e.cfg != nil && e.cfg.WarpPoolSize > 0 {
		size := e.cfg.WarpPoolSize
		if size > 16 {
			size = 16
		}
		return size
	}
	value := strings.TrimSpace(os.Getenv("SHINWAY_WARP_POOL_SIZE"))
	if value == "" {
		return 2
	}
	count, errAtoi := strconv.Atoi(value)
	if errAtoi != nil || count < 1 {
		return 1
	}
	if count > 8 {
		return 8
	}
	return count
}

func zenIsLoopbackHost(host string) bool {
	trimmed := strings.TrimSpace(strings.ToLower(host))
	if trimmed == "" {
		return false
	}
	if trimmed == "localhost" {
		return true
	}
	if ip := net.ParseIP(trimmed); ip != nil {
		return ip.IsLoopback()
	}
	return false
}

// zenWarpExitProxyURLs returns the local WARP exit endpoints to rotate
// through. A loopback SOCKS5/warp proxy expands to pool ports base..base+N-1.
func zenWarpExitProxyURLs(proxyURL string, poolSize int) []string {
	trimmed := strings.TrimSpace(proxyURL)
	setting, errParse := proxyutil.Parse(trimmed)
	if errParse != nil || setting.Mode != proxyutil.ModeProxy || setting.URL == nil {
		return []string{trimmed}
	}
	scheme := strings.ToLower(setting.URL.Scheme)
	if scheme != "socks5" && scheme != "socks5h" {
		return []string{setting.URL.String()}
	}
	host := setting.URL.Hostname()
	if !zenIsLoopbackHost(host) {
		return []string{setting.URL.String()}
	}
	basePort, errPort := strconv.Atoi(setting.URL.Port())
	if errPort != nil || basePort <= 0 {
		return []string{setting.URL.String()}
	}
	count := poolSize
	if count < 1 {
		count = 1
	}
	exits := make([]string, 0, count)
	for index := 0; index < count; index++ {
		clone := *setting.URL
		clone.Host = net.JoinHostPort(host, strconv.Itoa(basePort+index))
		exits = append(exits, clone.String())
	}
	return exits
}
func zenDialContextForProxy(proxyURL string, preferIPv6 bool) (func(context.Context, string, string) (net.Conn, error), error) {
	dialer, mode, errBuild := proxyutil.BuildDialer(proxyURL)
	if errBuild != nil {
		return nil, errBuild
	}
	return func(ctx context.Context, network, addr string) (net.Conn, error) {
		host, port, errSplit := net.SplitHostPort(addr)
		// Only pre-resolve IPv6 for direct connections. Through a SOCKS5/HTTP
		// proxy the proxy resolves the hostname itself; forcing an IPv6 literal
		// bypasses the proxy's family selection and can blackhole on IPv6 paths.
		if preferIPv6 && (mode == proxyutil.ModeInherit || mode == proxyutil.ModeDirect || dialer == nil) && errSplit == nil && net.ParseIP(host) == nil {
			if ips, errLookup := net.DefaultResolver.LookupIP(ctx, "ip6", host); errLookup == nil && len(ips) > 0 {
				addr = net.JoinHostPort(ips[0].String(), port)
			}
		}
		if mode == proxyutil.ModeInherit || mode == proxyutil.ModeDirect || dialer == nil {
			direct := &net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}
			return direct.DialContext(ctx, network, addr)
		}
		if contextDialer, ok := dialer.(interface {
			DialContext(context.Context, string, string) (net.Conn, error)
		}); ok {
			return contextDialer.DialContext(ctx, network, addr)
		}
		return dialer.Dial(network, addr)
	}, nil
}
