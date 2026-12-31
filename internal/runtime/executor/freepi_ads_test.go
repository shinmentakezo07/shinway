package executor

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	freepiauth "github.com/shinmentakezo07/shinway/v7/internal/auth/freepi"
	shinwayauth "github.com/shinmentakezo07/shinway/v7/sdk/shinway/auth"
	shinwayexecutor "github.com/shinmentakezo07/shinway/v7/sdk/shinway/executor"
	sdktranslator "github.com/shinmentakezo07/shinway/v7/sdk/translator"
)

func decodeAdContext(t *testing.T, encoded string) freePiAdContextPayload {
	t.Helper()
	raw, err := base64.RawURLEncoding.DecodeString(encoded)
	if err != nil {
		t.Fatalf("ad context is not base64url: %v", err)
	}
	var out freePiAdContextPayload
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("ad context is not JSON: %v (%s)", err, raw)
	}
	return out
}

func decodeGravityContext(t *testing.T, encoded string) freePiGravityContextPayload {
	t.Helper()
	raw, err := base64.RawURLEncoding.DecodeString(encoded)
	if err != nil {
		t.Fatalf("gravity context is not base64url: %v", err)
	}
	var out freePiGravityContextPayload
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("gravity context is not JSON: %v", err)
	}
	return out
}

func TestFreePiAdContextUsesLatestUserAssistantPair(t *testing.T) {
	payload := []byte(`{"messages":[
		{"role":"system","content":"rules"},
		{"role":"user","content":"older ask"},
		{"role":"assistant","content":[{"type":"text","text":"older reply"}]},
		{"role":"user","content":"newest ask"},
		{"role":"assistant","content":"newest reply"}
	]}`)
	encoded := freePiAdContext(payload, "openai")
	got := decodeAdContext(t, encoded)
	if got.User != "newest ask" || got.Assistant != "newest reply" {
		t.Fatalf("ad context = %+v, want newest pair", got)
	}

	claude := freePiAdContext([]byte(`{"messages":[{"role":"user","content":"claude ask"}]}`), "claude")
	if got := decodeAdContext(t, claude); got.User != "claude ask" || got.Assistant != "" {
		t.Fatalf("claude ad context = %+v", got)
	}

	gemini := freePiAdContext([]byte(`{"contents":[{"role":"user","parts":[{"text":"gem ask"}]},{"role":"model","parts":[{"text":"gem reply"}]}]}`), "gemini")
	if got := decodeAdContext(t, gemini); got.User != "gem ask" || got.Assistant != "gem reply" {
		t.Fatalf("gemini ad context = %+v", got)
	}

	if got := freePiAdContext(nil, "openai"); got != "none" {
		t.Fatalf("empty payload context = %q, want none", got)
	}
}

func TestFreePiAdContextCapsSize(t *testing.T) {
	huge := strings.Repeat("x", 8000)
	payload := []byte(`{"messages":[{"role":"user","content":"` + huge + `"},{"role":"assistant","content":"` + huge + `"}]}`)
	encoded := freePiAdContext(payload, "openai")
	if len(encoded) > freePiAdContextMaxEncodedLen {
		t.Fatalf("encoded context length = %d, want <= %d", len(encoded), freePiAdContextMaxEncodedLen)
	}
	got := decodeAdContext(t, encoded)
	if len([]rune(got.User)) > freePiAdContextMaxChars || len([]rune(got.Assistant)) > freePiAdContextMaxChars {
		t.Fatalf("context text not capped: user=%d assistant=%d", len([]rune(got.User)), len([]rune(got.Assistant)))
	}
}

