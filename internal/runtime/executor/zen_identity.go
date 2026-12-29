package executor

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"math/big"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	shinwayexecutor "github.com/shinmentakezo07/shinway/v7/sdk/shinway/executor"
	shinwaysession "github.com/shinmentakezo07/shinway/v7/sdk/shinway/session"
	sdktranslator "github.com/shinmentakezo07/shinway/v7/sdk/translator"
	"github.com/tidwall/gjson"
)

// OpenCode Zen's free tier validates the identity headers of the official
// client. In particular it expects a descending-timestamp ses_ id; a
// hash-shaped id whose timestamp falls outside the accepted window is
// answered with HTTP 429 "Free usage limit reached" even when the account and
// egress still have quota. These constants mirror the OpenCode 1.19.3 client
// on the v1 /zen lane.
const (
	zenV1ClientVersion = "1.19.3"
	zenV1BunVersion    = "1.3.14"
	zenV1ChatSDK       = "4.0.23"

	zenSessionTimestampWindow = 30 * 24 * time.Hour
	zenMessageCacheLimit      = 4096
	zenBase62Alphabet         = "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz"
)

var (
	zenSessionPattern        = regexp.MustCompile(`^ses_[0-9a-f]{12}[0-9A-Za-z]{14}$`)
	zenDescendingTimePattern = regexp.MustCompile(`^[0-9a-f]{9}f[c-f][0-9a-f]$`)
	zenProjectPattern        = regexp.MustCompile(`^[0-9a-f]{40}$`)
	zenMessagePattern        = regexp.MustCompile(`^msg_[0-9a-f]{12}[0-9A-Za-z]{14}$`)
)

// zenBootNonce separates the sessions one process derives from those its
// previous runs derived. A restart therefore mints fresh upstream session ids
// for the same conversations instead of resuming whatever the previous run's
// egress was charged for.
var zenBootNonce = func() []byte {
	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err == nil {
		return buf
	}
	sum := sha256.Sum256([]byte(fmt.Sprintf("zen-boot:%d", time.Now().UnixNano())))
	return append([]byte(nil), sum[:]...)
}()

var zenFallbackCounter atomic.Uint64

func zenRandomBytes(size int) []byte {
	buf := make([]byte, size)
	if _, err := rand.Read(buf); err == nil {
		return buf
	}
	sum := sha256.Sum256([]byte(fmt.Sprintf("zen-fallback:%d:%d", time.Now().UnixNano(), zenFallbackCounter.Add(1))))
	for offset := 0; offset < len(buf); {
		offset += copy(buf[offset:], sum[:])
		sum = sha256.Sum256(sum[:])
	}
	return buf
}

func zenRandomHex(size int) string {
	return hex.EncodeToString(zenRandomBytes(size))
}

func zenRandomBase62(length int) string {
	buf := zenRandomBytes(length)
	for i, b := range buf {
		buf[i] = zenBase62Alphabet[int(b)%len(zenBase62Alphabet)]
	}
	return string(buf)
}

// zenCanonicalSessionID returns signal unchanged when it already carries an
// official OpenCode ses_ id. Any other value is re-encoded into the official
// descending-timestamp layout with a timestamp inside the window the upstream
// accepts.
func zenCanonicalSessionID(signal string) string {
	signal = strings.TrimSpace(signal)
	if zenIsOfficialSessionID(signal) {
		return signal
	}
	if signal == "" {
		signal = "fallback:" + zenRandomHex(16)
	}
	hasher := sha256.New()
	hasher.Write([]byte("ses\x00"))
	hasher.Write(zenBootNonce)
	hasher.Write([]byte{0})
	hasher.Write([]byte(signal))
	sum := hasher.Sum(nil)
	timePart := zenDescendingTimePart(time.Now(), sum[:6])
	randomPart := zenBase62Fixed(new(big.Int).SetBytes(sum[6:16]), 14)
	return "ses_" + timePart + randomPart
}

func zenIsOfficialSessionID(signal string) bool {
	return zenSessionPattern.MatchString(signal) && zenDescendingTimePattern.MatchString(signal[4:16])
}

