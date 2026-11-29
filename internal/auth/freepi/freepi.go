// Package freepi provides authentication and token management for the
// Free Pi API (api.freepi.ai). It implements the GitHub-device-flow login
// used by free-pi-cli:
//
//	POST /auth/github/device {}                      -> {session_id, user_code, verification_uri, ...}
//	POST /auth/consent       {session_id, consent_version}
//	POST /auth/token         {session_id}  (poll)     -> {token} | {status:"pending", retry_after} | error
//	GET  /me                 (Bearer token)           -> {name, email, login}  (account label only)
//
// Unlike Kimi's RFC 8628 device flow, this is not a standard OAuth2 grant:
// there is no client_id, and the final poll response is a bare JWT with no
// refresh_token, token_type, or expires_in field. There is no refresh
// endpoint, so this package has no RefreshToken method.
package freepi

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/shinmentakezo07/shinway/v7/internal/config"
	"github.com/shinmentakezo07/shinway/v7/internal/util"
	log "github.com/sirupsen/logrus"
)

const (
	// FreePiBaseURL is the default Free Pi upstream base URL.
	FreePiBaseURL = "https://api.freepi.ai"
	// freePiConsentVersion is the consent_version submitted alongside the
	// device session, matching the free-pi-cli's own value.
	freePiConsentVersion = "4"
	// defaultPollInterval is used when the device response omits (or sends a
	// too-small) interval.
	defaultPollInterval = 5 * time.Second
	// maxPollDuration bounds how long WaitForAuthorization polls overall,
	// matching Kimi's own ceiling since Free Pi's device code also expires
	// in roughly this range.
	maxPollDuration = 15 * time.Minute
)

// FreePiAuth handles the Free Pi GitHub-device-flow authentication.
type FreePiAuth struct {
	deviceClient *DeviceFlowClient
	cfg          *config.Config
}

// NewFreePiAuth creates a new FreePiAuth service instance.
func NewFreePiAuth(cfg *config.Config) *FreePiAuth {
	return &FreePiAuth{
		deviceClient: NewDeviceFlowClient(cfg),
		cfg:          cfg,
	}
}

// StartDeviceFlow initiates the device flow: requests a device/user code and
// immediately submits consent for it, matching free-pi-cli's own sequence
// (a poll before consent is submitted answers consent_required).
func (a *FreePiAuth) StartDeviceFlow(ctx context.Context) (*DeviceCodeResponse, error) {
	deviceCode, err := a.deviceClient.RequestDeviceCode(ctx)
	if err != nil {
		return nil, err
	}
	if err = a.deviceClient.SubmitConsent(ctx, deviceCode.SessionID); err != nil {
		return nil, err
	}
	return deviceCode, nil
}

// WaitForAuthorization polls for user authorization and returns the auth bundle.
func (a *FreePiAuth) WaitForAuthorization(ctx context.Context, deviceCode *DeviceCodeResponse) (*FreePiAuthBundle, error) {
	tokenData, err := a.deviceClient.PollForToken(ctx, deviceCode)
	if err != nil {
		return nil, err
	}

	login := a.deviceClient.FetchLogin(ctx, tokenData.AccessToken)

	return &FreePiAuthBundle{
		TokenData: tokenData,
		Login:     login,
	}, nil
}

// CreateTokenStorage creates a new FreePiTokenStorage from an auth bundle.
func (a *FreePiAuth) CreateTokenStorage(bundle *FreePiAuthBundle) *FreePiTokenStorage {
	return &FreePiTokenStorage{
		AccessToken: bundle.TokenData.AccessToken,
		TokenType:   bundle.TokenData.TokenType,
		Login:       bundle.Login,
		Type:        "freepi",
	}
}

// DeviceFlowClient handles the GitHub device flow for Free Pi.
type DeviceFlowClient struct {
	httpClient *http.Client
	cfg        *config.Config
	base       string
}

