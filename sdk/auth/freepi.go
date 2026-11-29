package auth

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/shinmentakezo07/shinway/v7/internal/auth/freepi"
	"github.com/shinmentakezo07/shinway/v7/internal/browser"
	"github.com/shinmentakezo07/shinway/v7/internal/config"
	coreauth "github.com/shinmentakezo07/shinway/v7/sdk/shinway/auth"
	log "github.com/sirupsen/logrus"
)

// FreePiAuthenticator implements the GitHub-device-flow login for Free Pi.
type FreePiAuthenticator struct{}

// NewFreePiAuthenticator constructs a new Free Pi authenticator.
func NewFreePiAuthenticator() Authenticator {
	return &FreePiAuthenticator{}
}

// Provider returns the provider key for Free Pi.
func (FreePiAuthenticator) Provider() string {
	return "freepi"
}

// RefreshLead returns nil: Free Pi's token poll returns a bare JWT with no
// refresh_token, token_type, or expires_in field, and there is no refresh
// endpoint, so no proactive refresh is scheduled.
func (FreePiAuthenticator) RefreshLead() *time.Duration {
	return nil
}

// Login initiates the Free Pi GitHub device flow authentication.
func (a FreePiAuthenticator) Login(ctx context.Context, cfg *config.Config, opts *LoginOptions) (*coreauth.Auth, error) {
	if cfg == nil {
		return nil, fmt.Errorf("shinway auth: configuration is required")
	}
	if opts == nil {
		opts = &LoginOptions{}
	}

	authSvc := freepi.NewFreePiAuth(cfg)

	// Start the device flow (device code + consent).
	fmt.Println("Starting Free Pi authentication...")
	deviceCode, err := authSvc.StartDeviceFlow(ctx)
	if err != nil {
		return nil, fmt.Errorf("freepi: failed to start device flow: %w", err)
	}

	// Display the verification URL.
	verificationURL := deviceCode.VerificationURIComplete
	if verificationURL == "" {
		verificationURL = deviceCode.VerificationURI
	}

	fmt.Printf("\nTo authenticate, please visit:\n%s\n\n", verificationURL)
	if deviceCode.UserCode != "" {
		fmt.Printf("User code: %s\n\n", deviceCode.UserCode)
	}

	// Try to open the browser automatically.
	if !opts.NoBrowser {
		if browser.IsAvailable() {
			if errOpen := browser.OpenURL(verificationURL); errOpen != nil {
				log.Warnf("Failed to open browser automatically: %v", errOpen)
			} else {
				fmt.Println("Browser opened automatically.")
			}
		}
	}

	fmt.Println("Waiting for authorization...")
	if deviceCode.ExpiresIn > 0 {
		fmt.Printf("(This will timeout in %d seconds if not authorized)\n", deviceCode.ExpiresIn)
	}

	// Wait for user authorization.
	authBundle, err := authSvc.WaitForAuthorization(ctx, deviceCode)
	if err != nil {
		return nil, fmt.Errorf("freepi: %w", err)
	}

	// Create the token storage.
	tokenStorage := authSvc.CreateTokenStorage(authBundle)

	// Build metadata with token information. No refresh_token/expires_in:
	// Free Pi's /auth/token response is a bare JWT.
	metadata := map[string]any{
		"type":         "freepi",
		"access_token": authBundle.TokenData.AccessToken,
		"token_type":   authBundle.TokenData.TokenType,
		"timestamp":    time.Now().UnixMilli(),
	}

	label := "Free Pi User"
	if strings.TrimSpace(authBundle.Login) != "" {
		label = strings.TrimSpace(authBundle.Login)
	}

	// Generate a unique filename.
	fileName := fmt.Sprintf("freepi-%d.json", time.Now().UnixMilli())

	fmt.Println("\nFree Pi authentication successful!")

	return &coreauth.Auth{
		ID:       fileName,
		Provider: a.Provider(),
		FileName: fileName,
		Label:    label,
		Storage:  tokenStorage,
		Metadata: metadata,
	}, nil
}
