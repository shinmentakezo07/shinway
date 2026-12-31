// version.go tracks the free-pi-cli version reported in x-client-version.
//
// Upstream refuses a stale fingerprint before inspecting the request:
//
//	426 {"code":"upgrade_required",
//	     "message":"your free-pi-cli 0.6.19 is below the required minimum (0.6.28); ..."}
//
// The unauthenticated GET /client-version publishes {min, latest, ...}. We send
// the newest release we know about, refresh every VersionCheckTTL, and adopt the
// minimum a 426 names (then the caller retries), so a hard-coded version can
// never expire.
package freepi

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	log "github.com/sirupsen/logrus"
)

const (
	// FallbackClientVersion is used until /client-version answers.
	// Upstream currently publishes min=0.6.45 latest=0.6.50.
	FallbackClientVersion = "0.6.50"
	// VersionCheckTTL bounds how often /client-version is re-read.
	VersionCheckTTL = 10 * time.Minute
	// versionFetchTimeout bounds a single /client-version fetch.
	versionFetchTimeout = 5 * time.Second
)

var (
	versionMu       sync.Mutex
	versionValue    string
	versionChecked  time.Time
	versionMin      string
	versionLatest   string
	versionCostArm  string
	statsIDToID     map[string]string
	minimumInBodyRE = regexp.MustCompile(`minimum\s*\((\d+\.\d+\.\d+)\)`)
	minimumJSONRE   = regexp.MustCompile(`"min"\s*:\s*"(\d+\.\d+\.\d+)"`)
)

// ClientCostExperiment returns the /client-version cost_experiment arm the CLI
// would send as x-freepi-cost-exp, or "" when no experiment is active.
func ClientCostExperiment() string {
	versionMu.Lock()
	defer versionMu.Unlock()
	return versionCostArm
}

// ClientVersion returns the value to send as x-client-version. It never blocks.
func ClientVersion() string {
	versionMu.Lock()
	defer versionMu.Unlock()
	if versionValue == "" {
		return FallbackClientVersion
	}
	return versionValue
}

func parseVersion(v string) ([3]int, bool) {
	var out [3]int
	s := strings.TrimSpace(v)
	s = strings.TrimPrefix(s, "v")
	s = strings.TrimPrefix(s, "V")
	if i := strings.IndexAny(s, "-+"); i >= 0 {
		s = s[:i]
	}
	parts := strings.Split(s, ".")
	if len(parts) != 3 {
		return out, false
	}
	for i, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 {
			return out, false
		}
		out[i] = n
	}
	return out, true
}

// CompareVersions returns -1, 0 or 1; unparseable operands compare equal.
func CompareVersions(a, b string) int {
	pa, okA := parseVersion(a)
	pb, okB := parseVersion(b)
	if !okA || !okB {
		return 0
	}
	for i := range 3 {
		if pa[i] != pb[i] {
			if pa[i] < pb[i] {
				return -1
			}
			return 1
		}
	}
	return 0
}

// RequiredVersionFromBody extracts the minimum from a 426 body (or any error
// text carrying "minimum (x.y.z)", or a catalog payload's "min" field).
func RequiredVersionFromBody(body string) string {
	if body == "" {
		return ""
	}
	if m := minimumInBodyRE.FindStringSubmatch(body); m != nil {
		return m[1]
	}
	if m := minimumJSONRE.FindStringSubmatch(body); m != nil {
		return m[1]
	}
	return ""
}

// ObserveVersionPayload adopts the version detail from a /client-version
// payload. The effective version only moves up, so a later refresh can never
// undo a bump a 426 forced.
func ObserveVersionPayload(data []byte) string {
	if len(data) == 0 {
		return ClientVersion()
	}
	var detail struct {
		Min            string `json:"min"`
		Latest         string `json:"latest"`
		CostExperiment *struct {
			Arm string `json:"arm"`
		} `json:"cost_experiment"`
		Models []struct {
			ID      string `json:"id"`
			StatsID string `json:"stats_id"`
		} `json:"models"`
	}
	if err := json.Unmarshal(data, &detail); err != nil {
		return ClientVersion()
	}
	versionMu.Lock()
	defer versionMu.Unlock()
	versionChecked = time.Now()
	if detail.CostExperiment != nil {
		versionCostArm = strings.TrimSpace(detail.CostExperiment.Arm)
	} else {
		versionCostArm = ""
	}
	if _, ok := parseVersion(detail.Min); ok {
		versionMin = detail.Min
	}
	if _, ok := parseVersion(detail.Latest); ok {
		versionLatest = detail.Latest
	}
	statsIDToID = make(map[string]string, len(detail.Models))
	for _, m := range detail.Models {
		if id := strings.TrimSpace(m.ID); id != "" {
			if sid := strings.TrimSpace(m.StatsID); sid != "" {
				statsIDToID[sid] = id
			}
		}
	}
	current := versionValue
	if current == "" {
		current = FallbackClientVersion
	}
	next := current
	for _, v := range []string{versionLatest, versionMin} {
		if v != "" && CompareVersions(v, next) > 0 {
			next = v
		}
	}
	if next != versionValue {
		log.Infof("freepi: client version updated from upstream: %s -> %s (min=%s latest=%s)", current, next, versionMin, versionLatest)
		versionValue = next
	}
	return versionValue
}

