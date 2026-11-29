package executor

import (
	"context"
	"net/http"
	"strings"
	"sync"
	"time"

	deepaiauth "github.com/shinmentakezo07/shinway/v7/internal/auth/deepai"
	"github.com/shinmentakezo07/shinway/v7/internal/config"
	shinwayauth "github.com/shinmentakezo07/shinway/v7/sdk/shinway/auth"
	shinwayexecutor "github.com/shinmentakezo07/shinway/v7/sdk/shinway/executor"
	log "github.com/sirupsen/logrus"
)

const (
	// DeepAIProvider is the provider identifier for DeepAI Code.
	DeepAIProvider = "deepai"
	// DeepAIAPIBaseURL is the OpenAI-compatible DeepAI Code base URL.
	DeepAIAPIBaseURL = deepaiBaseURL + deepaiCodePath

	deepaiBaseURL  = "https://api.deepai.org"
	deepaiCodePath = "/deepai_code"

	deepaiCheckInMinInterval = 30 * time.Second
	deepaiCheckInBudget      = 10 * time.Second
	deepaiCheckInRefusedLock = 6 * time.Hour
	deepaiDefaultCheckInTTL  = 600 * time.Second
)

type deepaiCheckInState struct {
	nonce        string
	seconds      int
	ackedAt      time.Time
	attemptAt    time.Time
	refusedUntil time.Time
}

var deepaiCheckIns = struct {
	sync.Mutex
	m map[string]*deepaiCheckInState
}{m: make(map[string]*deepaiCheckInState)}

// DeepAIExecutor is a stateless executor for DeepAI Code. Requests are
// translated by the OpenAI-compat executor; this type injects the account key,
// lane/machine/instance headers and performs pre-inference check-in.
type DeepAIExecutor struct {
	compat   *OpenAICompatExecutor
	cfg      *config.Config
	instance string
}

// NewDeepAIExecutor creates a new DeepAI executor.
func NewDeepAIExecutor(cfg *config.Config) *DeepAIExecutor {
	return &DeepAIExecutor{
		compat:   NewOpenAICompatExecutor(DeepAIProvider, cfg),
		cfg:      cfg,
		instance: deepaiauth.NewInstanceID(),
	}
}

// Identifier returns the executor identifier.
func (e *DeepAIExecutor) Identifier() string { return DeepAIProvider }

func deepaiCreds(auth *shinwayauth.Auth) string {
	if auth == nil {
		return ""
	}
	if auth.Metadata != nil {
		if value, ok := auth.Metadata["api_key"].(string); ok && strings.TrimSpace(value) != "" {
			return strings.TrimSpace(value)
		}
	}
	if auth.Attributes != nil {
		if value := strings.TrimSpace(auth.Attributes["api_key"]); value != "" {
			return value
		}
	}
	return ""
}

func deepaiMachineRaw(auth *shinwayauth.Auth) string {
	if auth != nil {
		if auth.Metadata != nil {
			if value, ok := auth.Metadata["machine_id"].(string); ok && strings.TrimSpace(value) != "" {
				return strings.TrimSpace(value)
			}
		}
		if auth.Attributes != nil {
			if value := strings.TrimSpace(auth.Attributes["machine_id"]); value != "" {
				return value
			}
		}
	}
	if host := deepaiauth.HostMachineID(); host != "" {
		return host
	}
	return deepaiauth.NewMachineID()
}

func deepaiMachineFingerprint(auth *shinwayauth.Auth) string {
	return deepaiauth.MachineFingerprint(deepaiMachineRaw(auth))
}

func (e *DeepAIExecutor) prepareAuth(auth *shinwayauth.Auth) *shinwayauth.Auth {
	if auth == nil {
		return nil
	}
	cloned := auth.Clone()
	if cloned.Attributes == nil {
		cloned.Attributes = make(map[string]string)
	}
	cloned.Attributes["base_url"] = DeepAIAPIBaseURL
	if key := deepaiCreds(auth); key != "" {
		cloned.Attributes["api_key"] = key
		cloned.Attributes["header:"+deepaiauth.HeaderKey] = key
	}
	cloned.Attributes["header:"+deepaiauth.HeaderLane] = deepaiauth.LaneVersion
	if e.instance != "" {
		cloned.Attributes["header:"+deepaiauth.HeaderInstance] = e.instance
	}
	if fp := deepaiMachineFingerprint(auth); fp != "" {
		cloned.Attributes["header:"+deepaiauth.HeaderMachine] = fp
	}
	cloned.Attributes["header:User-Agent"] = "node"
	cloned.Attributes["header:Accept"] = "*/*"
	cloned.Attributes["header:Accept-Language"] = "*"
	cloned.Attributes["header:Sec-Fetch-Mode"] = "cors"
	return cloned
}

