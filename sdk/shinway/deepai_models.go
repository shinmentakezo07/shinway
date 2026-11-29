package shinway

import (
	"context"
	"strings"
	"sync"
	"time"

	deepaiauth "github.com/shinmentakezo07/shinway/v7/internal/auth/deepai"
	"github.com/shinmentakezo07/shinway/v7/internal/registry"
	coreauth "github.com/shinmentakezo07/shinway/v7/sdk/shinway/auth"
	log "github.com/sirupsen/logrus"
)

const deepaiCatalogTTL = 5 * time.Minute

// deepaiCatalogCache memoizes the per-account model catalog briefly.
//
// The catalog is account-scoped (an Api-Key is required), so unlike Free Pi it
// cannot be shared across credentials; keyed by the auth ID.
var deepaiCatalogCache struct {
	sync.Mutex
	entries map[string]deepaiCatalogEntry
}

type deepaiCatalogEntry struct {
	models    []*registry.ModelInfo
	fetchedAt time.Time
}

func deepaiAPIKey(auth *coreauth.Auth) string {
	if auth == nil {
		return ""
	}
	if auth.Metadata != nil {
		if value, ok := auth.Metadata["api_key"].(string); ok && strings.TrimSpace(value) != "" {
			return strings.TrimSpace(value)
		}
	}
	if auth.Attributes != nil {
		return strings.TrimSpace(auth.Attributes["api_key"])
	}
	return ""
}

func deepaiMachineID(auth *coreauth.Auth) string {
	if auth != nil {
		if auth.Metadata != nil {
			if value, ok := auth.Metadata["machine_id"].(string); ok && strings.TrimSpace(value) != "" {
				return strings.TrimSpace(value)
			}
		}
		if auth.Attributes != nil {
			if value := strings.TrimSpace(auth.Attributes["machine_id"]); value != "" {
				return value
			}
		}
	}
	if host := deepaiauth.HostMachineID(); host != "" {
		return host
	}
	return deepaiauth.NewMachineID()
}

func (s *Service) deepaiModelFetchProxyURL(auth *coreauth.Auth) string {
	if auth != nil {
		if proxyURL := strings.TrimSpace(auth.ProxyURL); proxyURL != "" {
			return proxyURL
		}
	}
	if s != nil && s.cfg != nil {
		return strings.TrimSpace(s.cfg.ProxyURL)
	}
	return ""
}

// fetchDeepAIModels returns the live DeepAI Code catalog for one credential,
// falling back to the last good cached result on network failure.
func (s *Service) fetchDeepAIModels(ctx context.Context, auth *coreauth.Auth) []*registry.ModelInfo {
	if auth == nil || deepaiAPIKey(auth) == "" {
		return nil
	}
	key := auth.ID
	deepaiCatalogCache.Lock()
	if deepaiCatalogCache.entries == nil {
		deepaiCatalogCache.entries = make(map[string]deepaiCatalogEntry)
	}
	if entry, ok := deepaiCatalogCache.entries[key]; ok && len(entry.models) > 0 && time.Since(entry.fetchedAt) < deepaiCatalogTTL {
		models := cloneRegistryModels(entry.models)
		deepaiCatalogCache.Unlock()
		return models
	}
	deepaiCatalogCache.Unlock()

	client := deepaiauth.NewClient(s.cfg, s.deepaiModelFetchProxyURL(auth))
	models, _, err := client.FetchModels(ctx, deepaiAPIKey(auth), deepaiMachineID(auth), deepaiauth.NewInstanceID())
	if err != nil {
		log.Debugf("deepai catalog: fetch failed (auth=%s): %v", auth.ID, err)
		deepaiCatalogCache.Lock()
		models := cloneRegistryModels(deepaiCatalogCache.entries[key].models)
		deepaiCatalogCache.Unlock()
		return models
	}

	result := buildDeepAIModels(models)
	deepaiCatalogCache.Lock()
	deepaiCatalogCache.entries[key] = deepaiCatalogEntry{models: cloneRegistryModels(result), fetchedAt: time.Now()}
	deepaiCatalogCache.Unlock()
	return result
}

func invalidateDeepAICatalogCache() {
	deepaiCatalogCache.Lock()
	deepaiCatalogCache.entries = nil
	deepaiCatalogCache.Unlock()
}

func cloneRegistryModels(src []*registry.ModelInfo) []*registry.ModelInfo {
	if len(src) == 0 {
		return nil
	}
	out := make([]*registry.ModelInfo, 0, len(src))
	for _, model := range src {
		if model == nil {
			continue
		}
		copied := *model
		out = append(out, &copied)
	}
	return out
}

func buildDeepAIModels(raw []deepaiauth.Model) []*registry.ModelInfo {
	models := make([]*registry.ModelInfo, 0, len(raw))
	seen := make(map[string]struct{}, len(raw))
	for _, model := range raw {
		id := strings.TrimSpace(model.ID)
		if id == "" {
			continue
		}
		if _, exists := seen[id]; exists {
			continue
		}
		seen[id] = struct{}{}
		displayName := strings.TrimSpace(model.Name)
		if displayName == "" {
			displayName = id
		}
		entry := &registry.ModelInfo{
			ID:                  id,
			Object:              "model",
			OwnedBy:             "deepai",
			Type:                "deepai",
			DisplayName:         displayName,
			ContextLength:       model.ContextWindow,
			MaxCompletionTokens: model.MaxTokens,
		}
		if model.Reasoning {
			entry.SupportedParameters = append(entry.SupportedParameters, "reasoning")
		}
		for _, input := range model.Input {
			switch strings.ToLower(strings.TrimSpace(input)) {
			case "image":
				entry.SupportedInputModalities = append(entry.SupportedInputModalities, "IMAGE")
			case "text", "":
				entry.SupportedInputModalities = append(entry.SupportedInputModalities, "TEXT")
			}
		}
		models = append(models, entry)
	}
	return models
}
