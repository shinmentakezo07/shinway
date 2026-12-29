package management

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/shinmentakezo07/shinway/v7/sdk/proxyutil"
	log "github.com/sirupsen/logrus"
)

const (
	warpDefaultSidecarPort = "1080"
	warpLocalClientPort    = "40000"
	warpDefaultHealthPort  = "9080"
	warpTraceURL           = "https://www.cloudflare.com/cdn-cgi/trace"
	warpAutoStartInterval  = 15 * time.Second
	warpProbeTimeout       = 1500 * time.Millisecond
)

// warpTraceEndpoint is overridable in tests.
var warpTraceEndpoint = warpTraceURL

type warpSidecarStatus struct {
	Applicable bool   `json:"applicable"`
	Ready      bool   `json:"ready"`
	HealthURL  string `json:"health_url,omitempty"`
	Detail     string `json:"detail,omitempty"`
	Managed    bool   `json:"managed"`
	Starting   bool   `json:"starting"`
	CanStart   bool   `json:"can_start"`
	CanStop    bool   `json:"can_stop"`
	PoolSize   int    `json:"pool_size,omitempty"`
	Running    int    `json:"running,omitempty"`
	Launcher   string `json:"launcher,omitempty"`
	LogPath    string `json:"log_path,omitempty"`
	LastError  string `json:"last_error,omitempty"`
}

type warpEgressResult struct {
	OK        bool   `json:"ok"`
	IP        string `json:"ip,omitempty"`
	Warp      string `json:"warp,omitempty"`
	Loc       string `json:"loc,omitempty"`
	Colo      string `json:"colo,omitempty"`
	LatencyMS int64  `json:"latency_ms,omitempty"`
	Error     string `json:"error,omitempty"`
	ProxyURL  string `json:"proxy_url,omitempty"`
}

type warpStatusResponse struct {
	ProxyURL       string            `json:"proxy_url"`
	WarpEnabled    bool              `json:"warp_enabled"`
	Mode           string            `json:"mode"`
	Endpoint       string            `json:"endpoint"`
	Local          bool              `json:"local"`
	Reachable      bool              `json:"reachable"`
	ReachableError string            `json:"reachable_error,omitempty"`
	Sidecar        warpSidecarStatus `json:"sidecar"`
	Egress         *warpEgressResult `json:"egress,omitempty"`
}

// warpSidecarManager tracks the local WARP sidecar process started by the
// management server. Processes started outside shinway are never stopped.
type warpSidecarManager struct {
	mu          sync.Mutex
	cmds        map[int]*exec.Cmd
	dones       map[int]chan struct{}
	starting    bool
	lastAttempt time.Time
	lastError   string
	logPath     string
}

func (h *Handler) warpManager() *warpSidecarManager {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.warpSidecar == nil {
		h.warpSidecar = &warpSidecarManager{}
	}
	return h.warpSidecar
}

