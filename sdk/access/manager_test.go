package access

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestAuthenticateFailsClosedWithoutProviders(t *testing.T) {
	mgr := NewManager()
	req := httptest.NewRequest(http.MethodGet, "/v1/models", nil)

	result, authErr := mgr.Authenticate(context.Background(), req)
	if result != nil {
		t.Fatalf("Authenticate() result = %+v, want nil", result)
	}
	if authErr == nil {
		t.Fatal("Authenticate() error = nil, want a no-providers error")
	}
	if authErr.Code != AuthErrorCodeNoCredentials {
		t.Fatalf("Authenticate() code = %q, want %q", authErr.Code, AuthErrorCodeNoCredentials)
	}
	if authErr.HTTPStatusCode() != http.StatusUnauthorized {
		t.Fatalf("Authenticate() status = %d, want %d", authErr.HTTPStatusCode(), http.StatusUnauthorized)
	}
}

func TestAuthenticateNilManagerFailsClosed(t *testing.T) {
	var mgr *Manager
	req := httptest.NewRequest(http.MethodGet, "/v1/models", nil)

	result, authErr := mgr.Authenticate(context.Background(), req)
	if result != nil {
		t.Fatalf("Authenticate() result = %+v, want nil", result)
	}
	if authErr == nil {
		t.Fatal("Authenticate() error = nil, want a no-providers error")
	}
}