func TestFreePiPrepareAdReportsImpressionAndExposesToken(t *testing.T) {
	freepiauth.ObserveVersionPayload([]byte(`{"min":"0.6.45","latest":"0.6.50","cost_experiment":{"arm":"efficiency"}}`))
	t.Cleanup(func() {
		freepiauth.ObserveVersionPayload([]byte(`{"min":"0.6.45","latest":"0.6.50"}`))
	})
	t.Setenv("HOME", t.TempDir())
	jwtToken := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"none"}`)) + "." +
		base64.RawURLEncoding.EncodeToString([]byte(`{"sub":"user-1"}`)) + "."
	var (
		mu          sync.Mutex
		rawCtx      string
		adSession   string
		adTurn      string
		impBody     freePiImpressionRequest
		impSession  string
		nextHeaders http.Header
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/ads/next":
			mu.Lock()
			nextHeaders = r.Header.Clone()
			adSession = r.Header.Get("x-session-id")
			adTurn = r.Header.Get("x-turn-id")
			rawCtx = r.Header.Get("x-ad-context")
			mu.Unlock()
			_, _ = io.WriteString(w, `{"ad_id":"ad-1","click_token":"tok-1"}`)
		case "/ads/impression":
			var body freePiImpressionRequest
			_ = json.NewDecoder(r.Body).Decode(&body)
			mu.Lock()
			impBody = body
			impSession = r.Header.Get("x-session-id")
			mu.Unlock()
			_, _ = io.WriteString(w, `{"ok":true}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	ex := &FreePiExecutor{
		compat:     NewOpenAICompatExecutor(FreePiProvider, nil),
		baseURL:    srv.URL,
		apiBaseURL: srv.URL + "/v1",
	}
	auth := &shinwayauth.Auth{ID: "auth-1", Metadata: map[string]any{"access_token": jwtToken}}
	turn := newFreePiTurn()
	payload := []byte(`{"model":"deepseek-v4.1-flash","messages":[{"role":"user","content":"hello"}]}`)
	ex.prepareFreePiAd(context.Background(), auth, turn, payload, "openai")

	if turn.adToken != "tok-1" {
		t.Fatalf("turn ad token = %q, want tok-1", turn.adToken)
	}
	if adSession == "" || adSession != turn.sessionID || adTurn == "" || adTurn != turn.turnID {
		t.Fatalf("ad turn mismatch: session=%q/%q turn=%q/%q", adSession, turn.sessionID, adTurn, turn.turnID)
	}
	if impSession != adSession {
		t.Fatalf("impression session = %q, want %q", impSession, adSession)
	}
	if impBody.AdID != "ad-1" || impBody.ClickToken != "tok-1" {
		t.Fatalf("impression body = %+v", impBody)
	}
	if got := nextHeaders.Get("Authorization"); got != "Bearer "+jwtToken {
		t.Fatalf("ads/next Authorization = %q", got)
	}
	gravityHeader := nextHeaders.Get("x-gravity-context")
	if gravityHeader == "" {
		t.Fatal("ads/next missing x-gravity-context")
	}
	gctx := decodeGravityContext(t, gravityHeader)
	if !strings.HasPrefix(gctx.SessionID, freePiGravitySessionIDPrefix) || !strings.HasPrefix(gctx.User.Gruid, freePiGravityVisitorIDPrefix) {
		t.Fatalf("gravity session/visitor ids wrong: %+v", gctx)
	}
	sum := sha256.Sum256([]byte("user-1"))
	if gctx.User.ID != hex.EncodeToString(sum[:]) {
		t.Fatalf("gravity user.id = %q, want sha256(sub)", gctx.User.ID)
	}
	if gctx.Device.Browser != "cli" || gctx.Device.DeviceType != "desktop" ||
		!strings.HasPrefix(gctx.Device.UA, "gravity-js/1.4.0 (") ||
		!strings.HasPrefix(gctx.Device.Runtime, "Node/") || gctx.Device.Platform != freePiClientOS() {
		t.Fatalf("gravity device fingerprint wrong: %+v", gctx.Device)
	}
	if nextHeaders.Get("User-Agent") != "node" || nextHeaders.Get("Accept") != "*/*" ||
		nextHeaders.Get("Accept-Language") != "*" || nextHeaders.Get("Sec-Fetch-Mode") != "cors" {
		t.Fatalf("ads/next Node fetch headers wrong: %v", nextHeaders)
	}
	if nextHeaders.Get("x-client-version") == "" || nextHeaders.Get("x-client-os") == "" ||
		nextHeaders.Get("x-client-arch") == "" || nextHeaders.Get("x-client-timezone") == "" ||
		nextHeaders.Get("x-client-locale") == "" {
		t.Fatalf("ads/next fingerprint headers incomplete: %v", nextHeaders)
	}
	if nextHeaders.Get("x-ad-layout") != freePiAdLayout || nextHeaders.Get("x-ad-trigger") != freePiAdTriggerUserMessage {
		t.Fatalf("ads/next ad headers = layout %q trigger %q", nextHeaders.Get("x-ad-layout"), nextHeaders.Get("x-ad-trigger"))
	}
	if got := decodeAdContext(t, rawCtx); got.User != "hello" {
		t.Fatalf("ads/next ad context = %+v", got)
	}
	if r := nextHeaders.Get("x-client-os"); r != "linux" && r != "darwin" && r != "win32" {
		t.Fatalf("x-client-os = %q, want a CLI platform value", r)
	}

	outReq, _ := http.NewRequest(http.MethodPost, "http://example.test/v1/chat/completions", nil)
	if err := ex.compat.PrepareRequest(outReq, ex.prepareAuth(auth, turn)); err != nil {
		t.Fatalf("PrepareRequest: %v", err)
	}
	if got := outReq.Header.Get("x-freepi-ad-token"); got != "tok-1" {
		t.Fatalf("completion x-freepi-ad-token = %q, want tok-1", got)
	}
	if got := outReq.Header.Get("x-session-id"); got != turn.sessionID {
		t.Fatalf("completion x-session-id = %q, want %q", got, turn.sessionID)
	}
	if got := outReq.Header.Get("x-turn-id"); got != turn.turnID {
		t.Fatalf("completion x-turn-id = %q, want %q", got, turn.turnID)
	}
	wantHeaders := map[string]string{
		"Accept":                      "application/json",
		"Accept-Language":             "*",
		"Sec-Fetch-Mode":              "cors",
		"X-Stainless-Lang":            "js",
		"X-Stainless-Package-Version": "7.19.0",
		"X-Stainless-OS":              freePiStainlessOS(),
		"X-Stainless-Arch":            freePiStainlessArch(),
		"X-Stainless-Runtime":         "node",
		"X-Stainless-Runtime-Version": "v22.15.0",
		"X-Stainless-Retry-Count":     "0",
		"x-freepi-tool-errors":        "v1:",
		"x-freepi-cost-exp":           "efficiency",
	}
	for name, want := range wantHeaders {
		if got := outReq.Header.Get(name); got != want {
			t.Fatalf("completion %s = %q, want %q", name, got, want)
		}
	}
	if ua := outReq.Header.Get("User-Agent"); !strings.HasPrefix(ua, "pi (") || !strings.HasSuffix(ua, "; "+freePiClientArch()+")") {
		t.Fatalf("completion User-Agent = %q, want pi (<platform> <release>; %s)", ua, freePiClientArch())
	}
	if got := outReq.Header.Get("X-Stainless-Timeout"); got != "" {
		t.Fatalf("completion X-Stainless-Timeout = %q, official CLI sends none by default", got)
	}
}