// NewDeviceFlowClient creates a new device flow client.
func NewDeviceFlowClient(cfg *config.Config) *DeviceFlowClient {
	client := &http.Client{Timeout: 30 * time.Second}
	var sdkCfg config.SDKConfig
	if cfg != nil {
		sdkCfg = cfg.SDKConfig
	}
	client = util.SetProxy(&sdkCfg, client)

	return &DeviceFlowClient{
		httpClient: client,
		cfg:        cfg,
		base:       FreePiBaseURL,
	}
}

func (c *DeviceFlowClient) commonHeaders() map[string]string {
	return map[string]string{
		"Content-Type": "application/json",
		"Accept":       "application/json",
	}
}

func (c *DeviceFlowClient) doJSON(ctx context.Context, method, path string, body []byte, bearer string) (int, []byte, error) {
	req, err := http.NewRequestWithContext(ctx, method, c.base+path, strings.NewReader(string(body)))
	if err != nil {
		return 0, nil, fmt.Errorf("freepi: failed to create %s %s request: %w", method, path, err)
	}
	for k, v := range c.commonHeaders() {
		req.Header.Set(k, v)
	}
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return 0, nil, fmt.Errorf("freepi: %s %s failed: %w", method, path, err)
	}
	defer func() {
		if errClose := resp.Body.Close(); errClose != nil {
			log.Errorf("freepi %s %s: close body error: %v", method, path, errClose)
		}
	}()

	bodyBytes, err := io.ReadAll(resp.Body)
	if err != nil {
		return resp.StatusCode, nil, fmt.Errorf("freepi: failed to read %s %s response: %w", method, path, err)
	}
	return resp.StatusCode, bodyBytes, nil
}

// RequestDeviceCode initiates the device flow by requesting a device/user
// code from Free Pi (POST /auth/github/device).
func (c *DeviceFlowClient) RequestDeviceCode(ctx context.Context) (*DeviceCodeResponse, error) {
	status, body, err := c.doJSON(ctx, http.MethodPost, "/auth/github/device", []byte("{}"), "")
	if err != nil {
		return nil, err
	}
	if status != http.StatusOK {
		return nil, fmt.Errorf("freepi: device flow start failed with status %d: %s", status, string(body))
	}

	var deviceCode DeviceCodeResponse
	if err = json.Unmarshal(body, &deviceCode); err != nil {
		return nil, fmt.Errorf("freepi: failed to parse device code response: %w", err)
	}
	if deviceCode.SessionID == "" {
		return nil, fmt.Errorf("freepi: device code response missing session_id")
	}
	return &deviceCode, nil
}

// SubmitConsent submits consent for a device session (POST /auth/consent).
// Must be called before the first token poll, or the poll answers
// consent_required.
func (c *DeviceFlowClient) SubmitConsent(ctx context.Context, sessionID string) error {
	payload, err := json.Marshal(map[string]string{
		"session_id":      sessionID,
		"consent_version": freePiConsentVersion,
	})
	if err != nil {
		return fmt.Errorf("freepi: failed to marshal consent request: %w", err)
	}

	status, body, err := c.doJSON(ctx, http.MethodPost, "/auth/consent", payload, "")
	if err != nil {
		return err
	}
	if status != http.StatusOK {
		return fmt.Errorf("freepi: consent submission failed with status %d: %s", status, string(body))
	}
	return nil
}

// freePiTokenPollResponse covers every shape POST /auth/token can answer with.
type freePiTokenPollResponse struct {
	Token      string `json:"token"`
	Status     string `json:"status"`
	RetryAfter int    `json:"retry_after"`
	Code       string `json:"code"`
	Message    string `json:"message"`
}

