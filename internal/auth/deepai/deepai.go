// Package deepai implements the DeepAI Code desktop-app protocol: browser
// sign-in (PKCE), the authenticated model catalog, per-account check-in and
// machine fingerprints.
//
// Upstream is OpenAI-compatible:
//
//	POST https://api.deepai.org/deepai_code/chat/completions
//	POST https://api.deepai.org/deepai_code/responses   (api=openai-responses models)
//	GET  https://api.deepai.org/deepai_code/models
//	GET  https://api.deepai.org/deepai_code/theos
//	GET  https://api.deepai.org/deepai_code/desktop_auth/...
//	POST https://api.deepai.org/deepai_code/desktop_auth/exchange/
//
// Requests carry the desktop lane headers (X-DeepAI-Code-Theos/-Instance/
// -Machine) plus the account API key in Api-Key.
package deepai

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/shinmentakezo07/shinway/v7/internal/util"
	"github.com/shinmentakezo07/shinway/v7/sdk/config"
	"github.com/shinmentakezo07/shinway/v7/sdk/proxyutil"
)

const (
	// BaseURL is the production DeepAI origin.
	BaseURL = "https://api.deepai.org"
	// CodeBasePath is the desktop-code API prefix.
	CodeBasePath = "/deepai_code"
	// LaneVersion matches DeepAI Code 0.3.52+ (lane 8).
	LaneVersion = "8"
	// AppVersion is the client version reported in the check-in beacon.
	AppVersion = "0.3.53"
	// DefaultModel is used when the catalog cannot be read.
	DefaultModel = "glm-5.3-flash"

	// HeaderKey carries the account API key.
	HeaderKey = "Api-Key"
	// HeaderLane carries the Theos lane version.
	HeaderLane = "X-DeepAI-Code-Theos"
	// HeaderInstance carries the process instance id.
	HeaderInstance = "X-DeepAI-Code-Instance"
	// HeaderMachine carries the account machine fingerprint.
	HeaderMachine = "X-DeepAI-Code-Machine"
	// HeaderCheckIn carries the last check-in nonce on /theos.
	HeaderCheckIn = "X-DeepAI-Code-Check-In"
	// HeaderBeacon carries the check-in heartbeat on /theos.
	HeaderBeacon = "X-DeepAI-Code-Beacon"
	// HeaderProof carries the lane attestation proof.
	HeaderProof = "X-DeepAI-Code-Proof"

	// PathModels is the model catalog path.
	PathModels = CodeBasePath + "/models"
	// PathTheos is the quota/check-in path.
	PathTheos = CodeBasePath + "/theos"
	// PathSignIn is the desktop browser sign-in path.
	PathSignIn = CodeBasePath + "/desktop_auth/"
	// PathExchange is the sign-in code exchange path.
	PathExchange = CodeBasePath + "/desktop_auth/exchange/"
	// PathWebSearch is the web-search path.
	PathWebSearch = CodeBasePath + "/web_search"
	// PathFindService is the service-recommendation path.
	PathFindService = CodeBasePath + "/find_service"
	// PathUsageSummary is the subscription/usage path (root, outside CodeBasePath).
	PathUsageSummary = "/get_usage_summary"
	// PathSpeechToText is the audio transcription path (root, outside CodeBasePath).
	PathSpeechToText = "/speech_to_text"

	pkceVerifierBytes = 32
	catalogTimeout    = 15 * time.Second
)

var processStartedAt = time.Now()

// Model is one catalog entry returned by /deepai_code/models.
type Model struct {
	ID              string            `json:"id"`
	Name            string            `json:"name"`
	Reasoning       bool              `json:"reasoning"`
	Input           []string          `json:"input"`
	ContextWindow   int               `json:"contextWindow"`
	MaxTokens       int               `json:"maxTokens"`
	Premier         bool              `json:"premier,omitempty"`
	API             string            `json:"api,omitempty"`
	TheosPerRequest string            `json:"theosPerRequest,omitempty"`
	TheosPerSecond  map[string]string `json:"theosPerSecond,omitempty"`
}

// Credentials is the result of a browser sign-in exchange.
type Credentials struct {
	APIKey   string `json:"api_key"`
	Username string `json:"username"`
	IsPro    bool   `json:"is_pro"`
}

// CheckIn is the challenge returned by /theos.
type CheckIn struct {
	Nonce   string `json:"nonce"`
	Seconds int    `json:"seconds"`
}

// Valid reports whether the challenge can be echoed upstream.
func (c *CheckIn) Valid() bool {
	if c == nil || c.Seconds <= 0 || len(c.Nonce) != 32 {
		return false
	}
	for _, r := range c.Nonce {
		if (r < '0' || r > '9') && (r < 'a' || r > 'f') {
			return false
		}
	}
	return true
}

