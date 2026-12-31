package executor

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"os"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	freepiauth "github.com/shinmentakezo07/shinway/v7/internal/auth/freepi"
	"github.com/shinmentakezo07/shinway/v7/internal/runtime/executor/helps"
	shinwayauth "github.com/shinmentakezo07/shinway/v7/sdk/shinway/auth"
	log "github.com/sirupsen/logrus"
	"github.com/tidwall/gjson"
)

const (
	freePiAdNextTimeout          = 5 * time.Second
	freePiAdImpressionTimeout    = 5 * time.Second
	freePiAdPixelTimeout         = 3 * time.Second
	freePiAdContextMaxChars      = 1000
	freePiAdContextMaxEncodedLen = 4096
	freePiAdLayout               = "2"
	freePiAdTriggerUserMessage   = "user_message"
	freePiAdContextOptOut        = "none"
)

// freePiTurn mirrors one CLI turn: a session id, a turn id, and the ad token
// rendered for that turn. The official CLI sends the same x-session-id and
// x-turn-id to /ads/next and to the completion, and the completion carries the
// ad's click_token as x-freepi-ad-token. A fresh turn per gateway request keeps
// concurrent API requests independent.
type freePiTurn struct {
	sessionID string
	turnID    string
	adToken   string
}

func newFreePiTurn() *freePiTurn {
	return &freePiTurn{
		sessionID: uuid.NewString(),
		turnID:    uuid.NewString(),
	}
}

type freePiAd struct {
	AdID       string `json:"ad_id"`
	ClickToken string `json:"click_token"`
	Source     string `json:"source"`
	ImpURL     string `json:"imp_url"`
}

type freePiImpressionRequest struct {
	AdID       string `json:"ad_id"`
	ClickToken string `json:"click_token"`
	ImpFired   bool   `json:"imp_fired,omitempty"`
}

type freePiAdContextPayload struct {
	User      string `json:"user,omitempty"`
	Assistant string `json:"assistant,omitempty"`
}

func (e *FreePiExecutor) freePiBaseURL() string {
	if e != nil {
		if base := strings.TrimSpace(e.baseURL); base != "" {
			return strings.TrimRight(base, "/")
		}
	}
	return freepiauth.FreePiBaseURL
}

func (e *FreePiExecutor) freePiAPIBaseURL() string {
	if e != nil {
		if base := strings.TrimSpace(e.apiBaseURL); base != "" {
			return strings.TrimRight(base, "/")
		}
	}
	return FreePiAPIBaseURL
}

// prepareFreePiAd mimics the CLI's pi-ads flow for one turn: fetch a banner ad,
// fire its Gravity pixel when present, post the impression, and keep the ad's
// click_token for the x-freepi-ad-token header. Missing ads (204/no fill) leave
// the token empty; the completion is still sent, as the CLI does.
func (e *FreePiExecutor) prepareFreePiAd(ctx context.Context, auth *shinwayauth.Auth, turn *freePiTurn, payload []byte, sourceFormat string) {
	if turn == nil {
		return
	}
	turn.adToken = ""
	contextHeader := freePiAdContext(payload, sourceFormat)
	ad := e.fetchFreePiAd(ctx, auth, turn, contextHeader)
	if ad == nil {
		return
	}
	impFired := e.fireFreePiGravityImpression(ctx, auth, ad)
	if !e.postFreePiAdImpression(ctx, auth, turn.sessionID, ad, impFired) {
		log.Debugf("freepi: ad impression not recorded (auth=%s, ad=%s)", freePiAuthID(auth), ad.AdID)
	}
	turn.adToken = ad.ClickToken
}