func (h *Handler) warpProxyURL() string {
	if h == nil {
		return ""
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.cfg == nil {
		return ""
	}
	return strings.TrimSpace(h.cfg.ProxyURL)
}

// GetWarpStatus reports the current WARP configuration, endpoint reachability,
// sidecar health, and optionally a live egress check (?test=1).
func (h *Handler) GetWarpStatus(c *gin.Context) {
	status := h.buildWarpStatus(h.warpProxyURL())
	if testParam := strings.TrimSpace(c.Query("test")); testParam == "1" || strings.EqualFold(testParam, "true") {
		egress := testWarpEgress(c.Request.Context(), status.ProxyURL)
		status.Egress = &egress
	}
	c.JSON(http.StatusOK, status)
}

// TestWarp performs an egress check through the configured proxy or the
// proxy_url supplied in the request body.
func (h *Handler) TestWarp(c *gin.Context) {
	var body struct {
		ProxyURL *string `json:"proxy_url"`
	}
	_ = c.ShouldBindJSON(&body)
	proxyURL := h.warpProxyURL()
	if body.ProxyURL != nil {
		proxyURL = strings.TrimSpace(*body.ProxyURL)
	}
	egress := testWarpEgress(c.Request.Context(), proxyURL)
	c.JSON(http.StatusOK, egress)
}

// PutWarp enables or disables the global WARP proxy.
func (h *Handler) PutWarp(c *gin.Context) {
	var body struct {
		Enabled  *bool   `json:"enabled"`
		Endpoint *string `json:"endpoint"`
	}
	if errBind := c.ShouldBindJSON(&body); errBind != nil || body.Enabled == nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid body"})
		return
	}
	next := ""
	if *body.Enabled {
		endpoint := ""
		if body.Endpoint != nil {
			endpoint = strings.TrimSpace(*body.Endpoint)
		}
		if endpoint == "" {
			endpoint = "warp"
		}
		setting, errParse := proxyutil.Parse(endpoint)
		if errParse != nil || setting.Mode != proxyutil.ModeProxy {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid WARP endpoint"})
			return
		}
		next = endpoint
	}
	h.mu.Lock()
	if h.cfg == nil {
		h.mu.Unlock()
		c.JSON(http.StatusInternalServerError, gin.H{"error": "config unavailable"})
		return
	}
	previous := h.cfg.ProxyURL
	h.cfg.ProxyURL = next
	snapshot, ok := h.saveConfigAndSnapshotLocked(c)
	if !ok {
		h.cfg.ProxyURL = previous
		h.mu.Unlock()
		return
	}
	h.mu.Unlock()
	c.JSON(http.StatusOK, gin.H{"status": "ok", "proxy-url": next})
	if c.Request != nil {
		h.reloadConfigAfterManagementSave(c.Request.Context(), snapshot)
	}
}

// StartWarpSidecar starts the local WARP sidecar for a loopback endpoint.
func (h *Handler) StartWarpSidecar(c *gin.Context) {
	status := h.computeWarpStatus(h.warpProxyURL())
	if !status.Local || !status.Sidecar.Applicable || status.Endpoint == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "WARP is not configured with a local sidecar endpoint"})
		return
	}
	port := warpSidecarPort(status.Endpoint)
	if port == "" || port == warpLocalClientPort {
		c.JSON(http.StatusBadRequest, gin.H{"error": "the configured endpoint is not a WARP sidecar"})
		return
	}
	if status.Sidecar.Ready || status.Reachable {
		c.JSON(http.StatusConflict, gin.H{"error": "WARP sidecar is already running"})
		return
	}
	if errStart := h.startWarpSidecar(port); errStart != nil {
		c.JSON(http.StatusConflict, gin.H{"error": errStart.Error()})
		return
	}
	c.JSON(http.StatusOK, h.computeWarpStatus(h.warpProxyURL()))
}

// StopWarpSidecar stops the sidecar process started by shinway.
func (h *Handler) StopWarpSidecar(c *gin.Context) {
	if errStop := h.stopWarpSidecar(); errStop != nil {
		c.JSON(http.StatusConflict, gin.H{"error": errStop.Error()})
		return
	}
	c.JSON(http.StatusOK, h.computeWarpStatus(h.warpProxyURL()))
}

// RestartWarpSidecar restarts the sidecar process started by shinway.
func (h *Handler) RestartWarpSidecar(c *gin.Context) {
	status := h.computeWarpStatus(h.warpProxyURL())
	if !status.Local || !status.Sidecar.Applicable || status.Endpoint == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "WARP is not configured with a local sidecar endpoint"})
		return
	}
	port := warpSidecarPort(status.Endpoint)
	if port == "" || port == warpLocalClientPort {
		c.JSON(http.StatusBadRequest, gin.H{"error": "the configured endpoint is not a WARP sidecar"})
		return
	}
	if !status.Sidecar.Managed && status.Reachable {
		c.JSON(http.StatusConflict, gin.H{"error": "WARP sidecar is running outside shinway management"})
		return
	}
	if errStop := h.stopWarpSidecar(); errStop != nil && status.Sidecar.Managed {
		c.JSON(http.StatusConflict, gin.H{"error": errStop.Error()})
		return
	}
	time.Sleep(300 * time.Millisecond)
	if errStart := h.startWarpSidecar(port); errStart != nil {
		c.JSON(http.StatusConflict, gin.H{"error": errStart.Error()})
		return
	}
	c.JSON(http.StatusOK, h.computeWarpStatus(h.warpProxyURL()))
}