// TheosResponse is the parsed /theos payload.
type TheosResponse struct {
	Enabled     bool     `json:"enabled"`
	Balance     string   `json:"balance,omitempty"`
	Granted     string   `json:"granted,omitempty"`
	RefreshAt   string   `json:"refresh_at,omitempty"`
	LaneVersion int      `json:"lane_version,omitempty"`
	CheckIn     *CheckIn `json:"check_in,omitempty"`
}

// Client talks to DeepAI upstream.
type Client struct {
	HTTP  *http.Client
	Proxy string
}

// NewClient builds a client optionally bound to a proxy.
func NewClient(cfg *config.Config, proxyURL string) *Client {
	client := &http.Client{Timeout: catalogTimeout}
	if strings.TrimSpace(proxyURL) != "" {
		if transport, _, errTransport := proxyutil.BuildHTTPTransport(proxyURL); errTransport == nil && transport != nil {
			client.Transport = transport
		}
	} else if cfg != nil {
		sdkCfg := cfg.SDKConfig
		util.SetProxy(&sdkCfg, client)
	}
	return &Client{HTTP: client, Proxy: proxyURL}
}

// NewClientFromConfig builds a client using the global proxy configuration.
func NewClientFromConfig(cfg *config.Config) *Client { return NewClient(cfg, "") }

