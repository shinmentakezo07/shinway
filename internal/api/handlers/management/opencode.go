package management

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/shinmentakezo07/shinway/v7/internal/config"
	"github.com/shinmentakezo07/shinway/v7/sdk/proxyutil"
)

const openCodeCatalogTTL = 10 * time.Minute

// openCodeAnonymousAPIKey is the public credential the OpenCode free tier
// accepts when no Zen API key is configured.
const openCodeAnonymousAPIKey = "public"

// openCodeCatalogURL is overridable in tests.
var openCodeCatalogURL = "https://models.opencode.ai/api.json"

type openCodeCatalogModel struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Free      bool   `json:"free"`
	Context   int    `json:"context,omitempty"`
	Reasoning bool   `json:"reasoning,omitempty"`
	ToolCall  bool   `json:"tool_call,omitempty"`
}

type openCodeCatalogCacheEntry struct {
	models  []openCodeCatalogModel
	fetched time.Time
}

var openCodeCatalogCache = struct {
	mu      sync.Mutex
	entries map[string]openCodeCatalogCacheEntry
}{entries: map[string]openCodeCatalogCacheEntry{}}

type openCodeKeyStatus struct {
	Index             int               `json:"index"`
	APIKey            string            `json:"api_key"`
	Name              string            `json:"name,omitempty"`
	MaskedKey         string            `json:"api_key_masked"`
	Anonymous         bool              `json:"anonymous"`
	BaseURL           string            `json:"base_url"`
	Prefix            string            `json:"prefix,omitempty"`
	Weight            *int              `json:"weight,omitempty"`
	Models            []config.ZenModel `json:"models"`
	FreeModels        []string          `json:"free_models"`
	ModelCount        int               `json:"model_count"`
	ProxyURL          string            `json:"proxy_url,omitempty"`
	EffectiveProxyURL string            `json:"effective_proxy_url,omitempty"`
	WarpEgress        bool              `json:"warp_egress"`
}

type openCodeStatusResponse struct {
	Keys           []openCodeKeyStatus `json:"keys"`
	ModelCount     int                 `json:"model_count"`
	FreeModelCount int                 `json:"free_model_count"`
	Warp           warpStatusResponse  `json:"warp"`
	AutoReady      bool                `json:"auto_ready"`
	NeedsSetup     bool                `json:"needs_setup"`
}

func maskOpenCodeAPIKey(key string) string {
	trimmed := strings.TrimSpace(key)
	if trimmed == "" {
		return ""
	}
	if strings.EqualFold(trimmed, openCodeAnonymousAPIKey) {
		return "Anonymous"
	}
	if len(trimmed) <= 8 {
		return strings.Repeat("*", len(trimmed))
	}
	return trimmed[:4] + "…" + trimmed[len(trimmed)-4:]
}

func openCodeModelIsFree(model config.ZenModel) bool {
	for _, name := range []string{model.Name, model.Alias} {
		if strings.Contains(strings.ToLower(strings.TrimSpace(name)), "free") {
			return true
		}
	}
	return false
}

// zenKeysHaveFreeModels reports whether any configured Zen key exposes at
// least one free model.
func zenKeysHaveFreeModels(entries []config.ZenKey) bool {
	for i := range entries {
		for _, model := range entries[i].Models {
			if openCodeModelIsFree(model) {
				return true
			}
		}
	}
	return false
}

// ensureZenWarpEgressLocked enables the global WARP proxy when Zen keys
// with free models are saved while no proxy is configured. Keys with an
// empty per-key proxy-url inherit the global setting at request time, so
// requests from newly added keys egress through WARP exactly like existing
// keys. An explicitly configured proxy (including "direct") is never
// overridden. Callers must hold h.mu.
func (h *Handler) ensureZenWarpEgressLocked() {
	if h.cfg == nil || strings.TrimSpace(h.cfg.ProxyURL) != "" {
		return
	}
	if !zenKeysHaveFreeModels(h.cfg.ZenKey) {
		return
	}
	h.cfg.ProxyURL = "warp://127.0.0.1:1080"
}

func (h *Handler) openCodeKeyStatuses() ([]openCodeKeyStatus, int, int) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.cfg == nil {
		return nil, 0, 0
	}
	keys := make([]openCodeKeyStatus, 0, len(h.cfg.ZenKey))
	totalModels := 0
	freeModels := 0
	for i := range h.cfg.ZenKey {
		entry := h.cfg.ZenKey[i]
		models := append([]config.ZenModel(nil), entry.Models...)
		freeNames := make([]string, 0)
		for _, model := range models {
			if !openCodeModelIsFree(model) {
				continue
			}
			name := strings.TrimSpace(model.Name)
			if name == "" {
				name = strings.TrimSpace(model.Alias)
			}
			if name != "" {
				freeNames = append(freeNames, name)
			}
		}
		keys = append(keys, openCodeKeyStatus{
			Index:      i,
			APIKey:     entry.APIKey,
			Name:       strings.TrimSpace(entry.Name),
			MaskedKey:  maskOpenCodeAPIKey(entry.APIKey),
			Anonymous:  strings.EqualFold(strings.TrimSpace(entry.APIKey), openCodeAnonymousAPIKey),
			BaseURL:    entry.BaseURL,
			Prefix:     entry.Prefix,
			Weight:     entry.Weight,
			Models:     models,
			FreeModels: freeNames,
			ModelCount: len(models),
			ProxyURL:   strings.TrimSpace(entry.ProxyURL),
		})
		effective := strings.TrimSpace(entry.ProxyURL)
		if effective == "" {
			effective = strings.TrimSpace(h.cfg.ProxyURL)
		}
		keys[len(keys)-1].EffectiveProxyURL = effective
		keys[len(keys)-1].WarpEgress = proxyutil.IsWarp(effective)
		totalModels += len(models)
		freeModels += len(freeNames)
	}
	return keys, totalModels, freeModels
}

