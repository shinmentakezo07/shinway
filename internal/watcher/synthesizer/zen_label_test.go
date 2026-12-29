package synthesizer

import (
	"testing"

	"github.com/shinmentakezo07/shinway/v7/internal/config"
)

func TestSynthesizeZenKeysAppliesCustomName(t *testing.T) {
	synth := NewConfigSynthesizer()
	cfg := &config.Config{
		ZenKey: []config.ZenKey{
			{APIKey: "oc_named123", BaseURL: "https://opencode.ai/inference/openai/v1", Name: "Primary"},
			{APIKey: "oc_plain123", BaseURL: "https://opencode.ai/inference/openai/v1"},
		},
	}
	auths, err := synth.Synthesize(&SynthesisContext{Config: cfg})
	if err != nil {
		t.Fatalf("Synthesize: %v", err)
	}
	var named, plain bool
	for _, a := range auths {
		if a.Provider != "zen" {
			continue
		}
		switch a.Label {
		case "Primary":
			named = true
			if a.Metadata["key_name"] != "Primary" {
				t.Fatalf("named metadata key_name = %v", a.Metadata["key_name"])
			}
		case "zen-apikey":
			plain = true
		}
	}
	if !named || !plain {
		t.Fatalf("expected named and unnamed zen auths, got named=%v plain=%v", named, plain)
	}
}