func (h *Handler) buildWarpStatus(proxyURL string) warpStatusResponse {
	status := h.computeWarpStatus(proxyURL)
	if warpAutoStartEnabled() && status.WarpEnabled && status.Local && status.Sidecar.Applicable &&
		!status.Sidecar.Ready && !status.Reachable && status.Sidecar.CanStart {
		if h.maybeAutoStartWarpSidecar() {
			status.Sidecar.Starting = true
			status.Sidecar.Managed = true
			status.Sidecar.CanStart = false
			status.Sidecar.CanStop = true
		}
	}
	return status
}

func (h *Handler) computeWarpStatus(proxyURL string) warpStatusResponse {
	status := warpStatusResponse{ProxyURL: proxyURL}
	setting, errParse := proxyutil.Parse(proxyURL)
	if errParse != nil {
		status.Mode = "invalid"
		status.Endpoint = proxyURL
		status.Sidecar = h.warpSidecarStatus("", false)
		return status
	}
	switch setting.Mode {
	case proxyutil.ModeInherit:
		status.Mode = "inherit"
	case proxyutil.ModeDirect:
		status.Mode = "direct"
	case proxyutil.ModeProxy:
		status.Mode = "proxy"
	default:
		status.Mode = "invalid"
	}
	status.WarpEnabled = proxyutil.IsWarp(proxyURL)
	if setting.Mode == proxyutil.ModeProxy && setting.URL != nil {
		status.Endpoint = setting.URL.String()
		status.Local = isLoopbackHost(setting.URL.Hostname())
		status.Reachable, status.ReachableError = warpEndpointReachable(setting.URL)
	}
	status.Sidecar = h.warpSidecarStatus(status.Endpoint, status.Reachable)
	return status
}

func (h *Handler) warpSidecarStatus(endpoint string, reachable bool) warpSidecarStatus {
	manager := h.warpManager()
	manager.mu.Lock()
	running := len(manager.cmds)
	managed := running > 0
	starting := manager.starting
	logPath := manager.logPath
	lastError := manager.lastError
	manager.mu.Unlock()
	launcher := resolveWarpLauncher()
	status := warpSidecarStatus{
		Managed:   managed,
		Starting:  starting,
		CanStop:   managed,
		PoolSize:  h.warpPoolSize(),
		Running:   running,
		Launcher:  launcher,
		LogPath:   logPath,
		LastError: lastError,
	}
	if endpoint == "" {
		return status
	}
	parsed, errParse := url.Parse(endpoint)
	if errParse != nil || parsed == nil || !isLoopbackHost(parsed.Hostname()) {
		return status
	}
	port := parsed.Port()
	if port == "" {
		port = defaultProxyPort(parsed.Scheme)
	}
	if port == warpLocalClientPort {
		return status
	}
	status.Applicable = true
	healthHost := parsed.Hostname()
	if strings.EqualFold(healthHost, "localhost") {
		healthHost = "127.0.0.1"
	}
	status.HealthURL = fmt.Sprintf("http://%s/readyz", net.JoinHostPort(healthHost, warpHealthPort()))
	status.Ready, status.Detail = probeWarpReady(status.HealthURL)
	poolSize := h.warpPoolSize()
	baseHealth, errHealth := strconv.Atoi(warpHealthPort())
	if errHealth == nil {
		readyExits := 0
		for index := 0; index < poolSize; index++ {
			addr := net.JoinHostPort(healthHost, strconv.Itoa(baseHealth+index))
			conn, errDial := net.DialTimeout("tcp", addr, 300*time.Millisecond)
			if errDial == nil {
				_ = conn.Close()
				readyExits++
			}
		}
		if readyExits > status.Running {
			status.Running = readyExits
		}
	}
	status.CanStart = !status.Ready && !reachable && !managed && !starting && launcher != ""
	return status
}

