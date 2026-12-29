package management

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/shinmentakezo07/shinway/v7/internal/config"
	sdkconfig "github.com/shinmentakezo07/shinway/v7/sdk/config"
)

func openCodeTestConfig() *config.Config {
	return &config.Config{
		SDKConfig: sdkconfig.SDKConfig{},
		ZenKey: []config.ZenKey{
			{
				APIKey:  "oc-abcdefghijklmnop",
				BaseURL: config.ZenProviderBaseURL,
				Models: []config.ZenModel{
					{Name: "deepseek-v4.1-flash-free", Alias: "deepseek-v4.1-flash-free"},
					{Name: "glm-5.3"},
				},
			},
			{
				APIKey:  "oc-secondkey1234567890",
				BaseURL: config.ZenProviderBaseURL,
				Models: []config.ZenModel{
					{Name: "mimo-v2.6-flash-free"},
				},
			},
		},
	}
}

func TestGetOpenCodeStatus(t *testing.T) {
	isolateWarpEnv(t)
	h := NewHandlerWithoutConfigFilePath(openCodeTestConfig(), nil)
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodGet, "/v0/management/opencode/status", nil)

	h.GetOpenCodeStatus(ctx)

	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d body=%s", recorder.Code, http.StatusOK, recorder.Body.String())
	}
	var payload openCodeStatusResponse
	if errDecode := json.Unmarshal(recorder.Body.Bytes(), &payload); errDecode != nil {
		t.Fatalf("decode response: %v", errDecode)
	}
	if len(payload.Keys) != 2 {
		t.Fatalf("keys = %d, want 2", len(payload.Keys))
	}
	if payload.Keys[0].MaskedKey == payload.Keys[0].APIKey || !strings.Contains(payload.Keys[0].MaskedKey, "…") {
		t.Fatalf("masked key = %q, want redacted", payload.Keys[0].MaskedKey)
	}
	if payload.ModelCount != 3 {
		t.Fatalf("model_count = %d, want 3", payload.ModelCount)
	}
	if payload.FreeModelCount != 2 {
		t.Fatalf("free_model_count = %d, want 2", payload.FreeModelCount)
	}
	if payload.Warp.WarpEnabled {
		t.Fatal("expected warp disabled")
	}
	if !payload.NeedsSetup || payload.AutoReady {
		t.Fatalf("needs_setup=%v auto_ready=%v, want true/false", payload.NeedsSetup, payload.AutoReady)
	}
}

func TestGetOpenCodeStatusAnonymousKey(t *testing.T) {
	isolateWarpEnv(t)
	cfg := &config.Config{ZenKey: []config.ZenKey{{
		APIKey:  "public",
		BaseURL: config.ZenProviderBaseURL,
		Models:  []config.ZenModel{{Name: "deepseek-v4.1-flash-free"}},
	}}}
	h := NewHandlerWithoutConfigFilePath(cfg, nil)
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodGet, "/v0/management/opencode/status", nil)
	h.GetOpenCodeStatus(ctx)
	var payload openCodeStatusResponse
	if errDecode := json.Unmarshal(recorder.Body.Bytes(), &payload); errDecode != nil {
		t.Fatalf("decode response: %v", errDecode)
	}
	if len(payload.Keys) != 1 || !payload.Keys[0].Anonymous || payload.Keys[0].MaskedKey != "Anonymous" {
		t.Fatalf("anonymous key status = %+v", payload.Keys)
	}
}

func TestAutoSetupOpenCodeEnablesWarp(t *testing.T) {
	isolateWarpEnv(t)
	configPath := filepath.Join(t.TempDir(), "config.yaml")
	if errWrite := os.WriteFile(configPath, []byte("proxy-url: \"\"\n"), 0o600); errWrite != nil {
		t.Fatalf("write config: %v", errWrite)
	}
	h := NewHandler(openCodeTestConfig(), configPath, nil)
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodPost, "/v0/management/opencode/auto-setup", strings.NewReader(`{}`))
	ctx.Request.Header.Set("Content-Type", "application/json")

	h.AutoSetupOpenCode(ctx)

	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s", recorder.Code, recorder.Body.String())
	}
	if h.cfg.ProxyURL != "warp://127.0.0.1:1080" {
		t.Fatalf("proxy url = %q, want warp endpoint", h.cfg.ProxyURL)
	}
	data, errRead := os.ReadFile(configPath)
	if errRead != nil {
		t.Fatalf("read config: %v", errRead)
	}
	if !strings.Contains(string(data), "warp://127.0.0.1:1080") {
		t.Fatalf("config file missing warp endpoint: %s", string(data))
	}
}

