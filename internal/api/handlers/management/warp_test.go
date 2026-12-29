package management

import (
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/shinmentakezo07/shinway/v7/internal/config"
	sdkconfig "github.com/shinmentakezo07/shinway/v7/sdk/config"
)

func unusedTCPPort(t *testing.T) string {
	t.Helper()
	listener, errListen := net.Listen("tcp", "127.0.0.1:0")
	if errListen != nil {
		t.Fatalf("listen: %v", errListen)
	}
	port := listener.Addr().(*net.TCPAddr).Port
	_ = listener.Close()
	return strconv.Itoa(port)
}

func isolateWarpEnv(t *testing.T) {
	t.Helper()
	t.Setenv("SHINWAY_WARP_AUTOSTART", "false")
	t.Setenv("SHINWAY_WARP_SIDECAR_CMD", "")
	t.Setenv("SHINWAY_WARP_HEALTH_PORT", unusedTCPPort(t))
	t.Setenv("SHINWAY_WARP_SIDECAR_LOG", filepath.Join(t.TempDir(), "sidecar.log"))
	t.Setenv("PATH", t.TempDir())
}

func TestGetWarpStatusReportsWarpEndpoint(t *testing.T) {
	isolateWarpEnv(t)
	endpointPort := unusedTCPPort(t)
	h := NewHandlerWithoutConfigFilePath(&config.Config{
		SDKConfig: sdkconfig.SDKConfig{ProxyURL: "warp://127.0.0.1:" + endpointPort},
	}, nil)
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodGet, "/v0/management/warp/status", nil)

	h.GetWarpStatus(ctx)

	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d body=%s", recorder.Code, http.StatusOK, recorder.Body.String())
	}
	var payload warpStatusResponse
	if errDecode := json.Unmarshal(recorder.Body.Bytes(), &payload); errDecode != nil {
		t.Fatalf("decode response: %v", errDecode)
	}
	if !payload.WarpEnabled {
		t.Fatal("expected warp_enabled=true")
	}
	if payload.Mode != "proxy" {
		t.Fatalf("mode = %q, want proxy", payload.Mode)
	}
	if want := "socks5://127.0.0.1:" + endpointPort; payload.Endpoint != want {
		t.Fatalf("endpoint = %q, want %q", payload.Endpoint, want)
	}
	if !payload.Local {
		t.Fatal("expected local=true")
	}
	if payload.Reachable {
		t.Fatal("expected unreachable endpoint")
	}
	if !payload.Sidecar.Applicable || payload.Sidecar.Ready {
		t.Fatalf("sidecar = %+v, want applicable and not ready", payload.Sidecar)
	}
	if payload.Sidecar.CanStart {
		t.Fatal("expected can_start=false without a launcher")
	}
}

func TestPutWarpPoolSizePersists(t *testing.T) {
	isolateWarpEnv(t)
	configPath := filepath.Join(t.TempDir(), "config.yaml")
	if errWrite := os.WriteFile(configPath, []byte("proxy-url: \"\"\n"), 0o600); errWrite != nil {
		t.Fatalf("write config: %v", errWrite)
	}
	h := NewHandler(&config.Config{}, configPath, nil)
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodPut, "/v0/management/warp/pool-size", strings.NewReader(`{"size":5}`))
	ctx.Request.Header.Set("Content-Type", "application/json")
	h.PutWarpPoolSize(ctx)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s", recorder.Code, recorder.Body.String())
	}
	if h.cfg.WarpPoolSize != 5 {
		t.Fatalf("warp pool size = %d, want 5", h.cfg.WarpPoolSize)
	}
	data, errRead := os.ReadFile(configPath)
	if errRead != nil {
		t.Fatalf("read config: %v", errRead)
	}
	if !strings.Contains(string(data), "warp-pool-size: 5") {
		t.Fatalf("config file missing warp-pool-size: %s", string(data))
	}
}

func TestGetWarpStatusProbesSidecarHealth(t *testing.T) {
	isolateWarpEnv(t)
	healthServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/readyz" {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte(`{"1.1.1.1":123}`))
	}))
	defer healthServer.Close()
	healthPort := strings.TrimPrefix(healthServer.URL, "http://127.0.0.1:")
	t.Setenv("SHINWAY_WARP_HEALTH_PORT", healthPort)
	endpointPort := unusedTCPPort(t)
	h := NewHandlerWithoutConfigFilePath(&config.Config{
		SDKConfig: sdkconfig.SDKConfig{ProxyURL: "warp://127.0.0.1:" + endpointPort},
	}, nil)

	status := h.computeWarpStatus(h.warpProxyURL())
	if !status.Sidecar.Ready {
		t.Fatalf("sidecar = %+v, want ready", status.Sidecar)
	}
	if !strings.Contains(status.Sidecar.Detail, "1.1.1.1") {
		t.Fatalf("sidecar detail = %q, want readyz payload", status.Sidecar.Detail)
	}
	if status.Sidecar.CanStart {
		t.Fatal("expected can_start=false when the sidecar is ready")
	}
}

