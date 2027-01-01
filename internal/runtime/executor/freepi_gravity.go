package executor

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	shinwayauth "github.com/shinmentakezo07/shinway/v7/sdk/shinway/auth"
)

const (
	freePiGravitySDKVersion      = "1.4.0"
	freePiGravityPixelID         = "6cd74804-0541-4d9b-899d-d7fceb465b6f"
	freePiGravitySessionEndpoint = "https://api.trygravity.ai/track/gr-session"
	freePiGravitySessionTimeout  = 30 * time.Minute
	freePiGravityAttrMaxAgeDays  = 180
	freePiGravityMaxContextBytes = 8192
	freePiGravityDefaultTermCols = 80
	freePiGravityDefaultTermRows = 24
	freePiGravityAppName         = "free-pi"
	freePiGravityTerminalAppURI  = "terminal://free-pi"
	freePiGravityMaxSessionPages = 50
	freePiGravitySessionIDPrefix = "gr_sess_"
	freePiGravityVisitorIDPrefix = "gruid_"
	freePiGravityTrackTimeout    = 10 * time.Second
)

type freePiGravityDevice struct {
	UA             string `json:"ua"`
	OS             string `json:"os"`
	OSVersion      string `json:"os_version,omitempty"`
	Browser        string `json:"browser"`
	DeviceType     string `json:"device_type"`
	Timezone       string `json:"timezone"`
	Locale         string `json:"locale"`
	Language       string `json:"language"`
	Platform       string `json:"platform"`
	Arch           string `json:"arch"`
	ScreenWidth    int    `json:"screen_width"`
	ScreenHeight   int    `json:"screen_height"`
	ViewportWidth  int    `json:"viewport_width"`
	ViewportHeight int    `json:"viewport_height"`
	Runtime        string `json:"runtime"`
	TermProgram    string `json:"term_program,omitempty"`
	Term           string `json:"term,omitempty"`
	ColorTerm      string `json:"colorterm,omitempty"`
	IsCI           bool   `json:"is_ci"`
}

type freePiGravityUser struct {
	Gruid  string `json:"gruid,omitempty"`
	Grclid string `json:"grclid,omitempty"`
	Graid  string `json:"graid,omitempty"`
	ID     string `json:"id"`
}

type freePiGravityContextPayload struct {
	SessionID string              `json:"sessionId"`
	User      freePiGravityUser   `json:"user"`
	Device    freePiGravityDevice `json:"device"`
}

type freePiGravitySnapshot struct {
	sessionID string
	gruid     string
	grclid    string
	graid     string
}

var freePiGravityStore struct {
	mu       sync.Mutex
	loaded   bool
	lastSeen int64
	snap     freePiGravitySnapshot
}

// freePiGravityContextHeader mirrors the CLI's x-gravity-context value: the
// Gravity pixel's persisted visitor/session ids plus the hashed JWT subject and
// the CLI's terminal device fingerprint, base64url encoded.
func (e *FreePiExecutor) freePiGravityContextHeader(auth *shinwayauth.Auth) string {
	if os.Getenv("FREEPI_NO_GRAVITY_PIXEL") == "1" {
		return ""
	}
	sub := freePiJWTSubject(freePiCreds(auth))
	if sub == "" {
		return ""
	}
	snap := loadFreePiGravitySnapshot()
	if snap.sessionID == "" {
		return ""
	}
	userHash := sha256.Sum256([]byte(sub))
	payload := freePiGravityContextPayload{
		SessionID: snap.sessionID,
		User: freePiGravityUser{
			Gruid:  snap.gruid,
			Grclid: snap.grclid,
			Graid:  snap.graid,
			ID:     hex.EncodeToString(userHash[:]),
		},
		Device: freePiGravityDeviceFingerprint(),
	}
	raw, errMarshal := json.Marshal(payload)
	if errMarshal != nil {
		return ""
	}
	encoded := base64.RawURLEncoding.EncodeToString(raw)
	if len(encoded) > freePiGravityMaxContextBytes {
		return ""
	}
	return encoded
}