func TestAutoSetupOpenCodeSkipsWithoutFreeModels(t *testing.T) {
	isolateWarpEnv(t)
	configPath := filepath.Join(t.TempDir(), "config.yaml")
	if errWrite := os.WriteFile(configPath, []byte("proxy-url: \"\"\n"), 0o600); errWrite != nil {
		t.Fatalf("write config: %v", errWrite)
	}
	cfg := &config.Config{
		ZenKey: []config.ZenKey{{
			APIKey:  "oc-paidonly",
			BaseURL: config.ZenProviderBaseURL,
			Models:  []config.ZenModel{{Name: "glm-5.3"}},
		}},
	}
	h := NewHandler(cfg, configPath, nil)
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodPost, "/v0/management/opencode/auto-setup", strings.NewReader(`{}`))
	ctx.Request.Header.Set("Content-Type", "application/json")

	h.AutoSetupOpenCode(ctx)

	if h.cfg.ProxyURL != "" {
		t.Fatalf("proxy url = %q, want empty", h.cfg.ProxyURL)
	}
}

func TestAutoSetupOpenCodeForceOverridesProxy(t *testing.T) {
	isolateWarpEnv(t)
	for _, tc := range []struct {
		name string
		body string
		want string
	}{
		{name: "auto keeps custom proxy", body: `{}`, want: "socks5://custom:1080"},
		{name: "force enables warp", body: `{"force":true}`, want: "warp://127.0.0.1:1080"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			configPath := filepath.Join(t.TempDir(), "config.yaml")
			if errWrite := os.WriteFile(configPath, []byte("proxy-url: \"socks5://custom:1080\"\n"), 0o600); errWrite != nil {
				t.Fatalf("write config: %v", errWrite)
			}
			cfg := openCodeTestConfig()
			cfg.ProxyURL = "socks5://custom:1080"
			h := NewHandler(cfg, configPath, nil)
			recorder := httptest.NewRecorder()
			ctx, _ := gin.CreateTestContext(recorder)
			ctx.Request = httptest.NewRequest(http.MethodPost, "/v0/management/opencode/auto-setup", strings.NewReader(tc.body))
			ctx.Request.Header.Set("Content-Type", "application/json")
			h.AutoSetupOpenCode(ctx)
			if h.cfg.ProxyURL != tc.want {
				t.Fatalf("proxy url = %q, want %q", h.cfg.ProxyURL, tc.want)
			}
		})
	}
}

func TestGetOpenCodeModelsCatalog(t *testing.T) {
	isolateWarpEnv(t)
	catalog := `{"opencode":{"models":{
		"paid-model":{"name":"Paid","cost":{"input":1,"output":2},"limit":{"context":128000},"tool_call":true},
		"free-model":{"name":"Free","cost":{"input":0,"output":0},"limit":{"context":200000},"reasoning":true,"tool_call":true}
	}}}`
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(catalog))
	}))
	defer server.Close()
	previous := openCodeCatalogURL
	openCodeCatalogURL = server.URL
	t.Cleanup(func() { openCodeCatalogURL = previous })

	h := NewHandlerWithoutConfigFilePath(&config.Config{}, nil)
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodGet, "/v0/management/opencode/models", nil)

	h.GetOpenCodeModels(ctx)

	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s", recorder.Code, recorder.Body.String())
	}
	var payload struct {
		Models []openCodeCatalogModel `json:"models"`
	}
	if errDecode := json.Unmarshal(recorder.Body.Bytes(), &payload); errDecode != nil {
		t.Fatalf("decode response: %v", errDecode)
	}
	if len(payload.Models) != 2 {
		t.Fatalf("models = %d, want 2", len(payload.Models))
	}
	if payload.Models[0].ID != "free-model" || !payload.Models[0].Free {
		t.Fatalf("first model = %+v, want free-model first", payload.Models[0])
	}
	if payload.Models[1].ID != "paid-model" || payload.Models[1].Free {
		t.Fatalf("second model = %+v, want paid-model", payload.Models[1])
	}
}
