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

func newZenWarpTestHandler(t *testing.T, cfg *config.Config) *Handler {
	t.Helper()
	configPath := filepath.Join(t.TempDir(), "config.yaml")
	if errWrite := os.WriteFile(configPath, []byte("zen-api-key:\n"), 0o600); errWrite != nil {
		t.Fatalf("write config: %v", errWrite)
	}
	return NewHandler(cfg, configPath, nil)
}

func TestOpenCodeKeyStatusesReportsWarpEgress(t *testing.T) {
	gin.SetMode(gin.TestMode)
	model := config.ZenModel{Name: "deepseek-v4.1-flash-free"}

	cases := []struct {
		name          string
		globalProxy   string
		perKeyProxy   string
		wantEgress    bool
		wantEffective string
	}{
		{
			name:          "global warp applies to key without per-key proxy",
			globalProxy:   "warp://127.0.0.1:1080",
			wantEgress:    true,
			wantEffective: "warp://127.0.0.1:1080",
		},
		{
			name:          "per-key warp wins over empty global",
			perKeyProxy:   "warp://127.0.0.1:1081",
			wantEgress:    true,
			wantEffective: "warp://127.0.0.1:1081",
		},
		{
			name:       "no proxy anywhere",
			wantEgress: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := newZenWarpTestHandler(t, &config.Config{
				SDKConfig: config.SDKConfig{ProxyURL: tc.globalProxy},
				ZenKey:    []config.ZenKey{{APIKey: "oc_key1", BaseURL: config.ZenProviderBaseURL, ProxyURL: tc.perKeyProxy, Models: []config.ZenModel{model}}},
			})
			keys, _, free := h.openCodeKeyStatuses()
			if len(keys) != 1 {
				t.Fatalf("keys = %d, want 1", len(keys))
			}
			if free != 1 {
				t.Fatalf("free models = %d, want 1", free)
			}
			if keys[0].WarpEgress != tc.wantEgress {
				t.Fatalf("WarpEgress = %v, want %v", keys[0].WarpEgress, tc.wantEgress)
			}
			if keys[0].EffectiveProxyURL != tc.wantEffective {
				t.Fatalf("EffectiveProxyURL = %q, want %q", keys[0].EffectiveProxyURL, tc.wantEffective)
			}
			if keys[0].ProxyURL != tc.perKeyProxy {
				t.Fatalf("ProxyURL = %q, want %q", keys[0].ProxyURL, tc.perKeyProxy)
			}
		})
	}
}

func TestPutZenKeysEnablesWarpForFreeModels(t *testing.T) {
	gin.SetMode(gin.TestMode)
	body := "[{\"api-key\":\"oc_new\",\"base-url\":\"" + config.ZenProviderBaseURL + "\",\"models\":[{\"name\":\"deepseek-v4.1-flash-free\"}]}]"

	t.Run("enables warp when no proxy configured", func(t *testing.T) {
		h := newZenWarpTestHandler(t, &config.Config{})
		recorder := httptest.NewRecorder()
		ctx, _ := gin.CreateTestContext(recorder)
		ctx.Request = httptest.NewRequest(http.MethodPut, "/v0/management/zen-api-key", strings.NewReader(body))
		ctx.Request.Header.Set("Content-Type", "application/json")
		h.PutZenKeys(ctx)
		if recorder.Code != http.StatusOK {
			t.Fatalf("put status = %d body=%s", recorder.Code, recorder.Body.String())
		}
		if h.cfg.ProxyURL != "warp://127.0.0.1:1080" {
			t.Fatalf("ProxyURL = %q, want warp://127.0.0.1:1080", h.cfg.ProxyURL)
		}
	})

	t.Run("keeps explicit global proxy", func(t *testing.T) {
		h := newZenWarpTestHandler(t, &config.Config{SDKConfig: config.SDKConfig{ProxyURL: "socks5://127.0.0.1:9999"}})
		recorder := httptest.NewRecorder()
		ctx, _ := gin.CreateTestContext(recorder)
		ctx.Request = httptest.NewRequest(http.MethodPut, "/v0/management/zen-api-key", strings.NewReader(body))
		ctx.Request.Header.Set("Content-Type", "application/json")
		h.PutZenKeys(ctx)
		if h.cfg.ProxyURL != "socks5://127.0.0.1:9999" {
			t.Fatalf("ProxyURL = %q, want socks5://127.0.0.1:9999", h.cfg.ProxyURL)
		}
	})

	t.Run("no warp without free models", func(t *testing.T) {
		h := newZenWarpTestHandler(t, &config.Config{})
		paid := "[{\"api-key\":\"oc_paid\",\"base-url\":\"" + config.ZenProviderBaseURL + "\",\"models\":[{\"name\":\"some-paid-model\"}]}]"
		recorder := httptest.NewRecorder()
		ctx, _ := gin.CreateTestContext(recorder)
		ctx.Request = httptest.NewRequest(http.MethodPut, "/v0/management/zen-api-key", strings.NewReader(paid))
		ctx.Request.Header.Set("Content-Type", "application/json")
		h.PutZenKeys(ctx)
		if h.cfg.ProxyURL != "" {
			t.Fatalf("ProxyURL = %q, want empty", h.cfg.ProxyURL)
		}
	})
}

func TestPatchZenKeyEnablesWarpForFreeModels(t *testing.T) {
	gin.SetMode(gin.TestMode)
	h := newZenWarpTestHandler(t, &config.Config{ZenKey: []config.ZenKey{{APIKey: "oc_key1", BaseURL: config.ZenProviderBaseURL}}})
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodPatch, "/v0/management/zen-api-key", strings.NewReader("{\"index\":0,\"value\":{\"models\":[{\"name\":\"deepseek-v4.1-flash-free\"}]}}"))
	ctx.Request.Header.Set("Content-Type", "application/json")
	h.PatchZenKey(ctx)
	if recorder.Code != http.StatusOK {
		t.Fatalf("patch status = %d body=%s", recorder.Code, recorder.Body.String())
	}
	if h.cfg.ProxyURL != "warp://127.0.0.1:1080" {
		t.Fatalf("ProxyURL = %q, want warp://127.0.0.1:1080", h.cfg.ProxyURL)
	}
}
