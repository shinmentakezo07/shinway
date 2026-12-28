package freepi

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"runtime"
	"strings"
	"time"

	log "github.com/sirupsen/logrus"
)

const (
	// signinExpHeader opts the caller into the browser connect flow.
	signinExpHeader = "x-freepi-signin-exp"
	// connectPollInterval is used when /auth/connect/start omits an interval.
	connectPollInterval = 5 * time.Second
)

// ConnectFlow is the browser sign-in session returned by POST /auth/connect/start.
// The user opens ConnectURL and confirms ConfirmCode; no GitHub device code is
// typed by hand. The token is then polled from POST /auth/connect/poll.
type ConnectFlow struct {
	SessionID   string `json:"session_id"`
	PollSecret  string `json:"poll_secret"`
	Token       string `json:"token"`
	ConfirmCode string `json:"confirm_code"`
	ConnectURL  string `json:"connect_url"`
	ExpiresIn   int    `json:"expires_in"`
	Interval    int    `json:"interval"`
}

// StartConnectFlow starts the browser sign-in flow, the default login method of
// free-pi-cli >= 0.6.28 (POST /auth/connect/start).
func (a *FreePiAuth) StartConnectFlow(ctx context.Context) (*ConnectFlow, error) {
	if a.deviceClient != nil {
		EnsureClientVersion(ctx, a.deviceClient.httpClient)
	}
	payload, err := json.Marshal(map[string]any{
		"consent_version": freePiConsentVersion,
		"client": map[string]string{
			"os":          runtime.GOOS,
			"cli_version": ClientVersion(),
		},
	})
	if err != nil {
		return nil, fmt.Errorf("freepi: failed to marshal connect request: %w", err)
	}
	status, body, err := a.deviceClient.doJSONWithHeaders(ctx, http.MethodPost, "/auth/connect/start", payload, map[string]string{signinExpHeader: "1"}, "")
	if err != nil {
		return nil, err
	}
	if status != http.StatusOK {
		return nil, fmt.Errorf("freepi: browser sign-in start failed with status %d: %s", status, string(body))
	}
	var flow ConnectFlow
	if err = json.Unmarshal(body, &flow); err != nil {
		return nil, fmt.Errorf("freepi: failed to parse connect start response: %w", err)
	}
	if strings.TrimSpace(flow.SessionID) == "" {
		return nil, fmt.Errorf("freepi: connect response missing session_id")
	}
	if strings.TrimSpace(flow.ConnectURL) == "" {
		return nil, fmt.Errorf("freepi: connect response missing connect_url")
	}
	return &flow, nil
}

// WaitForConnectAuthorization polls POST /auth/connect/poll until the browser
// sign-in completes, is denied, or the session expires.
func (a *FreePiAuth) WaitForConnectAuthorization(ctx context.Context, flow *ConnectFlow) (*FreePiAuthBundle, error) {
	if flow == nil {
		return nil, fmt.Errorf("freepi: connect flow is nil")
	}
	tokenData, err := a.deviceClient.pollConnectForToken(ctx, flow)
	if err != nil {
		return nil, err
	}
	login := a.deviceClient.FetchLogin(ctx, tokenData.AccessToken)
	return &FreePiAuthBundle{TokenData: tokenData, Login: login}, nil
}

func (c *DeviceFlowClient) pollConnectForToken(ctx context.Context, flow *ConnectFlow) (*FreePiTokenData, error) {
	interval := time.Duration(flow.Interval) * time.Second
	if interval < connectPollInterval {
		interval = connectPollInterval
	}
	deadline := time.Now().Add(maxPollDuration)
	if flow.ExpiresIn > 0 {
		codeDeadline := time.Now().Add(time.Duration(flow.ExpiresIn) * time.Second)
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
				return nil, fmt.Errorf("freepi: browser sign-in expired")
			}
			token, pollErr, shouldContinue, retryAfter := c.pollConnectOnce(ctx, flow)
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
		}
	}
}

func (c *DeviceFlowClient) pollConnectOnce(ctx context.Context, flow *ConnectFlow) (*FreePiTokenData, error, bool, int) {
	payload, err := json.Marshal(map[string]string{
		"session_id":  flow.SessionID,
		"poll_secret": flow.PollSecret,
	})
	if err != nil {
		return nil, fmt.Errorf("freepi: failed to marshal connect poll request: %w", err), false, 0
	}
	status, body, err := c.doJSON(ctx, http.MethodPost, "/auth/connect/poll", payload, "")
	if err != nil {
		return nil, err, false, 0
	}
	var resp freePiTokenPollResponse
	if errUnmarshal := json.Unmarshal(body, &resp); errUnmarshal != nil {
		return nil, fmt.Errorf("freepi: failed to parse connect poll response: %w", errUnmarshal), false, 0
	}
	if status == http.StatusOK && resp.Token != "" {
		return &FreePiTokenData{AccessToken: resp.Token, TokenType: "Bearer"}, nil, false, 0
	}
	switch {
	case status == http.StatusGone || resp.Message == "expired_token":
		return nil, fmt.Errorf("freepi: browser sign-in expired"), false, 0
	case status == http.StatusForbidden && resp.Code == "denied":
		return nil, fmt.Errorf("freepi: access denied by user"), false, 0
	case resp.Code == "consent_required":
		return nil, fmt.Errorf("freepi: consent_required: approve consent on the Free Pi page"), false, 0
	case resp.Status == "pending":
		return nil, nil, true, resp.RetryAfter
	default:
		msg := resp.Message
		if msg == "" {
			msg = fmt.Sprintf("HTTP %d", status)
		}
		return nil, fmt.Errorf("freepi: browser sign-in poll failed: %s", msg), false, 0
	}
}

// doJSONWithHeaders is doJSON plus per-request headers (e.g. the sign-in
// experiment opt-in header).
func (c *DeviceFlowClient) doJSONWithHeaders(ctx context.Context, method, path string, body []byte, headers map[string]string, bearer string) (int, []byte, error) {
	req, err := http.NewRequestWithContext(ctx, method, c.base+path, strings.NewReader(string(body)))
	if err != nil {
		return 0, nil, fmt.Errorf("freepi: failed to create %s %s request: %w", method, path, err)
	}
	for k, v := range c.commonHeaders() {
		req.Header.Set(k, v)
	}
	for k, v := range headers {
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
			log.Debugf("freepi %s %s: close body error: %v", method, path, errClose)
		}
	}()
	bodyBytes, err := io.ReadAll(resp.Body)
	if err != nil {
		return resp.StatusCode, nil, fmt.Errorf("freepi: failed to read %s %s response: %w", method, path, err)
	}
	return resp.StatusCode, bodyBytes, nil
}