func freePiJWTSubject(token string) string {
	parts := strings.Split(token, ".")
	if len(parts) < 2 {
		return ""
	}
	payload, errDecode := base64.RawURLEncoding.DecodeString(strings.TrimRight(parts[1], "="))
	if errDecode != nil {
		return ""
	}
	var claims struct {
		Sub string `json:"sub"`
	}
	if errUnmarshal := json.Unmarshal(payload, &claims); errUnmarshal != nil {
		return ""
	}
	return strings.TrimSpace(claims.Sub)
}

func freePiGravityDeviceFingerprint() freePiGravityDevice {
	platform := freePiClientOS()
	arch := freePiClientArch()
	osName := freePiNodeOSType()
	release := freePiOSRelease()
	lang := freePiGravityLanguage()
	return freePiGravityDevice{
		UA:             "gravity-js/" + freePiGravitySDKVersion + " (" + osName + " " + arch + "; Node/" + strings.TrimPrefix(freePiNodeRuntimeVersion, "v") + ")",
		OS:             freePiGravityOSCategory(),
		OSVersion:      osName + " " + release,
		Browser:        "cli",
		DeviceType:     "desktop",
		Timezone:       freePiClientTimezone(),
		Locale:         freePiClientLocale(),
		Language:       lang,
		Platform:       platform,
		Arch:           arch,
		ScreenWidth:    freePiGravityDefaultTermCols,
		ScreenHeight:   freePiGravityDefaultTermRows,
		ViewportWidth:  freePiGravityDefaultTermCols,
		ViewportHeight: freePiGravityDefaultTermRows,
		Runtime:        "Node/" + strings.TrimPrefix(freePiNodeRuntimeVersion, "v"),
		TermProgram:    os.Getenv("TERM_PROGRAM"),
		Term:           os.Getenv("TERM"),
		ColorTerm:      os.Getenv("COLORTERM"),
		IsCI:           os.Getenv("CI") != "",
	}
}

func freePiNodeOSType() string {
	switch runtime.GOOS {
	case "darwin":
		return "Darwin"
	case "windows":
		return "Windows_NT"
	case "linux":
		return "Linux"
	case "freebsd":
		return "FreeBSD"
	case "openbsd":
		return "OpenBSD"
	default:
		return runtime.GOOS
	}
}

func freePiGravityOSCategory() string {
	switch freePiClientOS() {
	case "darwin":
		return "macos"
	case "win32":
		return "windows"
	case "linux":
		return "linux"
	case "android":
		return "android"
	default:
		return "other"
	}
}

func freePiGravityLanguage() string {
	for _, key := range []string{"LANG", "LC_ALL", "LC_MESSAGES"} {
		value := strings.TrimSpace(os.Getenv(key))
		if value == "" {
			continue
		}
		if i := strings.IndexByte(value, '.'); i >= 0 {
			value = value[:i]
		}
		if i := strings.IndexByte(value, '@'); i >= 0 {
			value = value[:i]
		}
		value = strings.ReplaceAll(value, "_", "-")
		if value != "" && value != "C" && value != "POSIX" {
			return value
		}
	}
	return "en"
}