// zenDescendingTimePart renders a plausible recent timestamp in the official
// client's Identifier.descending() layout: a 36-bit timestamp shifted into the
// top of a 48-bit word, ORed with counter 1, then bitwise-NOT-ed so the low 12
// hex digits read ffe. The hash only picks an offset within the accepted
// window; it never supplies the date itself.
func zenDescendingTimePart(now time.Time, hash []byte) string {
	window := uint64(zenSessionTimestampWindow / time.Millisecond)
	offset := (uint64(hash[0])<<24 | uint64(hash[1])<<16 | uint64(hash[2])<<8 | uint64(hash[3])) % window
	base := now.UTC().Truncate(24 * time.Hour).Add(-time.Duration(offset) * time.Millisecond)
	current := uint64(base.UnixMilli())<<12 | 1
	inverted := ^current & 0xFFFFFFFFFFFF
	return hex.EncodeToString([]byte{
		byte(inverted >> 40), byte(inverted >> 32), byte(inverted >> 24),
		byte(inverted >> 16), byte(inverted >> 8), byte(inverted),
	})
}

func zenBase62Fixed(n *big.Int, width int) string {
	base := big.NewInt(62)
	out := make([]byte, width)
	remainder := new(big.Int)
	for i := width - 1; i >= 0; i-- {
		n.DivMod(n, base, remainder)
		out[i] = zenBase62Alphabet[remainder.Int64()]
	}
	return string(out)
}

// zenProjectID renders the project header in the 40-character lowercase hex
// shape both OpenCode lanes use. A genuine git root commit (or "global") is
// kept verbatim; any other value is hashed into the same shape.
func zenProjectID(project string) string {
	project = strings.TrimSpace(project)
	if project == "global" || zenProjectPattern.MatchString(project) {
		return project
	}
	if project == "" {
		return zenRandomHex(20)
	}
	sum := sha256.Sum256([]byte("opencode-project\x00" + project))
	return hex.EncodeToString(sum[:20])
}

func zenFirstHeader(headers http.Header, names ...string) string {
	for _, name := range names {
		for key, values := range headers {
			if !strings.EqualFold(key, name) {
				continue
			}
			for _, value := range values {
				if trimmed := strings.TrimSpace(value); trimmed != "" {
					return trimmed
				}
			}
		}
	}
	return ""
}

var zenAscendingClock struct {
	sync.Mutex
	last    int64
	counter int64
}

// zenAscendingID mints an id in the official client's Identifier.ascending()
// layout: prefix + "_" + the low 48 bits of (ms<<12 | counter) as 12 hex
// characters + 14 random Base62 characters.
func zenAscendingID(prefix string, now time.Time) string {
	ms := now.UnixMilli()
	zenAscendingClock.Lock()
	if ms != zenAscendingClock.last {
		zenAscendingClock.last, zenAscendingClock.counter = ms, 0
	}
	zenAscendingClock.counter++
	counter := zenAscendingClock.counter
	zenAscendingClock.Unlock()

	value := uint64(ms)<<12 | uint64(counter)
	timePart := hex.EncodeToString([]byte{
		byte(value >> 40), byte(value >> 32), byte(value >> 24),
		byte(value >> 16), byte(value >> 8), byte(value),
	})
	return prefix + "_" + timePart + zenRandomBase62(14)
}

// zenUserTurnFingerprint identifies the latest user turn so tool steps of the
// same turn reuse one x-opencode-request id.
func zenUserTurnFingerprint(body []byte) string {
	if len(body) == 0 || !gjson.ValidBytes(body) {
		return ""
	}
	messages := gjson.GetBytes(body, "messages")
	if messages.IsArray() {
		count := 0
		last := ""
		for _, msg := range messages.Array() {
			if strings.TrimSpace(msg.Get("role").String()) != "user" {
				continue
			}
			count++
			last = msg.Get("content").Raw
		}
		if count > 0 {
			sum := sha256.Sum256([]byte(last))
			return fmt.Sprintf("%d:%s", count, hex.EncodeToString(sum[:8]))
		}
	}
	if input := gjson.GetBytes(body, "input"); input.Type == gjson.String && input.String() != "" {
		sum := sha256.Sum256([]byte(input.String()))
		return "1:" + hex.EncodeToString(sum[:8])
	}
	return ""
}

var zenMessages = struct {
	sync.Mutex
	entries map[string]string
	order   []string
}{entries: make(map[string]string)}