func TestFreePiSessionIDStablePerAuth(t *testing.T) {
	a := &shinwayauth.Auth{ID: "auth-a"}
	b := &shinwayauth.Auth{ID: "auth-b"}
	first := freePiSessionID(a)
	if first == "" || first != freePiSessionID(a) {
		t.Fatalf("session id must be stable for one auth: %q", first)
	}
	if first == freePiSessionID(b) {
		t.Fatalf("different auths must not share a session id: %q", first)
	}
	if len(first) != 36 || first[14] != '4' {
		t.Fatalf("session id = %q, want UUIDv4 shape", first)
	}
	if random := newFreePiTurnFor(a, true).sessionID; random == first {
		t.Fatalf("fresh retry session must not reuse the stable session id")
	}
}

func TestWithFreshIdentityAddsCLIBodyDefaults(t *testing.T) {
	payload := []byte(`{"model":"deepseek-v4.1-flash","messages":[{"role":"user","content":"hi"}],"stream":true,"max_tokens":123}`)
	req := withFreshIdentity(shinwayexecutor.Request{Model: "deepseek-v4.1-flash", Payload: payload}, "openai")
	var body map[string]any
	if err := json.Unmarshal(req.Payload, &body); err != nil {
		t.Fatalf("payload: %v", err)
	}
	if body["store"] != false {
		t.Fatalf("store = %v, want false", body["store"])
	}
	streamOptions, _ := body["stream_options"].(map[string]any)
	if streamOptions == nil || streamOptions["include_usage"] != true {
		t.Fatalf("stream_options = %v, want include_usage=true", body["stream_options"])
	}
	if body["max_completion_tokens"] != float64(123) {
		t.Fatalf("max_completion_tokens = %v, want 123", body["max_completion_tokens"])
	}
	if _, exists := body["max_tokens"]; exists {
		t.Fatalf("max_tokens should be renamed to max_completion_tokens: %v", body)
	}
}