// GetOpenCodeStatus reports the configured OpenCode Zen keys, their models,
// and whether free-model routing (WARP) is ready.
func (h *Handler) GetOpenCodeStatus(c *gin.Context) {
	keys, totalModels, freeModels := h.openCodeKeyStatuses()
	warp := h.buildWarpStatus(h.warpProxyURL())
	response := openCodeStatusResponse{
		Keys:           keys,
		ModelCount:     totalModels,
		FreeModelCount: freeModels,
		Warp:           warp,
	}
	response.AutoReady = freeModels == 0 || (warp.WarpEnabled && warp.Sidecar.Ready)
	response.NeedsSetup = freeModels > 0 && !warp.WarpEnabled
	c.JSON(http.StatusOK, response)
}

// GetOpenCodeModels returns the OpenCode model catalog (free flag included).
func (h *Handler) GetOpenCodeModels(c *gin.Context) {
	models, errFetch := fetchOpenCodeCatalog(c.Request.Context(), openCodeCatalogURL)
	if errFetch != nil {
		c.JSON(http.StatusBadGateway, gin.H{"error": errFetch.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"models": models})
}

// AutoSetupOpenCode enables WARP for free models when no proxy is configured
// yet, and makes sure the local WARP sidecar is up.
func (h *Handler) AutoSetupOpenCode(c *gin.Context) {
	var body struct {
		Force bool `json:"force"`
	}
	_ = c.ShouldBindJSON(&body)
	_, _, freeModels := h.openCodeKeyStatuses()
	changed := false
	var snapshot configReloadSnapshot
	h.mu.Lock()
	if h.cfg == nil {
		h.mu.Unlock()
		c.JSON(http.StatusInternalServerError, gin.H{"error": "config unavailable"})
		return
	}
	if freeModels > 0 && (strings.TrimSpace(h.cfg.ProxyURL) == "" || body.Force) {
		h.cfg.ProxyURL = "warp://127.0.0.1:1080"
		saved, ok := h.saveConfigAndSnapshotLocked(c)
		if !ok {
			h.mu.Unlock()
			return
		}
		snapshot = saved
		changed = true
	}
	h.mu.Unlock()
	if changed && c.Request != nil {
		h.reloadConfigAfterManagementSave(c.Request.Context(), snapshot)
	}
	warp := h.buildWarpStatus(h.warpProxyURL())
	c.JSON(http.StatusOK, gin.H{"status": "ok", "changed": changed, "warp": warp})
}

func fetchOpenCodeCatalog(ctx context.Context, url string) ([]openCodeCatalogModel, error) {
	openCodeCatalogCache.mu.Lock()
	entry, hasEntry := openCodeCatalogCache.entries[url]
	openCodeCatalogCache.mu.Unlock()
	if hasEntry && time.Since(entry.fetched) < openCodeCatalogTTL {
		return entry.models, nil
	}

	request, errRequest := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if errRequest != nil {
		return nil, errRequest
	}
	request.Header.Set("Accept", "application/json")
	client := &http.Client{Timeout: 10 * time.Second}
	response, errDo := client.Do(request)
	if errDo != nil {
		if hasEntry {
			return entry.models, nil
		}
		return nil, errDo
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode != http.StatusOK {
		if hasEntry {
			return entry.models, nil
		}
		return nil, fmt.Errorf("model catalog returned %s", response.Status)
	}
	body, errRead := io.ReadAll(io.LimitReader(response.Body, 8<<20))
	if errRead != nil {
		return nil, errRead
	}
	var providers map[string]struct {
		Models map[string]struct {
			Name      string `json:"name"`
			Reasoning bool   `json:"reasoning"`
			ToolCall  bool   `json:"tool_call"`
			Limit     struct {
				Context int `json:"context"`
			} `json:"limit"`
			Cost struct {
				Input  *float64 `json:"input"`
				Output *float64 `json:"output"`
			} `json:"cost"`
		} `json:"models"`
	}
	if errDecode := json.Unmarshal(body, &providers); errDecode != nil {
		return nil, errDecode
	}
	opencode, ok := providers["opencode"]
	if !ok || len(opencode.Models) == 0 {
		return nil, fmt.Errorf("model catalog has no opencode models")
	}
	models := make([]openCodeCatalogModel, 0, len(opencode.Models))
	for id, model := range opencode.Models {
		free := strings.Contains(strings.ToLower(id), "free")
		if model.Cost.Input != nil && model.Cost.Output != nil && *model.Cost.Input == 0 && *model.Cost.Output == 0 {
			free = true
		}
		models = append(models, openCodeCatalogModel{
			ID:        id,
			Name:      model.Name,
			Free:      free,
			Context:   model.Limit.Context,
			Reasoning: model.Reasoning,
			ToolCall:  model.ToolCall,
		})
	}
	sort.Slice(models, func(i, j int) bool {
		if models[i].Free != models[j].Free {
			return models[i].Free
		}
		return models[i].ID < models[j].ID
	})
	openCodeCatalogCache.mu.Lock()
	openCodeCatalogCache.entries[url] = openCodeCatalogCacheEntry{models: models, fetched: time.Now()}
	openCodeCatalogCache.mu.Unlock()
	return models, nil
}