func (h *Handler) maybeAutoStartWarpSidecar() bool {
	proxyURL := h.warpProxyURL()
	if !proxyutil.IsWarp(proxyURL) {
		return false
	}
	setting, errParse := proxyutil.Parse(proxyURL)
	if errParse != nil || setting.Mode != proxyutil.ModeProxy || setting.URL == nil {
		return false
	}
	if !isLoopbackHost(setting.URL.Hostname()) {
		return false
	}
	port := setting.URL.Port()
	if port == "" {
		port = defaultProxyPort(setting.URL.Scheme)
	}
	if port == "" || port == warpLocalClientPort {
		return false
	}
	poolSize := h.warpPoolSize()
	reachable, _ := warpEndpointReachable(setting.URL)
	if !reachable {
		healthHost := setting.URL.Hostname()
		if strings.EqualFold(healthHost, "localhost") {
			healthHost = "127.0.0.1"
		}
		healthURL := fmt.Sprintf("http://%s/readyz", net.JoinHostPort(healthHost, warpHealthPort()))
		ready, _ := probeWarpReady(healthURL)
		if ready {
			reachable = true
		}
	}
	if reachable {
		if poolSize <= 1 || resolveWarpLauncher() == "" {
			return false
		}
		manager := h.warpManager()
		manager.mu.Lock()
		if manager.starting || time.Since(manager.lastAttempt) < warpAutoStartInterval {
			manager.mu.Unlock()
			return false
		}
		manager.lastAttempt = time.Now()
		manager.mu.Unlock()
		if errPool := h.reconcileWarpPool(port, poolSize); errPool != nil {
			log.Debugf("warp: auto-reconcile pool failed: %v", errPool)
			return false
		}
		return true
	}
	manager := h.warpManager()
	manager.mu.Lock()
	if len(manager.cmds) > 0 || manager.starting || time.Since(manager.lastAttempt) < warpAutoStartInterval {
		manager.mu.Unlock()
		return false
	}
	manager.mu.Unlock()
	if resolveWarpLauncher() == "" {
		return false
	}
	if errStart := h.startWarpSidecar(port); errStart != nil {
		log.Debugf("warp: auto-start failed: %v", errStart)
		return false
	}
	log.Infof("warp: started local WARP sidecar on 127.0.0.1:%s", port)
	return true
}

func (h *Handler) warpBootAutoStart() {
	time.Sleep(5 * time.Second)
	h.maybeAutoStartWarpSidecar()
}

func (h *Handler) startWarpSidecar(port string) error {
	if port == "" {
		port = warpDefaultSidecarPort
	}
	basePort, errPort := strconv.Atoi(port)
	if errPort != nil || basePort <= 0 {
		return fmt.Errorf("invalid WARP sidecar port %q", port)
	}
	launcher := resolveWarpLauncher()
	if launcher == "" {
		return errors.New("no WARP sidecar launcher available (set SHINWAY_WARP_SIDECAR_CMD or install shinway-warp-start)")
	}
	baseHealth, errHealth := strconv.Atoi(warpHealthPort())
	if errHealth != nil || baseHealth <= 0 {
		baseHealth = 9080
	}
	manager := h.warpManager()
	manager.mu.Lock()
	if len(manager.cmds) > 0 {
		manager.mu.Unlock()
		return errors.New("WARP sidecar is already running")
	}
	if manager.starting {
		manager.mu.Unlock()
		return errors.New("WARP sidecar is already starting")
	}
	manager.starting = true
	manager.lastAttempt = time.Now()
	manager.lastError = ""
	manager.mu.Unlock()

	poolSize := h.warpPoolSize()
	var firstErr error
	for index := 0; index < poolSize; index++ {
		manager.mu.Lock()
		_, managed := manager.cmds[index]
		manager.mu.Unlock()
		if managed {
			continue
		}
		if conn, errDial := net.DialTimeout("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(basePort+index)), 300*time.Millisecond); errDial == nil {
			_ = conn.Close()
			continue
		}
		if err := h.launchWarpInstance(manager, launcher, basePort+index, baseHealth+index, index); err != nil {
			firstErr = err
			break
		}
	}
	manager.mu.Lock()
	manager.starting = false
	if firstErr != nil {
		manager.lastError = firstErr.Error()
	}
	manager.mu.Unlock()
	if firstErr != nil {
		_ = h.stopWarpSidecar()
		return firstErr
	}
	return nil
}