// PollForToken polls POST /auth/token until the user authorizes, is denied,
// or the device code expires.
func (c *DeviceFlowClient) PollForToken(ctx context.Context, deviceCode *DeviceCodeResponse) (*FreePiTokenData, error) {
	if deviceCode == nil {
		return nil, fmt.Errorf("freepi: device code is nil")
	}

	interval := time.Duration(deviceCode.Interval) * time.Second
	if interval < defaultPollInterval {
		interval = defaultPollInterval
	}

	deadline := time.Now().Add(maxPollDuration)
	if deviceCode.ExpiresIn > 0 {
		codeDeadline := time.Now().Add(time.Duration(deviceCode.ExpiresIn) * time.Second)
		if codeDeadline.Before(deadline) {
			deadline = codeDeadline
		}
	}

	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return nil, fmt.Errorf("freepi: context cancelled: %w", ctx.Err())
		case <-ticker.C:
			if time.Now().After(deadline) {
				return nil, fmt.Errorf("freepi: device code expired")
			}

			token, pollErr, shouldContinue, retryAfter := c.pollOnce(ctx, deviceCode.SessionID)
			if token != nil {
				return token, nil
			}
			if !shouldContinue {
				return nil, pollErr
			}
			if retryAfter > 0 && time.Duration(retryAfter)*time.Second != interval {
				interval = time.Duration(retryAfter) * time.Second
				ticker.Reset(interval)
			}
			// Continue polling.
		}
	}
}

// pollOnce issues a single POST /auth/token poll.
// Returns (token, error, shouldContinue, retryAfterSeconds).
func (c *DeviceFlowClient) pollOnce(ctx context.Context, sessionID string) (*FreePiTokenData, error, bool, int) {
	payload, err := json.Marshal(map[string]string{"session_id": sessionID})
	if err != nil {
		return nil, fmt.Errorf("freepi: failed to marshal token poll request: %w", err), false, 0
	}

	status, body, err := c.doJSON(ctx, http.MethodPost, "/auth/token", payload, "")
	if err != nil {
		return nil, err, false, 0
	}

	var resp freePiTokenPollResponse
	if errUnmarshal := json.Unmarshal(body, &resp); errUnmarshal != nil {
		return nil, fmt.Errorf("freepi: failed to parse token poll response: %w", errUnmarshal), false, 0
	}

	if status == http.StatusOK && resp.Token != "" {
		return &FreePiTokenData{AccessToken: resp.Token, TokenType: "Bearer"}, nil, false, 0
	}

	switch {
	case status == http.StatusGone || resp.Message == "expired_token":
		return nil, fmt.Errorf("freepi: device code expired"), false, 0
	case status == http.StatusForbidden && resp.Code == "denied":
		return nil, fmt.Errorf("freepi: access denied by user"), false, 0
	case resp.Status == "pending":
		return nil, nil, true, resp.RetryAfter
	case resp.Code == "consent_required":
		return nil, fmt.Errorf("freepi: consent_required: approve consent on the GitHub page"), false, 0
	default:
		msg := resp.Message
		if msg == "" {
			msg = fmt.Sprintf("HTTP %d", status)
		}
		return nil, fmt.Errorf("freepi: token poll failed: %s", msg), false, 0
	}
}

// freePiProfile covers the GET /me fields used for the account label.
type freePiProfile struct {
	Name  string `json:"name"`
	Email string `json:"email"`
	Login string `json:"login"`
}

// FetchLogin fetches GET /me and returns the best available label
// (name, then email, then login), or "" if the lookup fails — label lookup
// failure must never fail the overall login.
func (c *DeviceFlowClient) FetchLogin(ctx context.Context, bearer string) string {
	status, body, err := c.doJSON(ctx, http.MethodGet, "/me", nil, bearer)
	if err != nil || status != http.StatusOK {
		return ""
	}

	var profile freePiProfile
	if errUnmarshal := json.Unmarshal(body, &profile); errUnmarshal != nil {
		return ""
	}

	switch {
	case profile.Name != "":
		return profile.Name
	case profile.Email != "":
		return profile.Email
	case profile.Login != "":
		return profile.Login
	default:
		return ""
	}
}
