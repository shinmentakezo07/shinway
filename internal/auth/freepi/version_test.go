package freepi

import (
	"testing"
	"time"
)

func TestRequiredVersionFromBody(t *testing.T) {
	body := `{"code":"upgrade_required","message":"your free-pi-cli 0.6.19 is below the required minimum (0.6.28); update with: npx free-pi-cli@latest","error":{"message":"... minimum (0.6.28) ...","type":"free_pi_error"}}`
	if got := RequiredVersionFromBody(body); got != "0.6.28" {
		t.Fatalf("required = %q, want 0.6.28", got)
	}
	if got := RequiredVersionFromBody(`{"min":"0.6.30"}`); got != "0.6.30" {
		t.Fatalf("min json = %q, want 0.6.30", got)
	}
	if got := RequiredVersionFromBody("no version here"); got != "" {
		t.Fatalf("unexpected extraction: %q", got)
	}
}

func TestCompareVersions(t *testing.T) {
	cases := []struct {
		a, b string
		want int
	}{
		{"0.6.28", "0.6.19", 1},
		{"0.6.19", "0.6.28", -1},
		{"v0.6.28", "0.6.28", 0},
		{"0.6.28-beta.1", "0.6.28", 0},
		{"0.7.0", "0.6.99", 1},
		{"garbage", "0.6.1", 0},
	}
	for _, tc := range cases {
		if got := CompareVersions(tc.a, tc.b); got != tc.want {
			t.Fatalf("CompareVersions(%q, %q) = %d, want %d", tc.a, tc.b, got, tc.want)
		}
	}
}

func TestObserveVersionPayloadCostExperiment(t *testing.T) {
	ObserveVersionPayload([]byte(`{"min":"0.6.45","latest":"0.6.50","cost_experiment":{"arm":"efficiency"}}`))
	if got := ClientCostExperiment(); got != "efficiency" {
		t.Fatalf("cost experiment = %q, want efficiency", got)
	}
	ObserveVersionPayload([]byte(`{"min":"0.6.45","latest":"0.6.50"}`))
	if got := ClientCostExperiment(); got != "" {
		t.Fatalf("cost experiment = %q, want empty when absent", got)
	}
}

func TestObserveVersionPayloadOnlyMovesUp(t *testing.T) {
	versionMu.Lock()
	versionValue = "0.6.19"
	versionMin, versionLatest = "", ""
	versionChecked = time.Time{}
	versionMu.Unlock()

	if got := ObserveVersionPayload([]byte(`{"min":"0.6.20","latest":"0.6.28"}`)); got != "0.6.28" {
		t.Fatalf("observe = %q, want 0.6.28", got)
	}
	if got := ObserveVersionPayload([]byte(`{"min":"0.6.20","latest":"0.6.22"}`)); got != "0.6.28" {
		t.Fatalf("version downgraded to %q", got)
	}
}

func TestNormalizeModelIDMapsStatsID(t *testing.T) {
	ObserveVersionPayload([]byte(`{"min":"0.6.28","latest":"0.6.28","models":[` +
		`{"id":"glm-5.3-flash","stats_id":"z-ai/glm-5.3-flash"},` +
		`{"id":"deepseek-v4.1-flash-1017","stats_id":"deepseek/deepseek-v4.1-flash-1017"}]}`))
	if got := NormalizeModelID("deepseek/deepseek-v4.1-flash-1017"); got != "deepseek-v4.1-flash-1017" {
		t.Fatalf("stats_id normalized to %q, want deepseek-v4.1-flash-1017", got)
	}
	if got := NormalizeModelID("z-ai/glm-5.3-flash"); got != "glm-5.3-flash" {
		t.Fatalf("stats_id normalized to %q, want glm-5.3-flash", got)
	}
	if got := NormalizeModelID("glm-5.3-flash"); got != "glm-5.3-flash" {
		t.Fatalf("catalog id must pass through, got %q", got)
	}
	if got := NormalizeModelID("unknown/vendor-model"); got != "unknown/vendor-model" {
		t.Fatalf("unknown stats_id must pass through, got %q", got)
	}
}

func TestNoteRequiredVersionFromBodyAdoptsKnownLatest(t *testing.T) {
	versionMu.Lock()
	versionValue = "0.6.19"
	versionMin, versionLatest = "", "0.6.45"
	versionChecked = time.Time{}
	versionMu.Unlock()
	defer func() {
		versionMu.Lock()
		versionLatest = ""
		versionMu.Unlock()
	}()

	if !NoteRequiredVersionFromBody(`{"message":"below the required minimum (0.6.28)"}`) {
		t.Fatal("expected version bump")
	}
	if got := ClientVersion(); got != "0.6.45" {
		t.Fatalf("client version = %q, want 0.6.45 (known latest beats minimum)", got)
	}
}

func TestNoteRequiredVersionFromBody(t *testing.T) {
	versionMu.Lock()
	versionValue = "0.6.19"
	versionChecked = time.Time{}
	versionMu.Unlock()

	if !NoteRequiredVersionFromBody(`{"message":"below the required minimum (0.6.28)"}`) {
		t.Fatal("expected version bump")
	}
	if got := ClientVersion(); got != "0.6.28" {
		t.Fatalf("client version = %q, want 0.6.28", got)
	}
	if NoteRequiredVersionFromBody(`{"message":"below the required minimum (0.6.20)"}`) {
		t.Fatal("must not downgrade")
	}
}
