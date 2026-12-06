package registry

import "testing"

func TestDetectChangedProvidersIncludesGeminiInteractions(t *testing.T) {
	oldData := &staticModelsJSON{Gemini: []*ModelInfo{{ID: "gemini-1"}}}
	newData := &staticModelsJSON{Gemini: []*ModelInfo{{ID: "gemini-2"}}}

	changed := detectChangedProviders(oldData, newData)
	for _, provider := range changed {
		if provider == "gemini-interactions" {
			return
		}
	}
	t.Fatalf("changed providers = %v, want gemini-interactions", changed)
}