// PKCEChallenge returns base64url(sha256(verifier)) without padding.
func PKCEChallenge(verifier string) string {
	sum := sha256.Sum256([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

// NewPKCE returns a verifier/challenge pair.
func NewPKCE() (string, string, error) {
	buf := make([]byte, pkceVerifierBytes)
	if _, err := rand.Read(buf); err != nil {
		return "", "", fmt.Errorf("deepai: pkce random: %w", err)
	}
	verifier := base64.RawURLEncoding.EncodeToString(buf)
	return verifier, PKCEChallenge(verifier), nil
}

// SignInURL builds the desktop sign-in URL for the local callback listener.
func SignInURL(state string, port int, challenge string) string {
	values := url.Values{}
	values.Set("state", state)
	values.Set("port", fmt.Sprintf("%d", port))
	if challenge != "" {
		values.Set("code_challenge", challenge)
		values.Set("code_challenge_method", "S256")
	}
	return BaseURL + PathSignIn + "?" + values.Encode()
}

// ExchangeCode trades a desktop_auth code for an API key.
func (c *Client) ExchangeCode(ctx context.Context, code, verifier string) (*Credentials, error) {
	payload := map[string]string{"code": code}
	if verifier != "" {
		payload["code_verifier"] = verifier
	}
	body, _ := json.Marshal(payload)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, BaseURL+PathExchange, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := c.do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	respBody, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode/100 != 2 {
		return nil, &HTTPError{Op: "deepai sign-in exchange", Status: resp.StatusCode, Body: respBody}
	}
	var out struct {
		APIKey   string `json:"api_key"`
		Username string `json:"username"`
		IsPro    bool   `json:"is_pro"`
	}
	if err := json.Unmarshal(respBody, &out); err != nil {
		return nil, fmt.Errorf("deepai: decode exchange response: %w", err)
	}
	if strings.TrimSpace(out.APIKey) == "" || strings.ContainsAny(out.APIKey, "\r\n") {
		return nil, fmt.Errorf("deepai: exchange response has no valid API key")
	}
	return &Credentials{APIKey: out.APIKey, Username: out.Username, IsPro: out.IsPro}, nil
}

// FetchModels reads the authenticated model catalog.
func (c *Client) FetchModels(ctx context.Context, apiKey, machineID, instance string) ([]Model, string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, BaseURL+PathModels, nil)
	if err != nil {
		return nil, "", err
	}
	c.applyHeaders(req, apiKey, machineID, instance)
	resp, err := c.do(req)
	if err != nil {
		return nil, "", err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return nil, "", err
	}
	if resp.StatusCode/100 != 2 {
		return nil, "", &HTTPError{Op: "deepai model catalog", Status: resp.StatusCode, Body: body}
	}
	var payload struct {
		Models  []Model `json:"models"`
		Default string  `json:"default"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, "", fmt.Errorf("deepai: decode model catalog: %w", err)
	}
	models := make([]Model, 0, len(payload.Models))
	seen := make(map[string]struct{}, len(payload.Models))
	for _, model := range payload.Models {
		id := strings.TrimSpace(model.ID)
		if id == "" {
			continue
		}
		if _, exists := seen[id]; exists {
			continue
		}
		seen[id] = struct{}{}
		if len(model.Input) == 0 {
			model.Input = []string{"text"}
		}
		model.ID = id
		models = append(models, model)
	}
	if len(models) == 0 {
		return nil, "", fmt.Errorf("deepai: upstream model catalog is empty")
	}
	def := strings.TrimSpace(payload.Default)
	if def == "" {
		def = models[0].ID
	}
	return models, def, nil
}

// CheckIn calls /theos, echoing nonce when present, and returns the parsed
// response. Even a 403 response may carry a fresh challenge.
func (c *Client) CheckIn(ctx context.Context, apiKey, machineID, instance, nonce, lane, proof string) (*TheosResponse, []byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, BaseURL+PathTheos, nil)
	if err != nil {
		return nil, nil, err
	}
	c.applyHeadersLane(req, apiKey, machineID, instance, lane)
	if nonce != "" {
		req.Header.Set(HeaderCheckIn, nonce)
	}
	if proof != "" {
		req.Header.Set(HeaderProof, proof)
	}
	req.Header.Set(HeaderBeacon, fmt.Sprintf("v=%s;up=%d;pi=0", AppVersion, int(time.Since(processStartedAt).Seconds())))
	resp, err := c.do(req)
	if err != nil {
		return nil, nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return nil, nil, err
	}
	var out TheosResponse
	_ = json.Unmarshal(body, &out)
	if resp.StatusCode/100 != 2 {
		return &out, body, &HTTPError{Op: "deepai theos", Status: resp.StatusCode, Body: body}
	}
	return &out, body, nil
}

func (c *Client) applyHeaders(req *http.Request, apiKey, machineID, instance string) {
	c.applyHeadersLane(req, apiKey, machineID, instance, "")
}

// applyHeadersLane sets the common DeepAI headers; an empty lane falls back
// to the compile-time LaneVersion.
func (c *Client) applyHeadersLane(req *http.Request, apiKey, machineID, instance, lane string) {
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "node")
	req.Header.Set("Accept", "*/*")
	req.Header.Set("Accept-Language", "*")
	req.Header.Set("Sec-Fetch-Mode", "cors")
	if lane == "" {
		lane = LaneVersion
	}
	req.Header.Set(HeaderLane, lane)
	if strings.TrimSpace(instance) != "" {
		req.Header.Set(HeaderInstance, instance)
	}
	if fp := MachineFingerprint(machineID); fp != "" {
		req.Header.Set(HeaderMachine, fp)
	}
	if strings.TrimSpace(apiKey) != "" {
		req.Header.Set(HeaderKey, apiKey)
	}
}

func (c *Client) do(req *http.Request) (*http.Response, error) {
	client := c.HTTP
	if client == nil {
		client = http.DefaultClient
	}
	return client.Do(req)
}

// HTTPError is a non-2xx upstream response.
type HTTPError struct {
	Op     string
	Status int
	Body   []byte
}

func (e *HTTPError) Error() string {
	return fmt.Sprintf("deepai %s: status %d: %s", e.Op, e.Status, strings.TrimSpace(string(e.Body)))
}

// HTTPStatus returns the upstream status code when err is an HTTPError.
func HTTPStatus(err error) (int, bool) {
	if e, ok := err.(*HTTPError); ok {
		return e.Status, true
	}
	return 0, false
}

// NewInstanceID returns a process-scoped 16-byte random hex instance id.
func NewInstanceID() string {
	var buf [16]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return ""
	}
	return hex.EncodeToString(buf[:])
}

// NewMachineID returns a fresh random UUID used as the per-account machine id.
func NewMachineID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return ""
	}
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

// MachineFingerprint hashes the raw machine id with sha256.
func MachineFingerprint(raw string) string {
	raw = strings.ToLower(strings.TrimSpace(raw))
	if raw == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:])
}

var (
	hostMachineOnce sync.Once
	hostMachineID   string
)

// HostMachineID returns this host's stable machine id. DEEPAI_MACHINE_ID
// overrides detection; otherwise /etc/machine-id (or the dbus fallback) is used.
func HostMachineID() string {
	hostMachineOnce.Do(func() {
		if raw := strings.TrimSpace(os.Getenv("DEEPAI_MACHINE_ID")); raw != "" {
			hostMachineID = raw
			return
		}
		for _, path := range []string{"/etc/machine-id", "/var/lib/dbus/machine-id"} {
			data, err := os.ReadFile(path)
			if err != nil {
				continue
			}
			id := strings.ToLower(strings.TrimSpace(string(data)))
			if len(id) == 32 && strings.Trim(id, "0") != "" {
				hostMachineID = id
				return
			}
		}
	})
	return hostMachineID
}

// RandomToken returns n bytes of crypto randomness as hex.
func RandomToken(n int) string {
	buf := make([]byte, n)
	if _, err := rand.Read(buf); err != nil {
		return ""
	}
	return hex.EncodeToString(buf)
}
