package executor

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	freepiauth "github.com/shinmentakezo07/shinway/v7/internal/auth/freepi"
	"github.com/shinmentakezo07/shinway/v7/internal/config"
	"github.com/shinmentakezo07/shinway/v7/internal/runtime/executor/helps"
	"github.com/shinmentakezo07/shinway/v7/internal/thinking"
	shinwayauth "github.com/shinmentakezo07/shinway/v7/sdk/shinway/auth"
	shinwayexecutor "github.com/shinmentakezo07/shinway/v7/sdk/shinway/executor"
	"github.com/shinmentakezo07/shinway/v7/sdk/shinway/usage"
	log "github.com/sirupsen/logrus"
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

const (
	// FreePiProvider is the provider identifier for the Free Pi OAuth provider.
	FreePiProvider = "freepi"
	// FreePiAPIBaseURL is the OpenAI-compatible Free Pi gateway base URL.
	FreePiAPIBaseURL = "https://api.freepi.ai/v1"
)

var (
	freePiMarkerRE     = regexp.MustCompile(`\n*<!-- fpgw-t-[0-9a-f]{12} -->`)
	freePiOwnerRefusal = regexp.MustCompile(`(?i)belongs to (?:a|another) free[- ]?pi account`)
)

// FreePiExecutor is a stateless executor for the Free Pi OAuth provider.
//
// Free Pi exposes an OpenAI-compatible gateway ("/v1/chat/completions") but
// authenticates with an OAuth bearer token stored in Auth.Metadata, not with an
// API key in Auth.Attributes. All request/response translation is delegated to
// OpenAICompatExecutor; this type injects the provider base URL, the OAuth
// access token, the current x-client-version fingerprint, and a fresh
// conversation identity per upstream attempt.
type FreePiExecutor struct {
	compat     *OpenAICompatExecutor
	cfg        *config.Config
	baseURL    string
	apiBaseURL string
}

// NewFreePiExecutor creates a new Free Pi executor.
func NewFreePiExecutor(cfg *config.Config) *FreePiExecutor {
	return &FreePiExecutor{
		compat:     NewOpenAICompatExecutor(FreePiProvider, cfg),
		cfg:        cfg,
		baseURL:    freepiauth.FreePiBaseURL,
		apiBaseURL: FreePiAPIBaseURL,
	}
}

// Identifier returns the executor identifier.
func (e *FreePiExecutor) Identifier() string { return FreePiProvider }

// prepareAuth clones auth and populates the OpenAI-compat credential attributes
// (base_url, api_key) plus the upstream fingerprint headers for one turn.
// x-session-id and x-turn-id match the ones used for the turn's /ads/next
// request; x-freepi-ad-token carries the rendered ad's click_token. A fresh
// turn is minted per upstream attempt: upstream allows one in-flight request
// per session id, so a stable id would serialise turns on one account.
func (e *FreePiExecutor) prepareAuth(auth *shinwayauth.Auth, turn *freePiTurn) *shinwayauth.Auth {
	if auth == nil {
		return nil
	}
	if turn == nil {
		turn = newFreePiTurn()
	}
	cloned := auth.Clone()
	if cloned.Attributes == nil {
		cloned.Attributes = make(map[string]string)
	}
	cloned.Attributes["base_url"] = e.freePiAPIBaseURL()
	if token := freePiCreds(auth); token != "" {
		cloned.Attributes["api_key"] = token
	}
	cloned.Attributes["header:x-client-version"] = freepiauth.ClientVersion()
	cloned.Attributes["header:x-session-id"] = turn.sessionID
	cloned.Attributes["header:x-turn-id"] = turn.turnID
	applyFreePiClientHeaders(cloned.Attributes)
	if turn.adToken != "" {
		cloned.Attributes["header:x-freepi-ad-token"] = turn.adToken
	} else {
		delete(cloned.Attributes, "header:x-freepi-ad-token")
	}
	return cloned
}

// freePiCreds extracts the OAuth access token from auth.
func freePiCreds(a *shinwayauth.Auth) string {
	if a == nil {
		return ""
	}
	if a.Metadata != nil {
		if v, ok := a.Metadata["access_token"].(string); ok && strings.TrimSpace(v) != "" {
			return v
		}
	}
	if a.Attributes != nil {
		if v := a.Attributes["access_token"]; v != "" {
			return v
		}
		if v := a.Attributes["api_key"]; v != "" {
			return v
		}
	}
	return ""
}

