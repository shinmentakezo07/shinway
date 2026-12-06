package auth

import (
	"testing"
	"time"
)

func TestIsAuthBlockedForModelUsesSuffixedCooldown(t *testing.T) {
	now := time.Now()
	auth := &Auth{
		ID: "auth-1",
		ModelStates: map[string]*ModelState{
			"gpt-5(high)": {
				Unavailable:    true,
				NextRetryAfter: now.Add(time.Minute),
			},
		},
	}

	blocked, reason, next := isAuthBlockedForModel(auth, "gpt-5", now)
	if !blocked || reason == blockReasonNone {
		t.Fatalf("canonical lookup missed suffixed cooldown: blocked=%v reason=%v", blocked, reason)
	}
	if !next.After(now) {
		t.Fatalf("cooldown retry time not returned: %v", next)
	}

	if blocked, _, _ := isAuthBlockedForModel(auth, "other-model", now); blocked {
		t.Fatal("unrelated model blocked by suffixed cooldown")
	}
}
