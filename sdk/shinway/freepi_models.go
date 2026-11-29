package shinway

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	freepiauth "github.com/shinmentakezo07/shinway/v7/internal/auth/freepi"
	"github.com/shinmentakezo07/shinway/v7/internal/registry"
	"github.com/shinmentakezo07/shinway/v7/sdk/proxyutil"
	coreauth "github.com/shinmentakezo07/shinway/v7/sdk/shinway/auth"
	log "github.com/sirupsen/logrus"
)

const (
	// freepiCatalogURL is the unauthenticated Free Pi model/version catalog endpoint.
	freepiCatalogURL = "https://api.freepi.ai/client-version"
	// freepiCatalogTTL bounds how often the catalog is refetched per process.
	freepiCatalogTTL = 5 * time.Minute
	// freepiCatalogTimeout bounds a single catalog fetch.
	freepiCatalogTimeout = 5 * time.Second
)

type freepiCatalogResponse struct {
	Models []freepiCatalogModel `json:"models"`
}

type freepiCatalogModel struct {
	ID          string  `json:"id"`
	StatsID     *string `json:"stats_id"`
	DisplayName string  `json:"display_name"`
	Free        bool    `json:"free"`
}

// freepiCatalogCache memoizes the catalog process-wide: the endpoint is
// unauthenticated and identical for every auth, so one fetch serves all keys.
var freepiCatalogCache struct {
	sync.Mutex
	models    []*registry.ModelInfo
	fetchedAt time.Time
}

// invalidateFreePiCatalogCache drops the memoized catalog so the next model
// registration performs a live upstream fetch.
func invalidateFreePiCatalogCache() {
	freepiCatalogCache.Lock()
	freepiCatalogCache.models = nil
	freepiCatalogCache.fetchedAt = time.Time{}
	freepiCatalogCache.Unlock()
}

// fetchFreePiModels returns the live Free Pi model catalog, falling back to the
// last good cached result when the network fetch fails.
func (s *Service) fetchFreePiModels(ctx context.Context, auth *coreauth.Auth) []*registry.ModelInfo {
	freepiCatalogCache.Lock()
	if len(freepiCatalogCache.models) > 0 && time.Since(freepiCatalogCache.fetchedAt) < freepiCatalogTTL {
		models := cloneFreePiModels(freepiCatalogCache.models)
		freepiCatalogCache.Unlock()
		return models
	}
	freepiCatalogCache.Unlock()

	models := s.fetchFreePiCatalog(ctx, auth)
	if len(models) == 0 {
		freepiCatalogCache.Lock()
		models = cloneFreePiModels(freepiCatalogCache.models)
		freepiCatalogCache.Unlock()
		return models
	}

	freepiCatalogCache.Lock()
	freepiCatalogCache.models = cloneFreePiModels(models)
	freepiCatalogCache.fetchedAt = time.Now()
	freepiCatalogCache.Unlock()
	return models
}

func cloneFreePiModels(src []*registry.ModelInfo) []*registry.ModelInfo {
	if len(src) == 0 {
		return nil
	}
	out := make([]*registry.ModelInfo, 0, len(src))
	for _, m := range src {
		if m == nil {
			continue
		}
		copied := *m
		out = append(out, &copied)
	}
	return out
}

func (s *Service) fetchFreePiCatalog(ctx context.Context, auth *coreauth.Auth) []*registry.ModelInfo {
	fetchCtx, cancel := context.WithTimeout(ctx, freepiCatalogTimeout)
	defer cancel()

	req, errReq := http.NewRequestWithContext(fetchCtx, http.MethodGet, freepiCatalogURL, nil)
	if errReq != nil {
		log.Debugf("freepi catalog: build request: %v", errReq)
		return nil
	}
	req.Close = true
	req.Header.Set("accept", "application/json")
	req.Header.Set("x-client-version", freepiauth.ClientVersion())

	client := &http.Client{Timeout: freepiCatalogTimeout}
	if transport, _, errProxy := proxyutil.BuildHTTPTransport(s.freePiModelFetchProxyURL(auth)); errProxy == nil && transport != nil {
		client.Transport = transport
	}

	// A stale fingerprint is refused with 426 before the catalog is read; adopt
	// the minimum it names and retry once.
	var (
		body    []byte
		errRead error
	)
	for range 2 {
		resp, errDo := client.Do(req)
		if errDo != nil {
			log.Debugf("freepi catalog: fetch: %v", errDo)
			return nil
		}
		body, errRead = io.ReadAll(resp.Body)
		if errClose := resp.Body.Close(); errClose != nil {
			log.Debugf("freepi catalog: close response body: %v", errClose)
		}
		if errRead != nil {
			log.Debugf("freepi catalog: read body: %v", errRead)
			return nil
		}
		if resp.StatusCode == http.StatusUpgradeRequired && freepiauth.NoteRequiredVersionFromBody(string(body)) {
			req.Header.Set("x-client-version", freepiauth.ClientVersion())
			continue
		}
		if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
			log.Debugf("freepi catalog: unexpected status %d", resp.StatusCode)
			return nil
		}
		break
	}
	freepiauth.ObserveVersionPayload(body)

	var parsed freepiCatalogResponse
	if errUnmarshal := json.Unmarshal(body, &parsed); errUnmarshal != nil {
		log.Debugf("freepi catalog: decode: %v", errUnmarshal)
		return nil
	}
	return buildFreePiModels(parsed.Models)
}

func (s *Service) freePiModelFetchProxyURL(auth *coreauth.Auth) string {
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

// buildFreePiModels maps the raw catalog to registry model entries. The model
// ID sent upstream is stats_id when present, else id — matching what the Free Pi
// gateway itself exposes at /v1/models.
func buildFreePiModels(raw []freepiCatalogModel) []*registry.ModelInfo {
	models := make([]*registry.ModelInfo, 0, len(raw))
	seen := make(map[string]struct{}, len(raw))
	for _, m := range raw {
		id := m.ID
		if m.StatsID != nil && strings.TrimSpace(*m.StatsID) != "" {
			id = strings.TrimSpace(*m.StatsID)
		}
		id = strings.TrimSpace(id)
		if id == "" {
			continue
		}
		if _, exists := seen[id]; exists {
			continue
		}
		seen[id] = struct{}{}
		displayName := strings.TrimSpace(m.DisplayName)
		if displayName == "" {
			displayName = id
		}
		models = append(models, &registry.ModelInfo{
			ID:          id,
			Object:      "model",
			OwnedBy:     "free-pi",
			Type:        "freepi",
			DisplayName: displayName,
			Thinking: &registry.ThinkingSupport{
				Levels: []string{"low", "medium", "high", "max"},
			},
		})
	}
	return models
}