// ensureVersion refreshes x-client-version from /client-version when stale.
func (e *FreePiExecutor) ensureVersion(ctx context.Context, auth *shinwayauth.Auth) {
	freepiauth.EnsureClientVersion(ctx, helps.NewProxyAwareHTTPClient(ctx, e.cfg, auth, 0))
}

func freePiAuthID(auth *shinwayauth.Auth) string {
	if auth == nil {
		return ""
	}
	return auth.ID
}

// freePiSessionID returns the deterministic CLI-style session id for an account.
// Requests mint a fresh random session id so concurrent requests on one
// credential do not collide on the upstream's one-in-flight-per-session rule;
// the deterministic id remains available for callers that require reuse.
func freePiSessionID(auth *shinwayauth.Auth) string {
	if auth == nil || auth.ID == "" {
		return uuid.NewString()
	}
	id := uuid.NewSHA1(uuid.NameSpaceURL, []byte("freepi-session:"+auth.ID))
	// Present as UUIDv4 like the CLI's randomUUID() sessions.
	id[6] = (id[6] & 0x0f) | 0x40
	id[8] = (id[8] & 0x3f) | 0x80
	return id.String()
}

func newFreePiTurnFor(auth *shinwayauth.Auth, freshSession bool) *freePiTurn {
	turn := newFreePiTurn()
	if !freshSession {
		turn.sessionID = freePiSessionID(auth)
	}
	return turn
}

// withFreshIdentity returns a copy of req prepared for one upstream attempt:
// the model id is normalized (stats_id forms like
// "deepseek/deepseek-v4.1-flash-1017" are silently rerouted by upstream to the
// account default, so they are mapped to the catalog id upstream serves), and
// the payload carries a brand-new fpgw-t marker in the system prompt. Any
// previous marker is replaced, never stacked.
func withFreshIdentity(req shinwayexecutor.Request, sourceFormat string) shinwayexecutor.Request {
	req.Model = freepiauth.NormalizeModelID(req.Model)
	if isFreePiOpenAISource(sourceFormat) {
		req.Payload = withFreePiCLIBodyDefaults(req.Payload)
	}
	note := "<!-- fpgw-t-" + strings.ReplaceAll(uuid.NewString(), "-", "")[:12] + " -->"
	req.Payload = injectFreePiMarker(req.Payload, sourceFormat, note)
	return req
}

func isFreePiOpenAISource(sourceFormat string) bool {
	switch strings.ToLower(strings.TrimSpace(sourceFormat)) {
	case "", "openai":
		return true
	default:
		return false
	}
}

// withFreePiCLIBodyDefaults mirrors the OpenAI-compatible body fields pi-ai
// always sets for free-pi-cli: store=false, include_usage on streams, and the
// max_completion_tokens field name (the CLI does not use max_tokens).
func withFreePiCLIBodyDefaults(payload []byte) []byte {
	if len(payload) == 0 {
		return payload
	}
	if out, errSet := sjson.SetBytes(payload, "store", false); errSet == nil {
		payload = out
	}
	if gjson.GetBytes(payload, "stream").Bool() {
		if out, errSet := sjson.SetBytes(payload, "stream_options.include_usage", true); errSet == nil {
			payload = out
		}
	}
	if maxTokens := gjson.GetBytes(payload, "max_tokens"); maxTokens.Exists() && !gjson.GetBytes(payload, "max_completion_tokens").Exists() {
		if out, errSet := sjson.SetRawBytes(payload, "max_completion_tokens", []byte(maxTokens.Raw)); errSet == nil {
			payload = out
		}
		if out, errDel := sjson.DeleteBytes(payload, "max_tokens"); errDel == nil {
			payload = out
		}
	}
	return payload
}

func injectFreePiMarker(payload []byte, sourceFormat, note string) []byte {
	if len(payload) == 0 {
		return payload
	}
	switch strings.ToLower(strings.TrimSpace(sourceFormat)) {
	case "claude", "anthropic":
		return injectFreePiMarkerAnthropic(payload, note)
	case "gemini":
		return injectFreePiMarkerGemini(payload, note)
	default:
		return injectFreePiMarkerOpenAI(payload, note)
	}
}

func swapFreePiMarkerText(text, note string) string {
	return freePiMarkerRE.ReplaceAllString(text, "") + "\n\n" + note
}

