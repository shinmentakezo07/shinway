package management

import (
	"testing"

	"github.com/shinmentakezo07/shinway/v7/internal/config"
)

func TestAuthenticateManagementKeyAcceptsLocalPasswordWithoutConfiguredSecret(t *testing.T) {
	h := &Handler{
		cfg:            &config.Config{},
		localPassword:  "local-secret",
		failedAttempts: make(map[string]*attemptInfo),
	}

	ok, status, msg := h.AuthenticateManagementKey("127.0.0.1", true, "local-secret")
	if !ok || status != 0 || msg != "" {
		t.Fatalf("local password rejected: ok=%v status=%d msg=%q", ok, status, msg)
	}

	if ok, _, _ := h.AuthenticateManagementKey("127.0.0.1", true, "wrong"); ok {
		t.Fatal("wrong local password accepted")
	}
}
