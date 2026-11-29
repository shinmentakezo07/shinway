// endpoints.go carries the auxiliary DeepAI Code upstream endpoints migrated
// from DeepAICode2API: usage summary, web search, service finder, audio
// transcription, and the shared retry/masking helpers.
package deepai

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net"
	"net/http"
	"net/textproto"
	"net/url"
	"strings"
	"time"
)

const maxJSONBytes = 8 << 20

// UsageSummary is the /get_usage_summary response.
type UsageSummary struct {
	IsPro             bool    `json:"is_pro"`
	Plan              string  `json:"plan"`
	IsAuthenticated   bool    `json:"is_authenticated"`
	CreditsRemaining  float64 `json:"credits_remaining"`
	TotalOverageCost  float64 `json:"total_overage_cost"`
	HasOverages       bool    `json:"has_overages"`
	PeriodDescription string  `json:"period_description"`
}

// UsageSummary reads the account subscription/usage summary. The upstream
// root-path request keeps the Node fetch User-Agent (applyHeaders already
// sets "node"); the desktop DeepAI-Code UA belongs only to the sponsored-slot
// renderer and would be an anomaly signal here.
func (c *Client) UsageSummary(ctx context.Context, apiKey, machineID, instance string) (*UsageSummary, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, BaseURL+PathUsageSummary, nil)
	if err != nil {
		return nil, err
	}
	c.applyHeaders(req, apiKey, machineID, instance)
	resp, err := c.do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxJSONBytes))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode/100 != 2 {
		return nil, &HTTPError{Op: "deepai usage", Status: resp.StatusCode, Body: body}
	}
	var out UsageSummary
	if err := json.Unmarshal(body, &out); err != nil {
		return nil, fmt.Errorf("deepai: decode usage response: %w", err)
	}
	return &out, nil
}

// WebSearch calls the upstream web-search capability.
func (c *Client) WebSearch(ctx context.Context, apiKey, machineID, instance string, payload []byte) ([]byte, error) {
	return c.postJSON(ctx, apiKey, machineID, instance, PathWebSearch, payload, "deepai web search")
}

// FindService calls the upstream service-recommendation capability.
func (c *Client) FindService(ctx context.Context, apiKey, machineID, instance string, payload []byte) ([]byte, error) {
	return c.postJSON(ctx, apiKey, machineID, instance, PathFindService, payload, "deepai find service")
}

func (c *Client) postJSON(ctx context.Context, apiKey, machineID, instance, path string, payload []byte, op string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, BaseURL+path, bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	c.applyHeaders(req, apiKey, machineID, instance)
	resp, err := c.do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxJSONBytes))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode/100 != 2 {
		return nil, &HTTPError{Op: op, Status: resp.StatusCode, Body: body}
	}
	return body, nil
}

// Transcribe forwards audio to the upstream speech-to-text endpoint and
// returns the recognized text. Only the Api-Key header is sent: the desktop
// client does not attach the lane/instance/machine headers on this path.
func (c *Client) Transcribe(ctx context.Context, apiKey, filename, contentType string, data []byte) (string, error) {
	if len(data) == 0 {
		return "", errors.New("deepai: empty audio content")
	}
	if len(data) > 8<<20 {
		return "", errors.New("deepai: audio exceeds 8 MB")
	}
	if filename == "" {
		filename = "rec.webm"
	}
	if contentType == "" {
		contentType = "audio/webm"
	}

	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	h := make(textproto.MIMEHeader)
	h.Set("Content-Disposition", fmt.Sprintf(`form-data; name="voiceRecording"; filename="%s"`, escapeQuotes(filename)))
	h.Set("Content-Type", contentType)
	part, err := mw.CreatePart(h)
	if err != nil {
		return "", err
	}
	if _, err := part.Write(data); err != nil {
		return "", err
	}
	if err := mw.Close(); err != nil {
		return "", err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, BaseURL+PathSpeechToText, &buf)
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", mw.FormDataContentType())
	if apiKey != "" {
		req.Header.Set(HeaderKey, apiKey)
	}
	resp, err := c.do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return "", err
	}
	if resp.StatusCode/100 != 2 {
		return "", &HTTPError{Op: "deepai transcribe", Status: resp.StatusCode, Body: body}
	}
	var out struct {
		Text string `json:"text"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		return "", fmt.Errorf("deepai: decode transcribe response: %w", err)
	}
	if strings.TrimSpace(out.Text) == "" {
		return "", errors.New("deepai: transcribe response has no text")
	}
	return strings.TrimSpace(out.Text), nil
}

// RetryAfter parses the Retry-After header (seconds) with a fallback.
// Parseable seconds are clamped to [1, 30]; a missing or non-numeric header
// (including HTTP-dates) falls back to the caller-provided duration.
func RetryAfter(resp *http.Response, fallback time.Duration) time.Duration {
	raw := strings.TrimSpace(resp.Header.Get("Retry-After"))
	if raw == "" {
		return fallback
	}
	var secs int
	if _, err := fmt.Sscanf(raw, "%d", &secs); err != nil {
		return fallback
	}
	if secs < 1 {
		secs = 1
	}
	if secs > 30 {
		secs = 30
	}
	return time.Duration(secs) * time.Second
}

// transientMarkers are known egress/network jitter error signatures. Some
// proxies answer with custom wording (e.g. "No exit node") during tunnel
// setup that is neither a net.Error nor wraps io.EOF; match by text.
var transientMarkers = []string{
	"no exit node",
	"unexpected eof",
	"tls handshake timeout",
	"connection reset",
	"connection refused",
	"broken pipe",
	"i/o timeout",
	"timeout awaiting response",
	"temporary failure in name resolution",
}

// IsTransient reports whether err is a "retry might succeed" transient failure:
// network jitter, EOF, and 5xx/408/425/429 qualify; other 4xx do not, and
// caller cancellation never does.
func IsTransient(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, context.Canceled) {
		return false
	}
	var he *HTTPError
	if errors.As(err, &he) {
		switch he.Status {
		case http.StatusRequestTimeout, http.StatusTooEarly, http.StatusTooManyRequests:
			return true
		}
		return he.Status >= 500
	}
	if errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, io.EOF) {
		return true
	}
	var netErr net.Error
	if errors.As(err, &netErr) {
		return true
	}
	msg := strings.ToLower(err.Error())
	for _, marker := range transientMarkers {
		if strings.Contains(msg, marker) {
			return true
		}
	}
	return false
}

// MaskSecret redacts a sensitive string, keeping only head and tail.
func MaskSecret(s string) string {
	if s == "" {
		return ""
	}
	if len(s) <= 10 {
		return s[:1] + "***"
	}
	return s[:6] + "..." + s[len(s)-4:]
}

// MaskProxy returns only the proxy host:port (never credentials).
func MaskProxy(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return ""
	}
	return u.Host
}

func escapeQuotes(s string) string {
	return strings.NewReplacer("\\", "\\\\", `"`, `\\"`).Replace(s)
}
