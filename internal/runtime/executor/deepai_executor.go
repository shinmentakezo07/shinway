package executor

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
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
	ackedNonce   string
	attemptAt    time.Time
	refusedUntil time.Time
}

var deepaiCheckIns = struct {
	sync.Mutex
	m map[string]*deepaiCheckInState
}{m: make(map[string]*deepaiCheckInState)}

// deepaiLaneOverride holds the process-global lane learned from /theos
// (lane_version) or 426-triggered probing; empty means the compile-time default.
var deepaiLaneOverride atomic.Value // string

func deepaiLane() string {
	if v, ok := deepaiLaneOverride.Load().(string); ok && v != "" {
		return v
	}
	return deepaiauth.LaneVersion
}

func deepaiSetLane(lane string) {
	if lane = strings.TrimSpace(lane); lane != "" {
		deepaiLaneOverride.Store(lane)
	}
}

var (
	deepaiProofOnce sync.Once
	deepaiProofCfg  deepaiauth.ProofConfig
)

// deepaiProofConfig reads DEEPAI_PROOF once per process.
func deepaiProofConfig() deepaiauth.ProofConfig {
	deepaiProofOnce.Do(func() { deepaiProofCfg = deepaiauth.ProofConfigFromEnv().Normalize() })
	return deepaiProofCfg
}

// deepaiAckedNonce returns the last check-in nonce actually echoed upstream
// for this auth ("" when none was acked).
func deepaiAckedNonce(auth *shinwayauth.Auth) string {
	key := ""
	if auth != nil {
		key = auth.ID
	}
	deepaiCheckIns.Lock()
	defer deepaiCheckIns.Unlock()
	if st := deepaiCheckIns.m[key]; st != nil {
		return st.ackedNonce
	}
	return ""
}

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
	compat := NewOpenAICompatExecutor(DeepAIProvider, cfg)
	if proofCfg := deepaiProofConfig(); proofCfg.Enabled() {
		// The call proof depends on the final request body, so it cannot be a
		// static attribute header; hook the request build instead.
		compat.SetRequestHeaderHook(func(req *http.Request, body []byte, auth *shinwayauth.Auth) {
			if v := deepaiauth.ProofCallValue(proofCfg, deepaiAckedNonce(auth), body); v != "" {
				req.Header.Set(deepaiauth.HeaderProof, v)
			}
		})
	}
	return &DeepAIExecutor{
		compat:   compat,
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
	cloned.Attributes["header:"+deepaiauth.HeaderLane] = deepaiLane()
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
	proofCfg := deepaiProofConfig()
	proof := ""
	if proofCfg.Enabled() {
		proof = deepaiauth.ProofCheckInValue(proofCfg, deepaiCreds(auth), deepaiMachineFingerprint(auth), e.instance, sentNonce)
	}
	response, body, err := client.CheckIn(checkCtx, deepaiCreds(auth), deepaiMachineRaw(auth), e.instance, sentNonce, deepaiLane(), proof)

	deepaiCheckIns.Lock()
	defer deepaiCheckIns.Unlock()
	if sentNonce != "" {
		state.ackedAt = time.Now()
		state.ackedNonce = sentNonce
	}
	if response != nil {
		if response.CheckIn.Valid() {
			state.nonce = response.CheckIn.Nonce
			state.seconds = response.CheckIn.Seconds
		}
		if response.LaneVersion > 0 {
			deepaiSetLane(strconv.Itoa(response.LaneVersion))
		}
	}
	if err != nil {
		if status, ok := deepaiauth.HTTPStatus(err); ok && status == http.StatusForbidden && strings.Contains(string(body), "check_in_refused") {
			state.refusedUntil = time.Now().Add(deepaiCheckInRefusedLock)
		}
		if deepaiauth.IsTransient(err) {
			log.Debugf("deepai: transient check-in failure (auth=%s): %v", auth.ID, err)
		} else {
			log.Warnf("deepai: check-in failed (auth=%s): %v", auth.ID, err)
		}
	}
}

// Execute performs a non-streaming chat completion request to DeepAI.
func (e *DeepAIExecutor) Execute(ctx context.Context, auth *shinwayauth.Auth, req shinwayexecutor.Request, opts shinwayexecutor.Options) (shinwayexecutor.Response, error) {
	e.ensureCheckIn(ctx, auth)
	resp, err := e.compat.Execute(ctx, e.prepareAuth(auth), req, opts)
	if e.retryOnLaneUnsupported(ctx, auth, err) {
		return e.compat.Execute(ctx, e.prepareAuth(auth), req, opts)
	}
	return resp, err
}

// ExecuteStream performs a streaming chat completion request to DeepAI.
func (e *DeepAIExecutor) ExecuteStream(ctx context.Context, auth *shinwayauth.Auth, req shinwayexecutor.Request, opts shinwayexecutor.Options) (*shinwayexecutor.StreamResult, error) {
	e.ensureCheckIn(ctx, auth)
	result, err := e.compat.ExecuteStream(ctx, e.prepareAuth(auth), req, opts)
	if e.retryOnLaneUnsupported(ctx, auth, err) {
		return e.compat.ExecuteStream(ctx, e.prepareAuth(auth), req, opts)
	}
	return result, err
}

// retryOnLaneUnsupported probes for a working lane when upstream rejects the
// current one (HTTP 426) and reports whether the caller should retry once.
func (e *DeepAIExecutor) retryOnLaneUnsupported(ctx context.Context, auth *shinwayauth.Auth, err error) bool {
	if auth == nil || err == nil {
		return false
	}
	statusErr, ok := err.(interface{ StatusCode() int })
	if !ok || statusErr.StatusCode() != http.StatusUpgradeRequired {
		return false
	}
	key := deepaiCreds(auth)
	if key == "" {
		return false
	}
	probeCtx, cancel := context.WithTimeout(ctx, deepaiCheckInBudget)
	defer cancel()
	client := deepaiauth.NewClient(e.cfg, strings.TrimSpace(auth.ProxyURL))
	lane, derr := client.DetectLane(probeCtx, key, deepaiMachineRaw(auth), e.instance)
	if derr != nil {
		log.Debugf("deepai: lane probe failed (auth=%s): %v", auth.ID, derr)
		return false
	}
	deepaiSetLane(lane)
	log.Infof("deepai: lane updated to %s after 426 (auth=%s)", lane, auth.ID)
	return true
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
