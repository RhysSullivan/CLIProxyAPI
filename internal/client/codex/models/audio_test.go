package models

import (
	"slices"
	"testing"

	"github.com/router-for-me/CLIProxyAPI/v8/internal/registry"
)

func TestCodexClientAudioInput(t *testing.T) {
	r := registry.GetGlobalRegistry()
	const client = "codex-audio-test"
	r.RegisterClient(client, "openai-compatibility", []*registry.ModelInfo{
		{ID: "audio-alias", MetadataModelID: "gpt-6.3-astra", SupportedInputModalities: []string{"text", "AUDIO", "audio", "video"}},
		{ID: "text-alias", MetadataModelID: "gpt-6.3-astra", SupportedInputModalities: []string{"text"}},
		{ID: "older-alias", MetadataModelID: "gpt-6.2-astra", SupportedInputModalities: []string{"text", "audio"}},
	})
	t.Cleanup(func() { r.UnregisterClient(client) })

	for _, tc := range []struct {
		slug, version string
		want          []any
	}{
		{"gpt-6.3-astra", "0.177.3", []any{"text", "image", "audio"}},
		{"gpt-6.3-astra", "0.177.0", []any{"text", "image", "audio"}},
		{"gpt-6.3-astra", "0.176.9", []any{"text", "image"}},
		{"gpt-6.2-astra", "0.177.3", []any{"text", "image"}},
		{"gpt-6.2-sol", "0.177.3", []any{"text", "image"}},
		{"audio-alias", "0.177.3", []any{"text", "audio"}},
		{"audio-alias", "0.176.9", []any{"text"}},
		{"text-alias", "0.177.3", []any{"text"}},
		{"older-alias", "0.177.3", []any{"text"}},
		{"unknown-model", "0.177.3", []any{"text", "image"}},
	} {
		t.Run(tc.slug+"/"+tc.version, func(t *testing.T) {
			resp := BuildResponseForClient([]map[string]any{{"id": tc.slug}}, r.GetModelProviders, false, tc.version)
			models := resp["models"].([]map[string]any)
			if len(models) != 1 {
				t.Fatalf("got %d models, want 1", len(models))
			}
			if got := models[0]["input_modalities"].([]any); !slices.Equal(got, tc.want) {
				t.Errorf("input_modalities = %v, want %v", got, tc.want)
			}
		})
	}
}