func (e *FreePiExecutor) fetchFreePiAd(ctx context.Context, auth *shinwayauth.Auth, turn *freePiTurn, adContext string) *freePiAd {
	token := freePiCreds(auth)
	if token == "" {
		return nil
	}
	req, errReq := http.NewRequestWithContext(ctx, http.MethodGet, e.freePiBaseURL()+"/ads/next?slot=banner", nil)
	if errReq != nil {
		log.Debugf("freepi: build ads/next request (auth=%s): %v", freePiAuthID(auth), errReq)
		return nil
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	applyFreePiFetchHeaders(req.Header)
	req.Header.Set("x-session-id", turn.sessionID)
	req.Header.Set("x-turn-id", turn.turnID)
	req.Header.Set("x-client-version", freepiauth.ClientVersion())
	req.Header.Set("x-client-os", freePiClientOS())
	req.Header.Set("x-client-arch", freePiClientArch())
	req.Header.Set("x-client-timezone", freePiClientTimezone())
	req.Header.Set("x-client-locale", freePiClientLocale())
	req.Header.Set("x-ad-layout", freePiAdLayout)
	req.Header.Set("x-ad-trigger", freePiAdTriggerUserMessage)
	if adContext != "" {
		req.Header.Set("x-ad-context", adContext)
	}
	if gravity := e.freePiGravityContextHeader(auth); gravity != "" {
		req.Header.Set("x-gravity-context", gravity)
	}

	client := helps.NewProxyAwareHTTPClient(ctx, e.cfg, auth, freePiAdNextTimeout)
	resp, errDo := client.Do(req)
	if errDo != nil {
		log.Debugf("freepi: ads/next failed (auth=%s): %v", freePiAuthID(auth), errDo)
		return nil
	}
	defer func() {
		if errClose := resp.Body.Close(); errClose != nil {
			log.Debugf("freepi: ads/next close body: %v", errClose)
		}
	}()
	if resp.StatusCode == http.StatusNoContent {
		return nil
	}
	body, errRead := io.ReadAll(resp.Body)
	if errRead != nil {
		log.Debugf("freepi: ads/next read body (auth=%s): %v", freePiAuthID(auth), errRead)
		return nil
	}
	if resp.StatusCode != http.StatusOK {
		log.Debugf("freepi: ads/next non-ok (auth=%s): status %d", freePiAuthID(auth), resp.StatusCode)
		return nil
	}
	var ad freePiAd
	if errUnmarshal := json.Unmarshal(body, &ad); errUnmarshal != nil {
		log.Debugf("freepi: ads/next decode (auth=%s): %v", freePiAuthID(auth), errUnmarshal)
		return nil
	}
	if ad.AdID == "" || ad.ClickToken == "" {
		return nil
	}
	return &ad
}

func (e *FreePiExecutor) fireFreePiGravityImpression(ctx context.Context, auth *shinwayauth.Auth, ad *freePiAd) bool {
	if ad == nil || ad.Source != "gravity" || !isFreePiGravityImpURL(ad.ImpURL) {
		return false
	}
	req, errReq := http.NewRequestWithContext(ctx, http.MethodGet, ad.ImpURL, nil)
	if errReq != nil {
		return false
	}
	applyFreePiFetchHeaders(req.Header)
	client := helps.NewProxyAwareHTTPClient(ctx, e.cfg, auth, freePiAdPixelTimeout)
	resp, errDo := client.Do(req)
	if errDo != nil {
		return false
	}
	defer func() {
		if errClose := resp.Body.Close(); errClose != nil {
			log.Debugf("freepi: gravity pixel close body: %v", errClose)
		}
	}()
	_, _ = io.Copy(io.Discard, resp.Body)
	return true
}

func isFreePiGravityImpURL(raw string) bool {
	if raw == "" {
		return false
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" {
		return false
	}
	host := strings.ToLower(u.Hostname())
	return host == "trygravity.ai" || strings.HasSuffix(host, ".trygravity.ai") ||
		host == "trygravity.com" || strings.HasSuffix(host, ".trygravity.com")
}

func (e *FreePiExecutor) postFreePiAdImpression(ctx context.Context, auth *shinwayauth.Auth, sessionID string, ad *freePiAd, impFired bool) bool {
	token := freePiCreds(auth)
	if token == "" || ad == nil {
		return false
	}
	payload, errMarshal := json.Marshal(freePiImpressionRequest{
		AdID:       ad.AdID,
		ClickToken: ad.ClickToken,
		ImpFired:   impFired,
	})
	if errMarshal != nil {
		return false
	}
	req, errReq := http.NewRequestWithContext(ctx, http.MethodPost, e.freePiBaseURL()+"/ads/impression", strings.NewReader(string(payload)))
	if errReq != nil {
		return false
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	applyFreePiFetchHeaders(req.Header)
	req.Header.Set("x-session-id", sessionID)
	client := helps.NewProxyAwareHTTPClient(ctx, e.cfg, auth, freePiAdImpressionTimeout)
	resp, errDo := client.Do(req)
	if errDo != nil {
		log.Debugf("freepi: ads/impression failed (auth=%s): %v", freePiAuthID(auth), errDo)
		return false
	}
	defer func() {
		if errClose := resp.Body.Close(); errClose != nil {
			log.Debugf("freepi: ads/impression close body: %v", errClose)
		}
	}()
	_, _ = io.Copy(io.Discard, resp.Body)
	return resp.StatusCode >= http.StatusOK && resp.StatusCode < http.StatusMultipleChoices
}

// freePiAdContext builds the CLI's x-ad-context value: base64url JSON with the
// latest user/assistant text, each clipped to 1000 characters and the encoded
// value bounded to 4096 characters. "none" is the opt-out value the CLI sends
// when no context is available.
func freePiAdContext(payload []byte, sourceFormat string) string {
	if len(payload) == 0 {
		return freePiAdContextOptOut
	}
	var user, assistant string
	switch strings.ToLower(strings.TrimSpace(sourceFormat)) {
	case "gemini":
		contents := gjson.GetBytes(payload, "contents")
		if contents.IsArray() {
			items := contents.Array()
			for i := len(items) - 1; i >= 0 && (user == "" || assistant == ""); i-- {
				item := items[i]
				text := strings.TrimSpace(freePiGeminiText(item.Get("parts")))
				if text == "" {
					continue
				}
				switch item.Get("role").String() {
				case "user":
					if user == "" {
						user = text
					}
				case "model", "assistant":
					if assistant == "" {
						assistant = text
					}
				}
			}
		}
	default:
		messages := gjson.GetBytes(payload, "messages")
		if messages.IsArray() {
			items := messages.Array()
			for i := len(items) - 1; i >= 0 && (user == "" || assistant == ""); i-- {
				item := items[i]
				text := strings.TrimSpace(freePiContentText(item.Get("content")))
				if text == "" {
					continue
				}
				switch item.Get("role").String() {
				case "user":
					if user == "" {
						user = text
					}
				case "assistant", "model":
					if assistant == "" {
						assistant = text
					}
				}
			}
		}
	}
	if user == "" && assistant == "" {
		return freePiAdContextOptOut
	}
	user = freePiCapAdContextText(user)
	assistant = freePiCapAdContextText(assistant)
	for {
		raw, err := json.Marshal(freePiAdContextPayload{User: user, Assistant: assistant})
		if err != nil {
			return freePiAdContextOptOut
		}
		encoded := base64.RawURLEncoding.EncodeToString(raw)
		if len(encoded) <= freePiAdContextMaxEncodedLen || (user == "" && assistant == "") {
			return encoded
		}
		user = freePiHalfText(user)
		assistant = freePiHalfText(assistant)
	}
}

func freePiContentText(content gjson.Result) string {
	switch {
	case content.Type == gjson.String:
		return content.String()
	case content.IsArray():
		var parts []string
		for _, part := range content.Array() {
			kind := part.Get("type").String()
			if kind != "" && kind != "text" {
				continue
			}
			if text := part.Get("text"); text.Type == gjson.String && text.String() != "" {
				parts = append(parts, text.String())
			}
		}
		return strings.Join(parts, "\n")
	default:
		return ""
	}
}

func freePiGeminiText(parts gjson.Result) string {
	if !parts.IsArray() {
		return ""
	}
	var texts []string
	for _, part := range parts.Array() {
		if text := part.Get("text"); text.Type == gjson.String && text.String() != "" {
			texts = append(texts, text.String())
		}
	}
	return strings.Join(texts, "\n")
}

func freePiCapAdContextText(text string) string {
	runes := []rune(text)
	if len(runes) <= freePiAdContextMaxChars {
		return text
	}
	return strings.TrimRight(string(runes[:freePiAdContextMaxChars]), " ")
}

func freePiHalfText(text string) string {
	runes := []rune(text)
	if len(runes) == 0 {
		return ""
	}
	if len(runes) == 1 {
		return ""
	}
	return strings.TrimRight(string(runes[:len(runes)/2]), " ")
}

func freePiClientOS() string {
	switch runtime.GOOS {
	case "windows":
		return "win32"
	default:
		return runtime.GOOS
	}
}

func freePiClientArch() string {
	switch runtime.GOARCH {
	case "amd64":
		return "x64"
	case "386":
		return "ia32"
	default:
		return runtime.GOARCH
	}
}

var freePiTimezoneOnce = sync.OnceValue(resolveFreePiTimezone)

func freePiClientTimezone() string {
	return freePiTimezoneOnce()
}

func resolveFreePiTimezone() string {
	if tz := strings.TrimSpace(os.Getenv("TZ")); tz != "" {
		tz = strings.TrimPrefix(tz, ":")
		if tz != "" {
			return tz
		}
	}
	if data, errRead := os.ReadFile("/etc/timezone"); errRead == nil {
		if tz := strings.TrimSpace(string(data)); tz != "" {
			return tz
		}
	}
	if link, errLink := os.Readlink("/etc/localtime"); errLink == nil {
		if i := strings.Index(link, "zoneinfo/"); i >= 0 {
			if tz := strings.TrimSpace(link[i+len("zoneinfo/"):]); tz != "" {
				return tz
			}
		}
	}
	return "UTC"
}

func freePiClientLocale() string {
	for _, key := range []string{"LC_ALL", "LC_MESSAGES", "LANG"} {
		value := strings.TrimSpace(os.Getenv(key))
		if value == "" {
			continue
		}
		if i := strings.IndexAny(value, ".@"); i >= 0 {
			value = value[:i]
		}
		value = strings.ReplaceAll(value, "_", "-")
		if value == "" || value == "C" || value == "POSIX" {
			continue
		}
		return value
	}
	return "en-US"
}

// isFreePiAdsRequired reports whether upstream paused free completions because
// the account has not shown/consumed a recent ad. The body carries either the
// ads_required code or the "not viewing ads" prose.
func isFreePiAdsRequired(err error) bool {
	if err == nil {
		return false
	}
	msg := err.Error()
	return strings.Contains(msg, "ads_required") || strings.Contains(msg, "not viewing ads")
}
