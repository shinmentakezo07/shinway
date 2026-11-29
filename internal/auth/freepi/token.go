// Package freepi provides authentication and token management functionality
// for Free Pi services. It handles the GitHub-device-flow login used by
// free-pi-cli (POST /auth/github/device -> /auth/consent -> poll /auth/token)
// and stores the resulting bearer JWT for use against the Free Pi API.
package freepi

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

	"github.com/shinmentakezo07/shinway/v7/internal/misc"
)

// FreePiTokenStorage stores the bearer token used to authenticate against
// the Free Pi API. Unlike Kimi's RFC 8628 device flow, Free Pi's
// POST /auth/token response carries only a bare JWT: no refresh_token,
// token_type, or expires_in field. There is no refresh endpoint, so this
// storage has no RefreshToken/Expired/NeedsRefresh methods (TokenStorage
// only requires SaveTokenToFile; see internal/auth/models.go).
type FreePiTokenStorage struct {
	// AccessToken is the bearer JWT returned by POST /auth/token.
	AccessToken string `json:"access_token"`
	// TokenType is always "Bearer" for Free Pi.
	TokenType string `json:"token_type"`
	// Login is the GitHub login/name/email used to label the account.
	Login string `json:"login,omitempty"`
	// Type indicates the authentication provider type, always "freepi" for this storage.
	Type string `json:"type"`

	// Metadata holds arbitrary key-value pairs injected via hooks.
	// It is not exported to JSON directly to allow flattening during serialization.
	Metadata map[string]any `json:"-"`
}

// SetMetadata allows external callers to inject metadata into the storage before saving.
func (ts *FreePiTokenStorage) SetMetadata(meta map[string]any) {
	ts.Metadata = meta
}

// FreePiTokenData holds the raw token response from Free Pi's POST /auth/token.
type FreePiTokenData struct {
	// AccessToken is the bearer JWT.
	AccessToken string `json:"access_token"`
	// TokenType is always "Bearer".
	TokenType string `json:"token_type"`
}

// FreePiAuthBundle bundles authentication data for storage.
type FreePiAuthBundle struct {
	// TokenData contains the bearer token.
	TokenData *FreePiTokenData
	// Login is the GitHub login/name/email used to label the account, from GET /me.
	Login string
}

// DeviceCodeResponse represents Free Pi's POST /auth/github/device response,
// after the gateway has also submitted POST /auth/consent on its behalf.
type DeviceCodeResponse struct {
	// SessionID identifies this device-flow attempt; sent back on every poll.
	SessionID string `json:"session_id"`
	// UserCode is the short code the user enters on the verification page.
	UserCode string `json:"user_code"`
	// VerificationURI is the GitHub device-login page.
	VerificationURI string `json:"verification_uri"`
	// VerificationURIComplete, when present, embeds the code so no manual entry is needed.
	VerificationURIComplete string `json:"verification_uri_complete"`
	// Interval is the minimum seconds between polls.
	Interval int `json:"interval"`
	// ExpiresIn is how long the device code remains valid, in seconds.
	ExpiresIn int `json:"expires_in"`
}

// SaveTokenToFile serializes the Free Pi token storage to a JSON file.
func (ts *FreePiTokenStorage) SaveTokenToFile(authFilePath string) error {
	misc.LogSavingCredentials(authFilePath)
	if ts.Type == "" {
		ts.Type = "freepi"
	}
	if ts.TokenType == "" {
		ts.TokenType = "Bearer"
	}

	if err := os.MkdirAll(filepath.Dir(authFilePath), 0o700); err != nil {
		return fmt.Errorf("freepi: failed to create auth directory: %w", err)
	}

	f, err := os.Create(authFilePath)
	if err != nil {
		return fmt.Errorf("freepi: failed to create token file: %w", err)
	}
	defer func() { _ = f.Close() }()

	data, errMerge := misc.MergeMetadata(ts, ts.Metadata)
	if errMerge != nil {
		return fmt.Errorf("freepi: failed to merge metadata: %w", errMerge)
	}

	encoder := json.NewEncoder(f)
	encoder.SetIndent("", "  ")
	if err = encoder.Encode(data); err != nil {
		return fmt.Errorf("freepi: failed to write token file: %w", err)
	}

	return nil
}