func deepaiState(auth *shinwayauth.Auth) *deepaiCheckInState {
	key := ""
	if auth != nil {
		key = auth.ID
	}
	deepaiCheckIns.Lock()
	defer deepaiCheckIns.Unlock()
	state := deepaiCheckIns.m[key]
	if state == nil {
		state = &deepaiCheckInState{}
		deepaiCheckIns.m[key] = state
	}
	return state
}

func deepaiCheckInDue(auth *shinwayauth.Auth, now time.Time) bool {
	deepaiCheckIns.Lock()
	defer deepaiCheckIns.Unlock()
	state := deepaiCheckIns.m[auth.ID]
	if state == nil {
		return true
	}
	if !state.refusedUntil.IsZero() && now.Before(state.refusedUntil) {
		return false
	}
	if state.nonce != "" && !state.ackedAt.IsZero() {
		ttl := time.Duration(state.seconds) * time.Second
		if ttl <= 0 {
			ttl = deepaiDefaultCheckInTTL
		}
		if now.Sub(state.ackedAt) < ttl/2 {
			return false
		}
	}
	if !state.attemptAt.IsZero() && now.Sub(state.attemptAt) < deepaiCheckInMinInterval {
		return false
	}
	return true
}

// ensureCheckIn mirrors the desktop ensureCheckedIn cadence before inference.
// Failures never block the request; the next attempt happens after the minimum
// interval.
func (e *DeepAIExecutor) ensureCheckIn(ctx context.Context, auth *shinwayauth.Auth) {
	if auth == nil || deepaiCreds(auth) == "" {
		return
	}
	now := time.Now()
	if !deepaiCheckInDue(auth, now) {
		return
	}
	state := deepaiState(auth)
	deepaiCheckIns.Lock()
	sentNonce := state.nonce
	state.attemptAt = now
	deepaiCheckIns.Unlock()

	proxyURL := ""
	if auth != nil {
		proxyURL = strings.TrimSpace(auth.ProxyURL)
	}
	client := deepaiauth.NewClient(e.cfg, proxyURL)
	checkCtx, cancel := context.WithTimeout(ctx, deepaiCheckInBudget)
	defer cancel()
	response, body, err := client.CheckIn(checkCtx, deepaiCreds(auth), deepaiMachineRaw(auth), e.instance, sentNonce)

	deepaiCheckIns.Lock()
	defer deepaiCheckIns.Unlock()
	if sentNonce != "" {
		state.ackedAt = time.Now()
	}
	if response != nil && response.CheckIn.Valid() {
		state.nonce = response.CheckIn.Nonce
		state.seconds = response.CheckIn.Seconds
	}
	if err != nil {
		if status, ok := deepaiauth.HTTPStatus(err); ok && status == http.StatusForbidden && strings.Contains(string(body), "check_in_refused") {
			state.refusedUntil = time.Now().Add(deepaiCheckInRefusedLock)
		}
		log.Debugf("deepai: check-in skipped/failed (auth=%s): %v", auth.ID, err)
	}
}

// Execute performs a non-streaming chat completion request to DeepAI.
func (e *DeepAIExecutor) Execute(ctx context.Context, auth *shinwayauth.Auth, req shinwayexecutor.Request, opts shinwayexecutor.Options) (shinwayexecutor.Response, error) {
	e.ensureCheckIn(ctx, auth)
	return e.compat.Execute(ctx, e.prepareAuth(auth), req, opts)
}

// ExecuteStream performs a streaming chat completion request to DeepAI.
func (e *DeepAIExecutor) ExecuteStream(ctx context.Context, auth *shinwayauth.Auth, req shinwayexecutor.Request, opts shinwayexecutor.Options) (*shinwayexecutor.StreamResult, error) {
	e.ensureCheckIn(ctx, auth)
	return e.compat.ExecuteStream(ctx, e.prepareAuth(auth), req, opts)
}

// PrepareRequest injects DeepAI credentials into the outgoing HTTP request.
func (e *DeepAIExecutor) PrepareRequest(req *http.Request, auth *shinwayauth.Auth) error {
	return e.compat.PrepareRequest(req, e.prepareAuth(auth))
}

// HttpRequest injects DeepAI credentials into the request and executes it.
func (e *DeepAIExecutor) HttpRequest(ctx context.Context, auth *shinwayauth.Auth, req *http.Request) (*http.Response, error) {
	return e.compat.HttpRequest(ctx, e.prepareAuth(auth), req)
}

// CountTokens returns the token count for the given request.
func (e *DeepAIExecutor) CountTokens(ctx context.Context, auth *shinwayauth.Auth, req shinwayexecutor.Request, opts shinwayexecutor.Options) (shinwayexecutor.Response, error) {
	return e.compat.CountTokens(ctx, e.prepareAuth(auth), req, opts)
}

// Refresh is a no-op: DeepAI API keys do not expire.
func (e *DeepAIExecutor) Refresh(ctx context.Context, auth *shinwayauth.Auth) (*shinwayauth.Auth, error) {
	return auth, nil
}