// jsonQuote encodes a JSON string without HTML escaping so the literal
// "<!-- fpgw-t-... -->" bytes reach upstream (the identity marker). Control
// characters must be escaped or the injected payload is invalid JSON.
func jsonQuote(s string) string {
	var b strings.Builder
	b.Grow(len(s) + 2)
	b.WriteByte('"')
	for _, r := range s {
		switch r {
		case '"':
			b.WriteString(`\"`)
		case '\\':
			b.WriteString(`\\`)
		case '\n':
			b.WriteString(`\n`)
		case '\r':
			b.WriteString(`\r`)
		case '\t':
			b.WriteString(`\t`)
		case '\b':
			b.WriteString(`\b`)
		case '\f':
			b.WriteString(`\f`)
		default:
			if r < 0x20 {
				fmt.Fprintf(&b, `\u%04x`, r)
			} else {
				b.WriteRune(r)
			}
		}
	}
	b.WriteByte('"')
	return b.String()
}

func freePiMarkerTextBlock(note string) string {
	return `{"type":"text","text":` + jsonQuote(note) + `}`
}

func injectFreePiMarkerAnthropic(payload []byte, note string) []byte {
	system := gjson.GetBytes(payload, "system")
	switch {
	case system.Type == gjson.String:
		out, err := sjson.SetRawBytes(payload, "system", []byte(jsonQuote(swapFreePiMarkerText(system.String(), note))))
		if err == nil {
			return out
		}
	case system.IsArray():
		raw := strings.TrimSpace(system.Raw)
		if raw == "[]" {
			raw = ""
		} else {
			raw = strings.TrimSuffix(raw, "]")
		}
		var updated string
		if raw == "" {
			updated = "[" + freePiMarkerTextBlock(note) + "]"
		} else {
			updated = raw + "," + freePiMarkerTextBlock(note) + "]"
		}
		out, err := sjson.SetRawBytes(payload, "system", []byte(updated))
		if err == nil {
			return out
		}
	default:
		out, err := sjson.SetRawBytes(payload, "system", []byte(jsonQuote(note)))
		if err == nil {
			return out
		}
	}
	return payload
}

// injectFreePiMarkerGemini handles Gemini-shaped payloads by appending the
// marker to systemInstruction.parts; unrecognised structures are left intact.
func injectFreePiMarkerGemini(payload []byte, note string) []byte {
	sys := gjson.GetBytes(payload, "systemInstruction")
	if sys.IsObject() {
		if text := sys.Get("parts.0.text"); text.Type == gjson.String {
			out, err := sjson.SetRawBytes(payload, "systemInstruction.parts.0.text", []byte(jsonQuote(swapFreePiMarkerText(text.String(), note))))
			if err == nil {
				return out
			}
			return payload
		}
		out, err := sjson.SetRawBytes(payload, "systemInstruction.parts", []byte("["+freePiMarkerTextBlock(note)+"]"))
		if err == nil {
			return out
		}
		return payload
	}
	if sys.IsArray() {
		if text := gjson.GetBytes(payload, "systemInstruction.0.parts.0.text"); text.Type == gjson.String {
			out, err := sjson.SetRawBytes(payload, "systemInstruction.0.parts.0.text", []byte(jsonQuote(swapFreePiMarkerText(text.String(), note))))
			if err == nil {
				return out
			}
			return payload
		}
		out, err := sjson.SetRawBytes(payload, "systemInstruction.0.parts", []byte("["+freePiMarkerTextBlock(note)+"]"))
		if err == nil {
			return out
		}
		return payload
	}
	out, err := sjson.SetRawBytes(payload, "systemInstruction", []byte(`{"parts":[`+freePiMarkerTextBlock(note)+`]}`))
	if err != nil {
		return payload
	}
	return out
}

