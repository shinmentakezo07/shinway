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