// loadFreePiGravitySnapshot mirrors gravityPixel.start()/loadSession(): the
// visitor id persists for 180 days, the session id is reused for 30 minutes,
// and both live under ~/.free-pi/gravity so the gateway shares the CLI's
// device identity when they run on the same machine.
func loadFreePiGravitySnapshot() freePiGravitySnapshot {
	freePiGravityStore.mu.Lock()
	defer freePiGravityStore.mu.Unlock()
	now := time.Now().UnixMilli()
	timeoutMs := int64(freePiGravitySessionTimeout / time.Millisecond)
	if freePiGravityStore.loaded && freePiGravityStore.lastSeen > 0 && now-freePiGravityStore.lastSeen <= timeoutMs {
		return freePiGravityStore.snap
	}

	home, errHome := os.UserHomeDir()
	if errHome != nil || home == "" {
		home = os.Getenv("HOME")
	}
	dir := filepath.Join(home, ".free-pi", "gravity")
	if home == "" {
		dir = ""
	}

	attr := readFreePiGravityJSON(filepath.Join(dir, "attribution.json"))
	if attr == nil {
		attr = map[string]any{}
	}
	firstSeen := freePiMapInt64(attr, "first_seen")
	maxAgeMs := int64(freePiGravityAttrMaxAgeDays) * 24 * 60 * 60 * 1000
	gruid := freePiMapString(attr, "gruid")
	if gruid == "" || (firstSeen > 0 && now-firstSeen > maxAgeMs) {
		attr = map[string]any{
			"gruid":      randomFreePiGravityID(freePiGravityVisitorIDPrefix),
			"first_seen": now,
			"last_seen":  now,
		}
		gruid = freePiMapString(attr, "gruid")
	} else {
		if firstSeen == 0 {
			attr["first_seen"] = now
		}
		attr["last_seen"] = now
	}

	session := readFreePiGravityJSON(filepath.Join(dir, "session.json"))
	lastSeen := freePiMapInt64(session, "last_seen")
	newSession := true
	if session != nil && freePiMapString(session, "id") != "" && lastSeen > 0 && now-lastSeen <= timeoutMs {
		newSession = false
	} else {
		appURI := freePiGravityTerminalAppURI
		session = map[string]any{
			"id":              randomFreePiGravityID(freePiGravitySessionIDPrefix),
			"started_at":      now,
			"last_seen":       now,
			"page_views":      0,
			"landing_url":     appURI,
			"entry_referrer":  nil,
			"last_page_url":   appURI,
			"last_page_title": freePiGravityAppName,
			"visitor_id":      gruid,
			"page_history":    []any{},
		}
	}
	pageViews := freePiMapInt64(session, "page_views") + 1
	session["page_views"] = pageViews
	session["last_seen"] = now
	session["last_page_url"] = freePiGravityTerminalAppURI
	session["last_page_title"] = freePiGravityAppName
	session["visitor_id"] = gruid
	history := freePiSlice(session["page_history"])
	if len(history) == 0 {
		history = []any{}
	}
	history = append(history, map[string]any{
		"url":       freePiGravityTerminalAppURI,
		"title":     freePiGravityAppName,
		"timestamp": time.UnixMilli(now).UTC().Format("2006-01-02T15:04:05.000Z"),
	})
	if len(history) > freePiGravityMaxSessionPages {
		history = history[len(history)-freePiGravityMaxSessionPages:]
	}
	session["page_history"] = history

	if dir != "" {
		writeFreePiGravityJSON(filepath.Join(dir, "attribution.json"), attr)
		writeFreePiGravityJSON(filepath.Join(dir, "session.json"), session)
	}

	snap := freePiGravitySnapshot{
		sessionID: freePiMapString(session, "id"),
		gruid:     gruid,
		grclid:    freePiMapString(attr, "grclid"),
		graid:     freePiMapString(attr, "graid"),
	}
	freePiGravityStore.snap = snap
	freePiGravityStore.loaded = true
	freePiGravityStore.lastSeen = now

	// The CLI's Gravity pixel reports its session when it starts. Best-effort:
	// the ad request itself only needs x-gravity-context, but Gravity's own
	// session record should exist for that context to resolve.
	track := buildFreePiGravityTrackPayload(session, attr, gruid, pageViews, newSession, now)
	go postFreePiGravitySession(track)
	return snap
}

func buildFreePiGravityTrackPayload(session, attr map[string]any, gruid string, pageViews int64, newSession bool, now int64) map[string]any {
	startedAt := freePiMapInt64(session, "started_at")
	if startedAt == 0 {
		startedAt = now
	}
	context := map[string]any{
		"timezone":             freePiClientTimezone(),
		"platform":             freePiClientOS(),
		"arch":                 freePiClientArch(),
		"os":                   freePiNodeOSType() + " " + freePiOSRelease(),
		"runtime":              "Node/" + strings.TrimPrefix(freePiNodeRuntimeVersion, "v"),
		"device_type":          "desktop",
		"screen":               map[string]any{"width": freePiGravityDefaultTermCols, "height": freePiGravityDefaultTermRows},
		"viewport":             map[string]any{"width": freePiGravityDefaultTermCols, "height": freePiGravityDefaultTermRows},
		"language":             freePiGravityLanguage(),
		"locale":               freePiClientLocale(),
		"hardware_concurrency": runtime.NumCPU(),
		"device_memory":        freePiDeviceMemoryGB(),
		"hostname_hash":        freePiHostnameHash(),
		"is_ci":                os.Getenv("CI") != "",
	}
	if os.Getenv("CI") != "" {
		context["device_type"] = "server"
	}
	if v := os.Getenv("TERM_PROGRAM"); v != "" {
		context["term_program"] = v
	}
	if v := os.Getenv("TERM"); v != "" {
		context["term"] = v
	}
	if v := os.Getenv("COLORTERM"); v != "" {
		context["colorterm"] = v
	}
	return map[string]any{
		"session_id":      freePiMapString(session, "id"),
		"visitor_id":      gruid,
		"pixel_id":        freePiGravityPixelID,
		"new_session":     newSession,
		"started_at":      time.UnixMilli(startedAt).UTC().Format("2006-01-02T15:04:05.000Z"),
		"last_seen_at":    time.UnixMilli(now).UTC().Format("2006-01-02T15:04:05.000Z"),
		"duration_ms":     now - startedAt,
		"page_views":      pageViews,
		"landing_url":     freePiMapString(session, "landing_url"),
		"last_page_url":   freePiMapString(session, "last_page_url"),
		"last_page_title": freePiMapString(session, "last_page_title"),
		"entry_referrer":  session["entry_referrer"],
		"last_referrer":   nil,
		"ended":           false,
		"reason":          nil,
		"attribution":     attr,
		"page_history":    session["page_history"],
		"context":         context,
	}
}