func injectFreePiMarkerOpenAI(payload []byte, note string) []byte {
	messages := gjson.GetBytes(payload, "messages")
	if !messages.IsArray() {
		return payload
	}
	items := messages.Array()
	if len(items) == 0 {
		return payload
	}
	first := items[0]
	if first.Get("role").String() == "system" {
		content := first.Get("content")
		switch {
		case content.Type == gjson.String:
			out, err := sjson.SetRawBytes(payload, "messages.0.content", []byte(jsonQuote(swapFreePiMarkerText(content.String(), note))))
			if err == nil {
				return out
			}
		case content.IsArray():
			raw := strings.TrimSpace(content.Raw)
			if raw == "[]" {
				raw = ""
			} else {
				raw = strings.TrimSuffix(raw, "]")
			}
			var updated string
			if raw == "" {
				updated = "[" + freePiMarkerTextBlock(note) + "]"
			} else {
				updated = raw + "," + freePiMarkerTextBlock(note) + "]"
			}
			out, err := sjson.SetRawBytes(payload, "messages.0.content", []byte(updated))
			if err == nil {
				return out
			}
		default:
			out, err := sjson.SetRawBytes(payload, "messages.0.content", []byte(jsonQuote(note)))
			if err == nil {
				return out
			}
		}
		return payload
	}
	updated := `[{"role":"system","content":` + jsonQuote(note) + `},` + strings.TrimPrefix(strings.TrimSpace(messages.Raw), "[")
	out, err := sjson.SetRawBytes(payload, "messages", []byte(updated))
	if err != nil {
		return payload
	}
	return out
}

func isFreePiOwnerRefusal(err error) bool {
	return err != nil && freePiOwnerRefusal.MatchString(err.Error())
}

// isFreePiConcurrentSession reports whether upstream rejected the request
// because the account already holds its maximum number of open sessions
// (429 code "concurrent_session"; the error the CLI surfaces as
// "/close-other-session").
func isFreePiConcurrentSession(err error) bool {
	return err != nil && strings.Contains(err.Error(), "concurrent_session")
}

// isFreePiConcurrent reports the per-session-id "concurrent" error (one
// in-flight request per x-session-id). Every attempt already mints a fresh
// session id, so an immediate retry resolves it. The quoted form does not
// match "concurrent_session".
func isFreePiConcurrent(err error) bool {
	return err != nil && strings.Contains(err.Error(), `"concurrent"`)
}

// isFreePiOwnerRefusalBody reports whether a successful (HTTP 200) upstream
// response carries the owner refusal as assistant content. Long-context
// ("handoff") conversations are bound to the account that first served
// them; a replay from another account returns 200 with the refusal text
// instead of an error status, so the error-based detector never sees it.
func isFreePiOwnerRefusalBody(payload []byte) bool {
	return len(payload) > 0 && freePiOwnerRefusal.Match(payload)
}

// freePiRefusalPeekBudget caps how many payload bytes the stream peek
// accumulates before deciding the response is a real answer.
const freePiRefusalPeekBudget = 2048

// freePiMaxAttempts bounds automatic retries. Free Pi fails transiently with
// account-bound refusals (in 200 bodies), per-session concurrency errors and
// assorted 4xx/5xx statuses, so every error that is not a cancelled context is
// retried with a freshly minted identity and session id.
const freePiMaxAttempts = 3

// freePiRefusalRetries is how often a refusal is reminted on the same account
// before rotating to another one. The identity remint fixes conversations that
// only lost their marker; a conversation genuinely bound to another account
// must move to that account, so repeated same-account attempts are wasted.
const freePiRefusalRetries = 1

// freePiRefusalError tells auth selection to retry on another credential. The
// account is healthy — it simply does not own the conversation — so it must
// not be cooled down.
func freePiRefusalError(auth *shinwayauth.Auth) error {
	return shinwayexecutor.NewCredentialRetryError(fmt.Errorf("freepi: conversation belongs to another free-pi account (auth=%s)", freePiAuthID(auth)))
}

// freePiCanRetry reports whether another attempt is allowed: the context is
// still alive and the attempt budget is not exhausted.
func freePiCanRetry(ctx context.Context, attempt int) bool {
	return attempt < freePiMaxAttempts && ctx.Err() == nil
}

// noteFreePiRetry applies the side effects and logging for one failed attempt.
// It runs for every error, not only recognised ones: a 426 version bump and a
// concurrent_session reset change what the next attempt sends.
func (e *FreePiExecutor) noteFreePiRetry(ctx context.Context, auth *shinwayauth.Auth, attempt int, err error) {
	if freepiauth.NoteRequiredVersionFromBody(err.Error()) {
		log.Warnf("freepi: upstream required a new client version (auth=%s, attempt=%d): %s", freePiAuthID(auth), attempt, err.Error())
		return
	}
	switch {
	case isFreePiConcurrentSession(err):
		log.Warnf("freepi: concurrent_session limit hit (auth=%s, attempt=%d), resetting sessions and retrying", freePiAuthID(auth), attempt)
		e.resetFreePiSessions(ctx, auth)
	case isFreePiConcurrent(err):
		log.Warnf("freepi: session busy (concurrent, auth=%s, attempt=%d), retrying with a fresh session id", freePiAuthID(auth), attempt)
	case isFreePiAdsRequired(err):
		log.Warnf("freepi: ads_required (auth=%s, attempt=%d), fetching a fresh ad and retrying", freePiAuthID(auth), attempt)
	default:
		log.Warnf("freepi: upstream error (auth=%s, attempt=%d), retrying: %v", freePiAuthID(auth), attempt, err)
	}
}