func (h *Handler) launchWarpInstance(manager *warpSidecarManager, launcher string, port, healthPort, index int) error {
	logPath := warpSidecarLogPath()
	if index > 0 {
		logPath = fmt.Sprintf("%s.%d", logPath, index)
	}
	logFile, errOpen := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if errOpen != nil {
		return fmt.Errorf("open WARP sidecar log: %w", errOpen)
	}
	dataDir := warpBaseDataDir()
	if index > 0 {
		dataDir = filepath.Join(dataDir, fmt.Sprintf("pool-%d", index))
	}
	cmd := exec.Command(launcher)
	cmd.Env = append(os.Environ(),
		"BIND_ADDR=127.0.0.1",
		fmt.Sprintf("SOCKS5_PORT=%d", port),
		fmt.Sprintf("HEALTH_PORT=%d", healthPort),
		"DATA_DIR="+dataDir,
		"WARP_DATA_DIR="+dataDir,
	)
	cmd.Stdout = logFile
	cmd.Stderr = logFile
	configureWarpSidecarProcess(cmd)
	if errStart := cmd.Start(); errStart != nil {
		_ = logFile.Close()
		return fmt.Errorf("start WARP sidecar: %w", errStart)
	}
	_ = logFile.Close()
	done := make(chan struct{})
	manager.mu.Lock()
	if manager.cmds == nil {
		manager.cmds = map[int]*exec.Cmd{}
	}
	if manager.dones == nil {
		manager.dones = map[int]chan struct{}{}
	}
	manager.cmds[index] = cmd
	manager.dones[index] = done
	manager.logPath = logPath
	manager.mu.Unlock()
	go func() {
		errWait := cmd.Wait()
		manager.mu.Lock()
		if manager.cmds[index] == cmd {
			delete(manager.cmds, index)
			delete(manager.dones, index)
			if errWait != nil {
				manager.lastError = errWait.Error()
			}
		}
		manager.mu.Unlock()
		close(done)
	}()
	return nil
}

// PutWarpPoolSize updates the persisted WARP exit pool size and reconciles the
// running local sidecars so the new size applies without a restart.
func (h *Handler) PutWarpPoolSize(c *gin.Context) {
	var body struct {
		Size *int `json:"size"`
	}
	if errBind := c.ShouldBindJSON(&body); errBind != nil || body.Size == nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid body"})
		return
	}
	size := clampWarpPoolSize(*body.Size)
	h.mu.Lock()
	if h.cfg == nil {
		h.mu.Unlock()
		c.JSON(http.StatusInternalServerError, gin.H{"error": "config unavailable"})
		return
	}
	previous := h.cfg.WarpPoolSize
	h.cfg.WarpPoolSize = size
	snapshot, ok := h.saveConfigAndSnapshotLocked(c)
	if !ok {
		h.cfg.WarpPoolSize = previous
		h.mu.Unlock()
		return
	}
	h.mu.Unlock()
	if c.Request != nil {
		h.reloadConfigAfterManagementSave(c.Request.Context(), snapshot)
	}
	if proxyURL := h.warpProxyURL(); proxyutil.IsWarp(proxyURL) {
		if setting, errParse := proxyutil.Parse(proxyURL); errParse == nil && setting.Mode == proxyutil.ModeProxy && setting.URL != nil && isLoopbackHost(setting.URL.Hostname()) {
			port := setting.URL.Port()
			if port == "" {
				port = defaultProxyPort(setting.URL.Scheme)
			}
			if port != "" && port != warpLocalClientPort {
				if errPool := h.reconcileWarpPool(port, size); errPool != nil {
					log.Debugf("warp: reconcile pool failed: %v", errPool)
				}
			}
		}
	}
	c.JSON(http.StatusOK, h.buildWarpStatus(h.warpProxyURL()))
}

