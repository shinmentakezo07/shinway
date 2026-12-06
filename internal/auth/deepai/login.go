package deepai

import (
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

// LoginTTL bounds a browser sign-in session.
const LoginTTL = 10 * time.Minute

// LoginSession owns the loopback listener that receives the desktop_auth
// callback and exchanges the one-time code for an API key.
type LoginSession struct {
	State     string
	Verifier  string
	Port      int
	challenge string
	client    *Client

	listener   net.Listener
	server     *http.Server
	once       sync.Once
	exchangeMu sync.Mutex

	resultCh chan loginResult
	doneCh   chan struct{}
}

type loginResult struct {
	creds *Credentials
	err   error
}

// StartBrowserLogin creates a PKCE pair and a loopback listener on
// 127.0.0.1, returning a session whose URL can be opened in the browser.
func StartBrowserLogin(cfgClient *Client) (*LoginSession, error) {
	verifier, challenge, err := NewPKCE()
	if err != nil {
		return nil, err
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, fmt.Errorf("deepai: start callback listener: %w", err)
	}
	session := &LoginSession{
		State:     RandomToken(32),
		Verifier:  verifier,
		challenge: challenge,
		client:    cfgClient,
		Port:      listener.Addr().(*net.TCPAddr).Port,
		listener:  listener,
		resultCh:  make(chan loginResult, 1),
		doneCh:    make(chan struct{}),
	}
	session.server = &http.Server{
		Handler:           http.HandlerFunc(session.handleCallback),
		ReadHeaderTimeout: 10 * time.Second,
	}
	go func() {
		_ = session.server.Serve(listener)
	}()
	go session.expire()
	return session, nil
}

// challenge is stored for URL construction.
func (s *LoginSession) Challenge() string { return s.challenge }

// URL returns the upstream sign-in URL for this session.
func (s *LoginSession) URL() string {
	if s == nil {
		return ""
	}
	return SignInURL(s.State, s.Port, s.challenge)
}

func (s *LoginSession) handleCallback(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	state := r.URL.Query().Get("state")
	code := r.URL.Query().Get("code")
	if code == "" || len(code) > 4096 || subtle.ConstantTimeCompare([]byte(state), []byte(s.State)) != 1 {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte("Invalid sign-in callback."))
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	if _, err := s.exchangeCode(ctx, code); err != nil {
		w.WriteHeader(http.StatusBadGateway)
		_, _ = w.Write([]byte("Sign-in failed. Return to the console and try again."))
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write([]byte("<h2>Signed in to DeepAI Code</h2><p>You can close this tab and return to the console.</p>"))
}

func (s *LoginSession) exchangeCode(ctx context.Context, code string) (*Credentials, error) {
	s.exchangeMu.Lock()
	defer s.exchangeMu.Unlock()
	select {
	case <-s.doneCh:
		return nil, errors.New("deepai: sign-in session is no longer pending")
	default:
	}
	client := s.client
	if client == nil {
		client = NewClient(nil, "")
	}
	creds, err := client.ExchangeCode(ctx, code, s.Verifier)
	if err != nil {
		s.setResult(nil, err)
		return nil, err
	}
	s.setResult(creds, nil)
	return creds, nil
}

func (s *LoginSession) setResult(creds *Credentials, err error) {
	s.once.Do(func() {
		s.resultCh <- loginResult{creds: creds, err: err}
		close(s.doneCh)
	})
}

// Wait blocks until the callback exchanges the code or ctx is cancelled.
func (s *LoginSession) Wait(ctx context.Context) (*Credentials, error) {
	select {
	case result := <-s.resultCh:
		return result.creds, result.err
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-time.After(LoginTTL):
		return nil, errors.New("deepai: sign-in timed out")
	}
}

// Close shuts down the loopback listener. Safe to call multiple times.
func (s *LoginSession) Close() {
	if s == nil {
		return
	}
	if s.server != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = s.server.Shutdown(ctx)
	}
	if s.listener != nil {
		_ = s.listener.Close()
	}
}

func (s *LoginSession) expire() {
	timer := time.NewTimer(LoginTTL)
	defer timer.Stop()
	select {
	case <-timer.C:
		s.setResult(nil, errors.New("deepai: sign-in expired"))
	case <-s.doneCh:
	}
}

// SubmitCallback completes the sign-in from a pasted callback URL instead of
// the loopback listener, for deployments where the browser cannot reach this
// process. On exchange failure the session is failed as well, matching the
// listener path.
func (s *LoginSession) SubmitCallback(rawURL string) error {
	if s == nil {
		return errors.New("deepai: no sign-in session")
	}
	select {
	case <-s.doneCh:
		return errors.New("deepai: sign-in session is no longer pending")
	default:
	}
	code, cbState, ok := ParseCallbackURL(rawURL)
	if !ok || code == "" || len(code) > 4096 {
		return errors.New("deepai: invalid callback URL")
	}
	if subtle.ConstantTimeCompare([]byte(cbState), []byte(s.State)) != 1 {
		return errors.New("deepai: callback state mismatch")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	if _, err := s.exchangeCode(ctx, code); err != nil {
		return fmt.Errorf("deepai: exchange pasted callback: %w", err)
	}
	return nil
}

// ParseCallbackURL extracts code/state from a pasted callback URL or query
// string, for deployments where the loopback listener is unreachable.
func ParseCallbackURL(raw string) (code, state string, ok bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", "", false
	}
	if strings.Contains(raw, "://") {
		u, err := url.Parse(raw)
		if err != nil || u.Host == "" {
			return "", "", false
		}
		q := u.Query()
		return q.Get("code"), q.Get("state"), q.Get("code") != ""
	}
	if strings.Contains(raw, "=") {
		values, err := url.ParseQuery(strings.TrimPrefix(raw, "?"))
		if err != nil {
			return "", "", false
		}
		return values.Get("code"), values.Get("state"), values.Get("code") != ""
	}
	return "", "", false
}