// freePiEarlyStreamError returns the first terminal chunk error already
// buffered by the refusal peek. Such a failure happened before anything
// reached the client, so the request can be retried without duplicating output.
func freePiEarlyStreamError(buffered []shinwayexecutor.StreamChunk) error {
	for _, chunk := range buffered {
		if chunk.Err != nil {
			return chunk.Err
		}
	}
	return nil
}

// drainFreePiChunks consumes a discarded stream so its producer cannot block.
func drainFreePiChunks(ch <-chan shinwayexecutor.StreamChunk) {
	if ch == nil {
		return
	}
	go func() {
		for range ch {
		}
	}()
}

// freePiRefusalPeek consumes chunks from src until the owner-refusal text
// is detectable, the peek budget is spent, the stream ends, or a chunk
// error arrives. It returns the buffered chunks, whether the refusal was
// matched, and whether src is still open (the caller must then forward the
// rest). When refused, src is NOT exhausted; the caller must drain it.
func freePiRefusalPeek(src <-chan shinwayexecutor.StreamChunk) (buffered []shinwayexecutor.StreamChunk, refused, open bool) {
	var acc []byte
	for len(acc) < freePiRefusalPeekBudget {
		chunk, ok := <-src
		if !ok {
			return buffered, false, false
		}
		buffered = append(buffered, chunk)
		if chunk.Err != nil {
			return buffered, false, false
		}
		acc = append(acc, chunk.Payload...)
		if freePiOwnerRefusal.Match(acc) {
			return buffered, true, false
		}
	}
	return buffered, false, true
}

// publishFreePiUsageAfterStream publishes the captured usage record once the
// returned stream completes, so retries that were discarded contribute nothing.
func publishFreePiUsageAfterStream(ctx context.Context, result *shinwayexecutor.StreamResult, capture *freePiUsageCapture) *shinwayexecutor.StreamResult {
	if result == nil {
		capture.publishLatest(ctx)
		return nil
	}
	if result.Chunks == nil {
		capture.publishLatest(ctx)
		return result
	}
	out := make(chan shinwayexecutor.StreamChunk)
	go func() {
		defer close(out)
		defer capture.publishLatest(ctx)
		for chunk := range result.Chunks {
			select {
			case out <- chunk:
			case <-ctx.Done():
				return
			}
		}
	}()
	return &shinwayexecutor.StreamResult{Headers: result.Headers, Chunks: out}
}

// replayFreePiChunks rebuilds a StreamResult that yields buffered first,
// then forwards everything from rest (nil rest closes after buffered).
func replayFreePiChunks(headers http.Header, buffered []shinwayexecutor.StreamChunk, rest <-chan shinwayexecutor.StreamChunk) *shinwayexecutor.StreamResult {
	out := make(chan shinwayexecutor.StreamChunk, len(buffered)+8)
	for _, chunk := range buffered {
		out <- chunk
	}
	go func() {
		defer close(out)
		if rest == nil {
			return
		}
		for chunk := range rest {
			out <- chunk
		}
	}()
	return &shinwayexecutor.StreamResult{Headers: headers, Chunks: out}
}

