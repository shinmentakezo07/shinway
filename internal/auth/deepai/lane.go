package deepai

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
)

// laneGuessAhead is how many lanes above the compile-time default the probe
// guesses (upstream may raise the lane before shipping clients).
const laneGuessAhead = 6

// LaneCandidates returns the lane probe order: compile-time default first, then
// newer lanes above it, then older lanes as fallback.
//
// The order must not be reversed: probing must start at the compile-time lane.
// In the 0.3.37 era /models was lenient with old lanes (5/6 both returned 200),
// so starting from an old value would pin the gateway to a stale lane.
//
// Probe limitation (more visible since upstream relaxed thresholds on
// 2026-11-19): lanes <= 7 all return 200, so the probe only answers "which tier
// works", not "what the current lane is"; the latter only comes from
// lane_version in the /theos response.
func LaneCandidates() []string {
	base, err := strconv.Atoi(LaneVersion)
	if err != nil {
		return []string{LaneVersion}
	}
	out := make([]string, 0, laneGuessAhead+base)
	for lane := base; lane <= base+laneGuessAhead; lane++ {
		out = append(out, strconv.Itoa(lane))
	}
	for lane := base - 1; lane >= 2; lane-- {
		out = append(out, strconv.Itoa(lane))
	}
	return out
}

// LaneWorks reports whether a GET /models with the candidate lane header
// succeeds.
//
// Only 2xx counts as a pass: 5xx means upstream flakiness, not a wrong lane,
// and 401 means missing credentials (upstream requires Api-Key on /models
// since 2026-11-14), unrelated to the lane; both continue to the next
// candidate.
func (c *Client) LaneWorks(ctx context.Context, apiKey, machineID, instance, lane string) (bool, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, BaseURL+PathModels, nil)
	if err != nil {
		return false, err
	}
	c.applyHeadersLane(req, apiKey, machineID, instance, lane)
	resp, err := c.do(req)
	if err != nil {
		return false, err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	return resp.StatusCode/100 == 2, nil
}

// DetectLane probes /models across the candidate lanes and returns the first
// working one. /models requires Api-Key since 2026-11-14, so apiKey must be a
// valid account credential. When every candidate fails the last error is
// returned.
func (c *Client) DetectLane(ctx context.Context, apiKey, machineID, instance string) (string, error) {
	var lastErr error
	for _, lane := range LaneCandidates() {
		ok, err := c.LaneWorks(ctx, apiKey, machineID, instance, lane)
		if err != nil {
			lastErr = err
			continue
		}
		if ok {
			return lane, nil
		}
	}
	if lastErr == nil {
		lastErr = errors.New("deepai: all candidate lanes rejected by upstream")
	}
	return "", fmt.Errorf("deepai: lane detection failed: %w", lastErr)
}