// reconcileWarpPool starts missing local exits up to size and stops managed
// exits above it. Exits started outside shinway are left alone.
func (h *Handler) reconcileWarpPool(port string, size int) error {
	basePort, errPort := strconv.Atoi(port)
	if errPort != nil || basePort <= 0 {
		return fmt.Errorf("invalid WARP sidecar port %q", port)
	}
	launcher := resolveWarpLauncher()
	if launcher == "" {
		return errors.New("no WARP sidecar launcher available")
	}
	baseHealth, errHealth := strconv.Atoi(warpHealthPort())
	if errHealth != nil || baseHealth <= 0 {
		baseHealth = 9080
	}
	manager := h.warpManager()
	manager.mu.Lock()
	var excess []*exec.Cmd
	for index, cmd := range manager.cmds {
		if index >= size {
			excess = append(excess, cmd)
		}
	}
	manager.mu.Unlock()
	for _, cmd := range excess {
		terminateWarpSidecarProcess(cmd)
	}
	for index := 0; index < size; index++ {
		manager.mu.Lock()
		_, managed := manager.cmds[index]
		manager.mu.Unlock()
		if managed {
			continue
		}
		addr := net.JoinHostPort("127.0.0.1", strconv.Itoa(basePort+index))
		if conn, errDial := net.DialTimeout("tcp", addr, 300*time.Millisecond); errDial == nil {
			_ = conn.Close()
			continue
		}
		if err := h.launchWarpInstance(manager, launcher, basePort+index, baseHealth+index, index); err != nil {
			return err
		}
	}
	return nil
}

func (h *Handler) stopWarpSidecar() error {
	manager := h.warpManager()
	manager.mu.Lock()
	if len(manager.cmds) == 0 {
		manager.mu.Unlock()
		return errors.New("WARP sidecar is not running under shinway management")
	}
	type instance struct {
		cmd  *exec.Cmd
		done chan struct{}
	}
	instances := make([]instance, 0, len(manager.cmds))
	for index, cmd := range manager.cmds {
		instances = append(instances, instance{cmd: cmd, done: manager.dones[index]})
	}
	manager.mu.Unlock()
	for _, inst := range instances {
		if inst.cmd != nil {
			terminateWarpSidecarProcess(inst.cmd)
		}
	}
	for _, inst := range instances {
		if inst.cmd == nil {
			continue
		}
		if inst.done != nil {
			select {
			case <-inst.done:
			case <-time.After(5 * time.Second):
				forceKillWarpSidecarProcess(inst.cmd)
				select {
				case <-inst.done:
				case <-time.After(2 * time.Second):
				}
			}
		}
	}
	return nil
}

func testWarpEgress(ctx context.Context, proxyURL string) warpEgressResult {
	result := warpEgressResult{ProxyURL: proxyURL}
	transport, _, errBuild := proxyutil.BuildHTTPTransport(proxyURL)
	if errBuild != nil {
		result.Error = errBuild.Error()
		return result
	}
	if transport == nil {
		if base, ok := http.DefaultTransport.(*http.Transport); ok && base != nil {
			transport = base.Clone()
		} else {
			transport = &http.Transport{}
		}
	}
	client := &http.Client{Timeout: 10 * time.Second, Transport: transport}
	request, errRequest := http.NewRequestWithContext(ctx, http.MethodGet, warpTraceEndpoint, nil)
	if errRequest != nil {
		result.Error = errRequest.Error()
		return result
	}
	started := time.Now()
	response, errDo := client.Do(request)
	if errDo != nil {
		result.Error = errDo.Error()
		return result
	}
	defer func() { _ = response.Body.Close() }()
	body, _ := io.ReadAll(io.LimitReader(response.Body, 8192))
	result.LatencyMS = time.Since(started).Milliseconds()
	if response.StatusCode != http.StatusOK {
		result.Error = fmt.Sprintf("egress check returned %s", response.Status)
		return result
	}
	fields := parseWarpTrace(string(body))
	result.OK = true
	result.IP = fields["ip"]
	result.Warp = fields["warp"]
	result.Loc = fields["loc"]
	result.Colo = fields["colo"]
	return result
}

func parseWarpTrace(body string) map[string]string {
	fields := make(map[string]string)
	for _, line := range strings.Split(body, "\n") {
		key, value, found := strings.Cut(strings.TrimSpace(line), "=")
		if !found || key == "" {
			continue
		}
		fields[key] = value
	}
	return fields
}

func probeWarpReady(healthURL string) (bool, string) {
	client := &http.Client{Timeout: warpProbeTimeout}
	response, errGet := client.Get(healthURL)
	if errGet != nil {
		return false, ""
	}
	defer func() { _ = response.Body.Close() }()
	body, _ := io.ReadAll(io.LimitReader(response.Body, 4096))
	detail := strings.TrimSpace(string(body))
	if len(detail) > 512 {
		detail = detail[:512]
	}
	return response.StatusCode == http.StatusOK, detail
}