func postFreePiGravitySession(payload map[string]any) {
	body, errMarshal := json.Marshal(payload)
	if errMarshal != nil {
		return
	}
	req, errReq := http.NewRequest(http.MethodPost, freePiGravitySessionEndpoint, bytes.NewReader(body))
	if errReq != nil {
		return
	}
	req.Header.Set("Content-Type", "application/json")
	applyFreePiFetchHeaders(req.Header)
	client := &http.Client{Timeout: freePiGravityTrackTimeout}
	resp, errDo := client.Do(req)
	if errDo != nil {
		return
	}
	defer func() {
		_ = resp.Body.Close()
	}()
	_, _ = io.Copy(io.Discard, resp.Body)
}

func freePiDeviceMemoryGB() any {
	data, errRead := os.ReadFile("/proc/meminfo")
	if errRead != nil {
		return nil
	}
	for _, line := range strings.Split(string(data), "\n") {
		if !strings.HasPrefix(line, "MemTotal:") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 2 {
			return nil
		}
		kb, errParse := strconv.ParseInt(fields[1], 10, 64)
		if errParse != nil {
			return nil
		}
		return (kb + 1024*1024/2) / (1024 * 1024)
	}
	return nil
}

func freePiHostnameHash() any {
	hostname, err := os.Hostname()
	if err != nil || hostname == "" {
		return nil
	}
	norm := strings.ToLower(strings.TrimSpace(hostname))
	sum := sha256.Sum256([]byte(norm))
	return hex.EncodeToString(sum[:])
}

func readFreePiGravityJSON(path string) map[string]any {
	if path == "" {
		return nil
	}
	data, errRead := os.ReadFile(path)
	if errRead != nil {
		return nil
	}
	var out map[string]any
	if errUnmarshal := json.Unmarshal(data, &out); errUnmarshal != nil {
		return nil
	}
	return out
}

func writeFreePiGravityJSON(path string, value map[string]any) {
	if path == "" {
		return
	}
	if errMkdir := os.MkdirAll(filepath.Dir(path), 0o700); errMkdir != nil {
		return
	}
	data, errMarshal := json.Marshal(value)
	if errMarshal != nil {
		return
	}
	_ = os.WriteFile(path, data, 0o600)
}

func freePiMapString(m map[string]any, key string) string {
	if m == nil {
		return ""
	}
	if value, ok := m[key].(string); ok {
		return value
	}
	return ""
}

func freePiMapInt64(m map[string]any, key string) int64 {
	if m == nil {
		return 0
	}
	switch value := m[key].(type) {
	case float64:
		return int64(value)
	case int64:
		return value
	case int:
		return int64(value)
	}
	return 0
}

func freePiSlice(value any) []any {
	if s, ok := value.([]any); ok {
		return s
	}
	return nil
}

func randomFreePiGravityID(prefix string) string {
	const alphabet = "0123456789abcdefghijklmnopqrstuvwxyz"
	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err != nil {
		return prefix + strconv.FormatInt(time.Now().UnixNano(), 36)
	}
	for i := range buf {
		buf[i] = alphabet[int(buf[i])%len(alphabet)]
	}
	return prefix + string(buf)
}