func zenUserMessageID(session string, body []byte, headers http.Header) string {
	if id := zenFirstHeader(headers, "x-opencode-request"); zenMessagePattern.MatchString(id) {
		return id
	}
	turn := zenUserTurnFingerprint(body)
	if turn == "" {
		turn = "session"
	}
	key := session + "\x00" + turn

	zenMessages.Lock()
	defer zenMessages.Unlock()
	if id, ok := zenMessages.entries[key]; ok {
		return id
	}
	id := zenAscendingID("msg", time.Now())
	zenMessages.entries[key] = id
	zenMessages.order = append(zenMessages.order, key)
	if len(zenMessages.order) > zenMessageCacheLimit {
		oldest := zenMessages.order[0]
		zenMessages.order = zenMessages.order[1:]
		delete(zenMessages.entries, oldest)
	}
	return id
}

type zenIdentityContext struct {
	headers      http.Header
	metadata     []map[string]any
	original     []byte
	sourceFormat sdktranslator.Format
}

type zenIdentityContextKey struct{}

func withZenIdentityContext(ctx context.Context, opts shinwayexecutor.Options, req shinwayexecutor.Request) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, zenIdentityContextKey{}, zenIdentityContext{
		headers:      opts.Headers,
		metadata:     []map[string]any{opts.Metadata, req.Metadata},
		original:     opts.OriginalRequest,
		sourceFormat: opts.SourceFormat,
	})
}

func zenIdentityFromContext(ctx context.Context) zenIdentityContext {
	if ctx == nil {
		return zenIdentityContext{}
	}
	identity, _ := ctx.Value(zenIdentityContextKey{}).(zenIdentityContext)
	return identity
}

// applyZenIdentityHeaders mirrors the OpenCode 1.19.3 v1 model request: the
// AI SDK User-Agent, both session headers, the user message id as
// x-opencode-request, and a 40-hex project id.
func applyZenIdentityHeaders(req *http.Request, body []byte, identity zenIdentityContext, userAgent string) {
	if req == nil {
		return
	}
	if zenRequestUsesV2(req) {
		session := zenCanonicalSessionID(zenResolveSessionSignal(identity, body))
		child := session
		if headerChild := zenFirstHeader(identity.headers, "x-opencode-session-id"); headerChild != "" {
			child = zenCanonicalSessionID(headerChild)
		}
		project := zenProjectID(zenFirstHeader(identity.headers, "x-opencode-project"))
		zenApplyV2Headers(req, session, child, project)
		return
	}

	session := zenCanonicalSessionID(zenResolveSessionSignal(identity, body))
	project := zenProjectID(zenFirstHeader(identity.headers, "x-opencode-project"))
	message := zenUserMessageID(session, body, identity.headers)
	if strings.TrimSpace(userAgent) == "" {
		userAgent = zenDefaultUserAgent
	}

	req.Header.Set("Accept", "*/*")
	req.Header.Set("User-Agent", userAgent)
	req.Header.Set("x-opencode-client", "cli")
	req.Header.Set("x-opencode-session", session)
	req.Header.Set("x-opencode-session-id", session)
	req.Header.Set("x-opencode-request", message)
	req.Header.Set("x-opencode-project", project)

	if parent := zenFirstHeader(identity.headers, "x-parent-session-id", "x-opencode-parent-session-id"); parent != "" {
		parentSession := zenCanonicalSessionID(parent)
		req.Header.Set("x-opencode-parent-session-id", parentSession)
		req.Header.Set("x-parent-session-id", parentSession)
	}
}

// zenResolveSessionSignal derives the conversation signal used for the
// canonical session id: caller-provided headers, session metadata, or a hash
// of the original payload.
func zenResolveSessionSignal(identity zenIdentityContext, body []byte) string {
	sessionSignal := zenFirstHeader(identity.headers,
		"x-opencode-session", "x-opencode-session-id", "x-session-affinity", "X-Session-Id",
		"Session-Id", "session_id", "conversation-id", "conversation_id")
	if sessionSignal == "" {
		for _, metadata := range identity.metadata {
			if derived := shinwaysession.DerivedID(metadata); derived != "" {
				sessionSignal = derived
				break
			}
		}
	}
	if sessionSignal == "" {
		payload := identity.original
		if len(payload) == 0 {
			payload = body
		}
		if len(payload) > 0 {
			format := identity.sourceFormat
			if format == "" {
				format = sdktranslator.FromString("openai")
			}
			callerScope := ""
			for _, metadata := range identity.metadata {
				if scope, ok := metadata[shinwayexecutor.CallerScopeMetadataKey].(string); ok {
					callerScope = strings.TrimSpace(scope)
					break
				}
			}
			sessionSignal = shinwaysession.DeriveID(format, payload, callerScope)
		}
	}
	return sessionSignal
}
