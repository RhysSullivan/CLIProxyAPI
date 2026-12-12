package models

import "testing"

func codexClientEfforts(t *testing.T, resp map[string]any, slug string) []string {
	t.Helper()
	models, ok := resp["models"].([]map[string]any)
	if !ok {
		t.Fatalf("models type = %T, want []map[string]any", resp["models"])
	}
	for _, entry := range models {
		if stringModelValue(entry, "slug") != slug {
			continue
		}
		levels, ok := entry["supported_reasoning_levels"].([]any)
		if !ok {
			t.Fatalf("%s supported_reasoning_levels = %T, want []any", slug, entry["supported_reasoning_levels"])
		}
		efforts := make([]string, 0, len(levels))
		for _, raw := range levels {
			if level, okLevel := raw.(map[string]any); okLevel {
				efforts = append(efforts, stringModelValue(level, "effort"))
			}
		}
		return efforts
	}
	t.Fatalf("expected codex client entry for %s", slug)
	return nil
}

// OpenAI's catalog lists persistent for gpt-6.3-astra; Codex 0.177.0 is the
// first client that maps it to the Responses API value.
func TestCodexClientModelsResponse_PersistentReasoningEffort(t *testing.T) {
	for _, tc := range []struct {
		version string
		want    []string
	}{
		{version: "0.177.3", want: []string{"low", "medium", "high", "xhigh", "max", "ultra", "persistent"}},
		{version: "0.177.0", want: []string{"low", "medium", "high", "xhigh", "max", "ultra", "persistent"}},
		{version: "", want: []string{"low", "medium", "high", "xhigh", "max", "ultra", "persistent"}},
		{version: "0.176.9", want: []string{"low", "medium", "high", "xhigh", "max", "ultra"}},
		{version: "0.143.0", want: []string{"low", "medium", "high", "xhigh"}},
	} {
		t.Run(tc.version, func(t *testing.T) {
			resp := BuildResponseForClient([]map[string]any{{"id": "gpt-6.3-astra"}}, nil, false, tc.version)
			got := codexClientEfforts(t, resp, "gpt-6.3-astra")
			if len(got) != len(tc.want) {
				t.Fatalf("efforts = %v, want %v", got, tc.want)
			}
			for i := range got {
				if got[i] != tc.want[i] {
					t.Fatalf("efforts = %v, want %v", got, tc.want)
				}
			}
		})
	}
}

func TestSupportsPersistentReasoningLevel(t *testing.T) {
	for version, want := range map[string]bool{
		"":              true,
		"invalid":       true,
		"0.176.9":       false,
		"v0.176.0":      false,
		"0.177.0-alpha": true,
		"0.177.0":       true,
		"0.177.3":       true,
		"1.0.0":         true,
	} {
		if got := supportsPersistentReasoningLevel(version); got != want {
			t.Errorf("supportsPersistentReasoningLevel(%q) = %v, want %v", version, got, want)
		}
	}
}