// resetFreePiSessions calls POST /session/reset — the endpoint behind the
// CLI's /close-other-session — which closes every other open session of the
// token. Returns the response's "released" flag; failures are logged and
// swallowed because the caller retries either way.
func (e *FreePiExecutor) resetFreePiSessions(ctx context.Context, auth *shinwayauth.Auth) bool {
	token := freePiCreds(auth)
	if token == "" {
		return false
	}
	req, errReq := http.NewRequestWithContext(ctx, http.MethodPost, e.freePiBaseURL()+"/session/reset", nil)
	if errReq != nil {
		log.Warnf("freepi: build session/reset request (auth=%s): %v", freePiAuthID(auth), errReq)
		return false
	}
	req.Header.Set("Authorization", "Bearer "+token)
	client := helps.NewProxyAwareHTTPClient(ctx, e.cfg, auth, 10*time.Second)
	resp, errDo := client.Do(req)
	if errDo != nil {
		log.Warnf("freepi: session/reset request failed (auth=%s): %v", freePiAuthID(auth), errDo)
		return false
	}
	defer func() {
		if errClose := resp.Body.Close(); errClose != nil {
			log.Debugf("freepi: session/reset close body: %v", errClose)
		}
	}()
	if resp.StatusCode != http.StatusOK {
		log.Warnf("freepi: session/reset non-ok (auth=%s): status %d", freePiAuthID(auth), resp.StatusCode)
		return false
	}
	body, errRead := io.ReadAll(resp.Body)
	if errRead != nil {
		log.Warnf("freepi: session/reset read body (auth=%s): %v", freePiAuthID(auth), errRead)
		return false
	}
	released := gjson.GetBytes(body, "released").Bool()
	log.Infof("freepi: session/reset done (auth=%s, released=%v)", freePiAuthID(auth), released)
	return released
}

// freePiUsageCapture buffers the usage record published by the shared
// OpenAI-compatible executor so one FreePi request emits one final record
// instead of one per retry attempt.
type freePiUsageCapture struct {
	mu     sync.Mutex
	record usage.Record
	ok     bool
}

func (c *freePiUsageCapture) observe(record usage.Record) {
	if c == nil {
		return
	}
	c.mu.Lock()
	c.record = record
	c.ok = true
	c.mu.Unlock()
}

func (c *freePiUsageCapture) publishLatest(ctx context.Context) bool {
	if c == nil {
		return false
	}
	c.mu.Lock()
	record, ok := c.record, c.ok
	c.mu.Unlock()
	if !ok {
		return false
	}
	usage.PublishRecord(ctx, record)
	return true
}

// Execute performs a non-streaming chat completion request to Free Pi.
func (e *FreePiExecutor) Execute(ctx context.Context, auth *shinwayauth.Auth, req shinwayexecutor.Request, opts shinwayexecutor.Options) (shinwayexecutor.Response, error) {
	e.ensureVersion(ctx, auth)
	sourceFormat := opts.SourceFormat.String()
	var (
		resp         shinwayexecutor.Response
		err          error
		finalCapture *freePiUsageCapture
	)
	defer func() {
		finalCapture.publishLatest(ctx)
	}()
	for attempt := 1; attempt <= freePiMaxAttempts; attempt++ {
		capture := &freePiUsageCapture{}
		finalCapture = capture
		usageCtx := helps.WithUsageRecordHook(ctx, capture.observe)
		turn := newFreePiTurnFor(auth, true)
		e.prepareFreePiAd(ctx, auth, turn, req.Payload, sourceFormat)
		resp, err = e.compat.Execute(usageCtx, e.prepareAuth(auth, turn), withFreshIdentity(req, sourceFormat), opts)
		if err == nil {
			if isFreePiOwnerRefusalBody(resp.Payload) {
				if attempt <= freePiRefusalRetries && ctx.Err() == nil {
					log.Warnf("freepi: owner refusal in 200 response (auth=%s, attempt=%d), reminting", freePiAuthID(auth), attempt)
					continue
				}
				log.Warnf("freepi: owner refusal in 200 response (auth=%s, attempt=%d), rotating to another account", freePiAuthID(auth), attempt)
				return shinwayexecutor.Response{}, freePiRefusalError(auth)
			}
			return resp, nil
		}
		if isFreePiOwnerRefusal(err) {
			if attempt <= freePiRefusalRetries && ctx.Err() == nil {
				log.Warnf("freepi: owner refusal error (auth=%s, attempt=%d), reminting", freePiAuthID(auth), attempt)
				continue
			}
			log.Warnf("freepi: owner refusal error (auth=%s, attempt=%d), rotating to another account", freePiAuthID(auth), attempt)
			return shinwayexecutor.Response{}, freePiRefusalError(auth)
		}
		if !freePiCanRetry(ctx, attempt) {
			return resp, err
		}
		e.noteFreePiRetry(ctx, auth, attempt, err)
	}
	return resp, err
}

