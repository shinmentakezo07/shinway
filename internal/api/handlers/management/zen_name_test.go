package management

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/shinmentakezo07/shinway/v7/internal/config"
)

func TestPatchZenKeyUpdatesName(t *testing.T) {
	gin.SetMode(gin.TestMode)
	configPath := filepath.Join(t.TempDir(), "config.yaml")
	if errWrite := os.WriteFile(configPath, []byte("zen-api-key:\n  - api-key: oc_key1\n"), 0o600); errWrite != nil {
		t.Fatalf("write config: %v", errWrite)
	}
	h := NewHandler(&config.Config{ZenKey: []config.ZenKey{{APIKey: "oc_key1", BaseURL: config.ZenProviderBaseURL}}}, configPath, nil)

	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodPatch, "/v0/management/zen-api-key", strings.NewReader(`{"index":0,"value":{"name":"Team A Zen"}}`))
	ctx.Request.Header.Set("Content-Type", "application/json")
	h.PatchZenKey(ctx)
	if recorder.Code != http.StatusOK {
		t.Fatalf("patch status = %d body=%s", recorder.Code, recorder.Body.String())
	}
	if h.cfg.ZenKey[0].Name != "Team A Zen" {
		t.Fatalf("name = %q, want Team A Zen", h.cfg.ZenKey[0].Name)
	}

	// Clear name and verify it is removed.
	recorder2 := httptest.NewRecorder()
	ctx2, _ := gin.CreateTestContext(recorder2)
	ctx2.Request = httptest.NewRequest(http.MethodPatch, "/v0/management/zen-api-key", strings.NewReader(`{"index":0,"value":{"name":""}}`))
	ctx2.Request.Header.Set("Content-Type", "application/json")
	h.PatchZenKey(ctx2)
	if recorder2.Code != http.StatusOK {
		t.Fatalf("clear patch status = %d body=%s", recorder2.Code, recorder2.Body.String())
	}
	if h.cfg.ZenKey[0].Name != "" {
		t.Fatalf("cleared name = %q, want empty", h.cfg.ZenKey[0].Name)
	}
}
