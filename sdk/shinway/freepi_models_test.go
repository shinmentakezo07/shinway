package shinway

import (
	"testing"
)

func TestBuildFreePiModelsUsesCatalogID(t *testing.T) {
	models := buildFreePiModels([]freepiCatalogModel{
		{ID: "glm-5.3-flash", DisplayName: "GLM 5.3 Flash"},
		{ID: "deepseek-v4.1-flash", DisplayName: "DeepSeek V4.1 Flash"},
		{ID: "glm-5.3-flash", DisplayName: "duplicate"},
		{ID: "", DisplayName: "empty id"},
	})
	if len(models) != 2 {
		t.Fatalf("expected 2 models, got %d", len(models))
	}
	if models[0].ID != "glm-5.3-flash" {
		t.Fatalf("model id = %q, want catalog id glm-5.3-flash (stats_id forms are not served by upstream)", models[0].ID)
	}
	if models[0].DisplayName != "GLM 5.3 Flash" || models[1].ID != "deepseek-v4.1-flash" {
		t.Fatalf("mapping wrong: %#v / %#v", models[0], models[1])
	}
	if models[0].Type != "freepi" || models[0].Object != "model" {
		t.Fatalf("registry fields wrong: %#v", models[0])
	}
}