func TestFreePiPrepareAdHandlesNoFill(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/ads/next" {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		t.Fatalf("unexpected request path %s with no ad fill", r.URL.Path)
	}))
	defer srv.Close()

	ex := &FreePiExecutor{baseURL: srv.URL}
	auth := &shinwayauth.Auth{ID: "auth-1", Metadata: map[string]any{"access_token": "jwt-token"}}
	turn := newFreePiTurn()
	ex.prepareFreePiAd(context.Background(), auth, turn, []byte(`{"messages":[{"role":"user","content":"hi"}]}`), "openai")
	if turn.adToken != "" {
		t.Fatalf("no-fill turn ad token = %q, want empty", turn.adToken)
	}
}

func TestFreePiExecuteReportsAdAndSendsToken(t *testing.T) {
	freepiauth.ObserveVersionPayload([]byte(`{"min":"0.6.45","latest":"0.6.50"}`))
	var (
		mu            sync.Mutex
		adSession     string
		adTurn        string
		adNextCount   int
		impCount      int
		completionHdr http.Header
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/ads/next":
			mu.Lock()
			adNextCount++
			adSession = r.Header.Get("x-session-id")
			adTurn = r.Header.Get("x-turn-id")
			mu.Unlock()
			_, _ = io.WriteString(w, `{"ad_id":"ad-1","click_token":"tok-1"}`)
		case "/ads/impression":
			mu.Lock()
			impCount++
			mu.Unlock()
			_, _ = io.WriteString(w, `{"ok":true}`)
		case "/v1/chat/completions":
			mu.Lock()
			completionHdr = r.Header.Clone()
			mu.Unlock()
			_, _ = io.WriteString(w, `{"id":"x","object":"chat.completion","created":1,"model":"m","choices":[{"index":0,"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	ex := &FreePiExecutor{
		compat:     NewOpenAICompatExecutor(FreePiProvider, nil),
		baseURL:    srv.URL,
		apiBaseURL: srv.URL + "/v1",
	}
	auth := &shinwayauth.Auth{ID: "auth-1", Metadata: map[string]any{"access_token": "jwt-token"}}
	req := shinwayexecutor.Request{
		Model:   "deepseek-v4.1-flash",
		Payload: []byte(`{"model":"deepseek-v4.1-flash","messages":[{"role":"user","content":"hello"}]}`),
	}
	resp, err := ex.Execute(context.Background(), auth, req, shinwayexecutor.Options{SourceFormat: sdktranslator.FormatOpenAI})
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if len(resp.Payload) == 0 {
		t.Fatal("empty response payload")
	}
	if adNextCount != 1 || impCount != 1 {
		t.Fatalf("ad requests: next=%d impression=%d, want 1/1", adNextCount, impCount)
	}
	if got := completionHdr.Get("x-freepi-ad-token"); got != "tok-1" {
		t.Fatalf("completion x-freepi-ad-token = %q, want tok-1", got)
	}
	if got := completionHdr.Get("x-session-id"); got != adSession || got == "" {
		t.Fatalf("completion x-session-id = %q, ads/next session = %q", got, adSession)
	}
	if got := completionHdr.Get("x-turn-id"); got != adTurn || got == "" {
		t.Fatalf("completion x-turn-id = %q, ads/next turn = %q", got, adTurn)
	}
}

func TestFreePiExecuteRetriesAdsRequiredWithFreshAd(t *testing.T) {
	freepiauth.ObserveVersionPayload([]byte(`{"min":"0.6.45","latest":"0.6.50"}`))
	var (
		mu       sync.Mutex
		ads      int
		chats    int
		turnIDs  []string
		tokens   []string
		sessions []string
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/ads/next":
			mu.Lock()
			ads++
			n := ads
			mu.Unlock()
			_, _ = io.WriteString(w, `{"ad_id":"ad-`+string(rune('0'+n))+`","click_token":"tok-`+string(rune('0'+n))+`"}`)
		case "/ads/impression":
			_, _ = io.WriteString(w, `{"ok":true}`)
		case "/v1/chat/completions":
			mu.Lock()
			chats++
			n := chats
			turnIDs = append(turnIDs, r.Header.Get("x-turn-id"))
			tokens = append(tokens, r.Header.Get("x-freepi-ad-token"))
			sessions = append(sessions, r.Header.Get("x-session-id"))
			mu.Unlock()
			if n == 1 {
				w.WriteHeader(http.StatusForbidden)
				_, _ = io.WriteString(w, `{"code":"ads_required","message":"Your device is not viewing ads, so we believe you're abusing the service. Requests stay paused until ads load in the official Freepi CLI."}`)
				return
			}
			_, _ = io.WriteString(w, `{"id":"x","object":"chat.completion","created":1,"model":"m","choices":[{"index":0,"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	ex := &FreePiExecutor{
		compat:     NewOpenAICompatExecutor(FreePiProvider, nil),
		baseURL:    srv.URL,
		apiBaseURL: srv.URL + "/v1",
	}
	auth := &shinwayauth.Auth{ID: "auth-1", Metadata: map[string]any{"access_token": "jwt-token"}}
	req := shinwayexecutor.Request{
		Model:   "deepseek-v4.1-flash",
		Payload: []byte(`{"model":"deepseek-v4.1-flash","messages":[{"role":"user","content":"hello"}]}`),
	}
	if _, err := ex.Execute(context.Background(), auth, req, shinwayexecutor.Options{SourceFormat: sdktranslator.FormatOpenAI}); err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if ads != 2 || chats != 2 {
		t.Fatalf("after ads_required: ads=%d chats=%d, want 2/2", ads, chats)
	}
	if len(tokens) != 2 || tokens[0] != "tok-1" || tokens[1] != "tok-2" {
		t.Fatalf("ad tokens = %v, want fresh tok-2 on retry", tokens)
	}
	if len(turnIDs) != 2 || turnIDs[0] == turnIDs[1] || turnIDs[0] == "" {
		t.Fatalf("turn ids must be fresh per attempt, got %v", turnIDs)
	}
	if len(sessions) != 2 || sessions[0] == sessions[1] || sessions[0] == "" {
		t.Fatalf("session ids must be fresh per attempt, got %v", sessions)
	}
}

func TestIsFreePiAdsRequired(t *testing.T) {
	cases := []struct {
		err  error
		want bool
	}{
		{errString(`{"code":"ads_required","message":"paused"}`), true},
		{errString("Your device is not viewing ads, so we believe you're abusing the service."), true},
		{errString(`{"code":"model_at_capacity"}`), false},
		{nil, false},
	}
	for _, tc := range cases {
		if got := isFreePiAdsRequired(tc.err); got != tc.want {
			t.Fatalf("isFreePiAdsRequired(%v) = %v, want %v", tc.err, got, tc.want)
		}
	}
}