func warpEndpointReachable(parsed *url.URL) (bool, string) {
	if parsed == nil {
		return false, ""
	}
	port := parsed.Port()
	if port == "" {
		port = defaultProxyPort(parsed.Scheme)
	}
	host := parsed.Hostname()
	if host == "" || port == "" {
		return false, "missing host or port"
	}
	conn, errDial := net.DialTimeout("tcp", net.JoinHostPort(host, port), warpProbeTimeout)
	if errDial != nil {
		return false, errDial.Error()
	}
	_ = conn.Close()
	return true, ""
}

func defaultProxyPort(scheme string) string {
	switch strings.ToLower(strings.TrimSpace(scheme)) {
	case "http":
		return "80"
	case "https":
		return "443"
	case "socks5", "socks5h":
		return "1080"
	default:
		return ""
	}
}

func warpSidecarPort(endpoint string) string {
	parsed, errParse := url.Parse(strings.TrimSpace(endpoint))
	if errParse != nil || parsed == nil {
		return ""
	}
	if port := parsed.Port(); port != "" {
		return port
	}
	return defaultProxyPort(parsed.Scheme)
}

func isLoopbackHost(host string) bool {
	trimmed := strings.TrimSpace(strings.ToLower(host))
	if trimmed == "" {
		return false
	}
	if trimmed == "localhost" {
		return true
	}
	if ip := net.ParseIP(trimmed); ip != nil {
		return ip.IsLoopback()
	}
	return false
}

func resolveWarpLauncher() string {
	if configured := strings.TrimSpace(os.Getenv("SHINWAY_WARP_SIDECAR_CMD")); configured != "" {
		return configured
	}
	if path, errLook := exec.LookPath("shinway-warp-start"); errLook == nil {
		return path
	}
	for _, candidate := range []string{"/usr/local/bin/warp-entrypoint.sh", filepath.Join("deploy", "warp", "entrypoint.sh")} {
		if info, errStat := os.Stat(candidate); errStat == nil && info.Mode().IsRegular() {
			return candidate
		}
	}
	return ""
}

func clampWarpPoolSize(size int) int {
	if size < 1 {
		return 1
	}
	if size > 16 {
		return 16
	}
	return size
}

func (h *Handler) warpPoolSize() int {
	if h != nil {
		h.mu.Lock()
		configured := 0
		if h.cfg != nil {
			configured = h.cfg.WarpPoolSize
		}
		h.mu.Unlock()
		if configured > 0 {
			return clampWarpPoolSize(configured)
		}
	}
	return clampWarpPoolSize(warpPoolSizeFromEnv())
}

// warpPoolSizeFromEnv is the number of local WARP exits kept running for automatic
// rotation when an exit is rate-limited.
func warpPoolSizeFromEnv() int {
	value := strings.TrimSpace(os.Getenv("SHINWAY_WARP_POOL_SIZE"))
	if value == "" {
		return 2
	}
	count, errAtoi := strconv.Atoi(value)
	if errAtoi != nil || count < 1 {
		return 1
	}
	if count > 8 {
		return 8
	}
	return count
}

func warpBaseDataDir() string {
	if value := strings.TrimSpace(os.Getenv("SHINWAY_WARP_DATA_DIR")); value != "" {
		return value
	}
	if value := strings.TrimSpace(os.Getenv("DATA_DIR")); value != "" {
		return value
	}
	if home, errHome := os.UserHomeDir(); errHome == nil && strings.TrimSpace(home) != "" {
		return filepath.Join(home, ".local", "share", "shinway-warp", "data")
	}
	return filepath.Join(os.TempDir(), "shinway-warp-data")
}

func warpHealthPort() string {
	if port := strings.TrimSpace(os.Getenv("SHINWAY_WARP_HEALTH_PORT")); port != "" {
		return port
	}
	return warpDefaultHealthPort
}

func warpSidecarLogPath() string {
	if path := strings.TrimSpace(os.Getenv("SHINWAY_WARP_SIDECAR_LOG")); path != "" {
		return path
	}
	return filepath.Join(os.TempDir(), "shinway-warp-sidecar.log")
}

func warpAutoStartEnabled() bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv("SHINWAY_WARP_AUTOSTART"))) {
	case "false", "0", "no", "off":
		return false
	default:
		return true
	}
}