func TestPutWarpPersistsConfig(t *testing.T) {
	isolateWarpEnv(t)
	configPath := filepath.Join(t.TempDir(), "config.yaml")
	if errWrite := os.WriteFile(configPath, []byte("proxy-url: \"\"\n"), 0o600); errWrite != nil {
		t.Fatalf("write config: %v", errWrite)
	}
	h := NewHandler(&config.Config{}, configPath, nil)

	put := func(body string) *httptest.ResponseRecorder {
		recorder := httptest.NewRecorder()
		ctx, _ := gin.CreateTestContext(recorder)
		request := httptest.NewRequest(http.MethodPut, "/v0/management/warp", strings.NewReader(body))
		request.Header.Set("Content-Type", "application/json")
		ctx.Request = request
		h.PutWarp(ctx)
		return recorder
	}

	if recorder := put(`{"enabled":true,"endpoint":"warp://127.0.0.1:1080"}`); recorder.Code != http.StatusOK {
		t.Fatalf("enable status = %d body=%s", recorder.Code, recorder.Body.String())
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

	if recorder := put(`{"enabled":true,"endpoint":"bad-value"}`); recorder.Code != http.StatusBadRequest {
		t.Fatalf("invalid endpoint status = %d, want 400", recorder.Code)
	}
	if h.cfg.ProxyURL != "warp://127.0.0.1:1080" {
		t.Fatalf("invalid endpoint changed proxy url to %q", h.cfg.ProxyURL)
	}

	if recorder := put(`{"enabled":false}`); recorder.Code != http.StatusOK {
		t.Fatalf("disable status = %d body=%s", recorder.Code, recorder.Body.String())
	}
	if h.cfg.ProxyURL != "" {
		t.Fatalf("proxy url = %q, want empty", h.cfg.ProxyURL)
	}
}

func TestWarpEgressUsesTraceEndpoint(t *testing.T) {
	isolateWarpEnv(t)
	traceServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("ip=1.2.3.4\nwarp=on\nloc=XX\ncolo=YYY\n"))
	}))
	defer traceServer.Close()
	previous := warpTraceEndpoint
	warpTraceEndpoint = traceServer.URL
	t.Cleanup(func() { warpTraceEndpoint = previous })

	h := NewHandlerWithoutConfigFilePath(&config.Config{}, nil)
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	request := httptest.NewRequest(http.MethodPost, "/v0/management/warp/test", strings.NewReader(`{}`))
	request.Header.Set("Content-Type", "application/json")
	ctx.Request = request

	h.TestWarp(ctx)

	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s", recorder.Code, recorder.Body.String())
	}
	var result warpEgressResult
	if errDecode := json.Unmarshal(recorder.Body.Bytes(), &result); errDecode != nil {
		t.Fatalf("decode response: %v", errDecode)
	}
	if !result.OK || result.IP != "1.2.3.4" || result.Warp != "on" || result.Loc != "XX" || result.Colo != "YYY" {
		t.Fatalf("egress result = %+v", result)
	}

	unreachable := `{"proxy_url":"warp://127.0.0.1:` + unusedTCPPort(t) + `"}`
	recorder = httptest.NewRecorder()
	ctx, _ = gin.CreateTestContext(recorder)
	request = httptest.NewRequest(http.MethodPost, "/v0/management/warp/test", strings.NewReader(unreachable))
	request.Header.Set("Content-Type", "application/json")
	ctx.Request = request
	h.TestWarp(ctx)
	var failed warpEgressResult
	if errDecode := json.Unmarshal(recorder.Body.Bytes(), &failed); errDecode != nil {
		t.Fatalf("decode response: %v", errDecode)
	}
	if failed.OK || failed.Error == "" {
		t.Fatalf("expected failed egress result, got %+v", failed)
	}
}

func TestWarpSidecarStartStop(t *testing.T) {
	isolateWarpEnv(t)
	t.Setenv("PATH", "/usr/bin:/bin"+string(os.PathListSeparator)+t.TempDir())
	scriptPath := filepath.Join(t.TempDir(), "fake-warp.sh")
	if errWrite := os.WriteFile(scriptPath, []byte("#!/bin/sh\nsleep 30\n"), 0o755); errWrite != nil {
		t.Fatalf("write fake launcher: %v", errWrite)
	}
	t.Setenv("SHINWAY_WARP_SIDECAR_CMD", scriptPath)
	endpointPort := unusedTCPPort(t)
	h := NewHandlerWithoutConfigFilePath(&config.Config{
		SDKConfig: sdkconfig.SDKConfig{ProxyURL: "warp://127.0.0.1:" + endpointPort},
	}, nil)
	t.Cleanup(func() { _ = h.stopWarpSidecar() })

	if errStart := h.startWarpSidecar(endpointPort); errStart != nil {
		t.Fatalf("start sidecar: %v", errStart)
	}
	status := h.computeWarpStatus(h.warpProxyURL())
	if !status.Sidecar.Managed || !status.Sidecar.CanStop {
		t.Fatalf("sidecar = %+v, want managed", status.Sidecar)
	}
	if status.Sidecar.CanStart {
		t.Fatalf("sidecar = %+v, want can_start=false while managed", status.Sidecar)
	}
	if errStop := h.stopWarpSidecar(); errStop != nil {
		t.Fatalf("stop sidecar: %v", errStop)
	}
	deadline := time.Now().Add(3 * time.Second)
	for {
		status = h.computeWarpStatus(h.warpProxyURL())
		if !status.Sidecar.Managed {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("sidecar remained managed after stop")
		}
		time.Sleep(50 * time.Millisecond)
	}
}
