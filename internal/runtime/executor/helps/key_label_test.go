package helps

import (
	"testing"

	shinwayauth "github.com/shinmentakezo07/shinway/v7/sdk/shinway/auth"
)

func TestResolveUsageSourcePrefersCustomKeyName(t *testing.T) {
	auth := &shinwayauth.Auth{
		Provider:   "zen",
		Label:      "Main Zen Account",
		Attributes: map[string]string{"api_key": "oc_secret123456"},
		Metadata:   map[string]any{"key_name": "Main Zen Account"},
	}
	if got := resolveUsageSource(auth, "client-key"); got != "Main Zen Account" {
		t.Fatalf("source = %q, want custom key name", got)
	}

	unnamed := &shinwayauth.Auth{
		Provider:   "zen",
		Label:      "zen-apikey",
		Attributes: map[string]string{"api_key": "oc_secret123456"},
	}
	if got := resolveUsageSource(unnamed, "client-key"); got != "oc_secret123456" {
		t.Fatalf("unnamed source = %q, want raw api key", got)
	}
}