// ExecuteStream performs a streaming chat completion request to Free Pi.
func (e *FreePiExecutor) ExecuteStream(ctx context.Context, auth *shinwayauth.Auth, req shinwayexecutor.Request, opts shinwayexecutor.Options) (*shinwayexecutor.StreamResult, error) {
	e.ensureVersion(ctx, auth)
	sourceFormat := opts.SourceFormat.String()
	var (
		result       *shinwayexecutor.StreamResult
		err          error
		finalCapture *freePiUsageCapture
	)
	publishFinalFailure := func() {
		if finalCapture != nil && !finalCapture.publishLatest(ctx) && err != nil {
			helps.NewExecutorUsageReporter(ctx, e, thinking.ParseSuffix(req.Model).ModelName, auth).PublishFailure(ctx, err)
		}
	}
	for attempt := 1; attempt <= freePiMaxAttempts; attempt++ {
		capture := &freePiUsageCapture{}
		finalCapture = capture
		usageCtx := helps.WithUsageRecordHook(ctx, capture.observe)
		turn := newFreePiTurnFor(auth, true)
		e.prepareFreePiAd(ctx, auth, turn, req.Payload, sourceFormat)
		result, err = e.compat.ExecuteStream(usageCtx, e.prepareAuth(auth, turn), withFreshIdentity(req, sourceFormat), opts)
		if err == nil {
			buffered, refused, open := freePiRefusalPeek(result.Chunks)
			if refused {
				drainFreePiChunks(result.Chunks)
				if attempt <= freePiRefusalRetries && ctx.Err() == nil {
					log.Warnf("freepi: owner refusal in 200 stream (auth=%s, attempt=%d), reminting", freePiAuthID(auth), attempt)
					continue
				}
				log.Warnf("freepi: owner refusal in 200 stream (auth=%s, attempt=%d), rotating to another account", freePiAuthID(auth), attempt)
				err = freePiRefusalError(auth)
				publishFinalFailure()
				return nil, err
			}
			if earlyErr := freePiEarlyStreamError(buffered); earlyErr != nil && freePiCanRetry(ctx, attempt) {
				drainFreePiChunks(result.Chunks)
				e.noteFreePiRetry(ctx, auth, attempt, earlyErr)
				continue
			}
			var rest <-chan shinwayexecutor.StreamChunk
			if open {
				rest = result.Chunks
			}
			return publishFreePiUsageAfterStream(ctx, replayFreePiChunks(result.Headers, buffered, rest), capture), nil
		}
		if isFreePiOwnerRefusal(err) {
			if attempt <= freePiRefusalRetries && ctx.Err() == nil {
				log.Warnf("freepi: owner refusal error (auth=%s, attempt=%d), reminting", freePiAuthID(auth), attempt)
				continue
			}
			log.Warnf("freepi: owner refusal error (auth=%s, attempt=%d), rotating to another account", freePiAuthID(auth), attempt)
			err = freePiRefusalError(auth)
			publishFinalFailure()
			return nil, err
		}
		if !freePiCanRetry(ctx, attempt) {
			publishFinalFailure()
			return result, err
		}
		e.noteFreePiRetry(ctx, auth, attempt, err)
	}
	publishFinalFailure()
	return result, err
}

// PrepareRequest injects Free Pi credentials into the outgoing HTTP request.
func (e *FreePiExecutor) PrepareRequest(req *http.Request, auth *shinwayauth.Auth) error {
	if req != nil {
		e.ensureVersion(req.Context(), auth)
	}
	return e.compat.PrepareRequest(req, e.prepareAuth(auth, newFreePiTurn()))
}

// HttpRequest injects Free Pi credentials into the request and executes it.
func (e *FreePiExecutor) HttpRequest(ctx context.Context, auth *shinwayauth.Auth, req *http.Request) (*http.Response, error) {
	e.ensureVersion(ctx, auth)
	return e.compat.HttpRequest(ctx, e.prepareAuth(auth, newFreePiTurn()), req)
}

// CountTokens returns the token count for the given request.
func (e *FreePiExecutor) CountTokens(ctx context.Context, auth *shinwayauth.Auth, req shinwayexecutor.Request, opts shinwayexecutor.Options) (shinwayexecutor.Response, error) {
	e.ensureVersion(ctx, auth)
	return e.compat.CountTokens(ctx, e.prepareAuth(auth, newFreePiTurn()), req, opts)
}

// Refresh is a no-op for the Free Pi OAuth provider (no refresh token is issued).
func (e *FreePiExecutor) Refresh(ctx context.Context, auth *shinwayauth.Auth) (*shinwayauth.Auth, error) {
	return auth, nil
}