// NormalizeModelID maps a catalog stats_id ("deepseek/deepseek-v4.1-flash-1017")
// to the catalog id upstream actually serves ("deepseek-v4.1-flash-1017"). A
// stats_id sent as the request model is silently rerouted by upstream to the
// account default; unknown names pass through unchanged.
func NormalizeModelID(model string) string {
	m := strings.TrimSpace(model)
	if m == "" || !strings.Contains(m, "/") {
		return model
	}
	versionMu.Lock()
	id, ok := statsIDToID[m]
	versionMu.Unlock()
	if !ok || id == m {
		return model
	}
	return id
}

// NoteRequiredVersionFromBody adopts a minimum named by a 426 upgrade_required.
// Returns true when the version moved and the request should be retried.
func NoteRequiredVersionFromBody(body string) bool {
	required := RequiredVersionFromBody(body)
	if required == "" {
		return false
	}
	versionMu.Lock()
	defer versionMu.Unlock()
	current := versionValue
	if current == "" {
		current = FallbackClientVersion
	}
	target := required
	if versionLatest != "" && CompareVersions(versionLatest, target) > 0 {
		target = versionLatest
	}
	if CompareVersions(target, current) <= 0 {
		return false
	}
	log.Warnf("freepi: upstream requires a newer client version: %s -> %s", current, target)
	versionValue = target
	if CompareVersions(required, versionMin) > 0 {
		versionMin = required
	}
	return true
}

// ensureMu single-flights version refreshes so concurrent first requests do not
// stampede /client-version.
var ensureMu sync.Mutex

// EnsureClientVersion refreshes the version when the last check is stale.
func EnsureClientVersion(ctx context.Context, client *http.Client) string {
	versionMu.Lock()
	age := time.Since(versionChecked)
	versionMu.Unlock()
	if !versionChecked.IsZero() && age < VersionCheckTTL {
		return ClientVersion()
	}
	ensureMu.Lock()
	defer ensureMu.Unlock()
	// Another caller may have refreshed while we waited for the lock.
	versionMu.Lock()
	age = time.Since(versionChecked)
	versionMu.Unlock()
	if !versionChecked.IsZero() && age < VersionCheckTTL {
		return ClientVersion()
	}
	if v := RefreshClientVersion(ctx, client); v != "" {
		return v
	}
	return ClientVersion()
}

// RefreshClientVersion performs one /client-version fetch and applies it.
func RefreshClientVersion(ctx context.Context, client *http.Client) string {
	fetchCtx, cancel := context.WithTimeout(ctx, versionFetchTimeout)
	defer cancel()
	req, errReq := http.NewRequestWithContext(fetchCtx, http.MethodGet, FreePiBaseURL+"/client-version", nil)
	if errReq != nil {
		return ""
	}
	req.Close = true
	req.Header.Set("accept", "application/json")
	req.Header.Set("x-client-version", ClientVersion())
	req.Header.Set("x-freepi-cost-exp", "1")
	if client == nil {
		client = &http.Client{Timeout: versionFetchTimeout}
	}
	resp, errDo := client.Do(req)
	if errDo != nil {
		versionMu.Lock()
		versionChecked = time.Now()
		versionMu.Unlock()
		log.Debugf("freepi: client-version refresh failed: %v", errDo)
		return ""
	}
	body, errRead := io.ReadAll(resp.Body)
	if errClose := resp.Body.Close(); errClose != nil {
		log.Debugf("freepi: client-version close body: %v", errClose)
	}
	if errRead != nil {
		versionMu.Lock()
		versionChecked = time.Now()
		versionMu.Unlock()
		log.Debugf("freepi: client-version read body: %v", errRead)
		return ""
	}
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		return ObserveVersionPayload(body)
	}
	// Even a 426 carries the required minimum; adopt it so the next attempt
	// uses a version upstream accepts.
	if NoteRequiredVersionFromBody(string(body)) {
		return ClientVersion()
	}
	versionMu.Lock()
	versionChecked = time.Now()
	versionMu.Unlock()
	return ""
}
