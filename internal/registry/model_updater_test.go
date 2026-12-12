package registry

import (
	"testing"

	"github.com/MoeForge/moego/json"
)

func TestDetectChangedProviders_CodexConfigurationUpdate(t *testing.T) {
	oldData := &staticModelsJSON{
		CodexFree: []*ModelInfo{{ID: "gpt-6-luna"}},
	}
	newData := &staticModelsJSON{
		CodexFree: []*ModelInfo{{ID: "gpt-6-luna", SupportConfigurationUpdate: true}},
	}

	changed := detectChangedProviders(oldData, newData)
	if len(changed) != 1 || changed[0] != "codex" {
		t.Fatalf("configuration_update-only change: got providers %v, want [codex]", changed)
	}
}

func TestDetectChangedProviders_KimiAliases(t *testing.T) {
	oldData := &staticModelsJSON{
		Kimi: []*ModelInfo{{ID: "kimi-k2"}},
	}
	newData := &staticModelsJSON{
		Kimi: []*ModelInfo{{ID: "kimi-k2"}, {ID: "kimi-k3"}},
	}

	changed := detectChangedProviders(oldData, newData)
	expected := map[string]bool{
		"kimi":     false,
		"kimi-ai":  false,
		"kimi.ai":  false,
		"kimi.com": false,
	}

	for _, p := range changed {
		if _, ok := expected[p]; ok {
			expected[p] = true
		}
	}

	for p, found := range expected {
		if !found {
			t.Errorf("expected changed provider %q to be reported, got %v", p, changed)
		}
	}
}

func TestMergePinnedClaudeModelsPreservesLaunchModelUntilRemotePublishesIt(t *testing.T) {
	remote := &staticModelsJSON{Claude: []*ModelInfo{{ID: "claude-opus-4-8", DisplayName: "Remote 4.8"}}}
	embedded := &staticModelsJSON{Claude: []*ModelInfo{
		{ID: "claude-opus-5", DisplayName: "Embedded Opus 5"},
		{ID: "claude-sonnet-5", DisplayName: "Embedded Sonnet 5"},
	}}

	mergePinnedClaudeModels(remote, embedded, map[string]struct{}{"claude-opus-5": {}})

	if len(remote.Claude) != 2 || remote.Claude[1].ID != "claude-opus-5" {
		t.Fatalf("merged Claude models = %+v, want remote models plus pinned Opus 5", remote.Claude)
	}
	remote.Claude[1].DisplayName = "mutated"
	if embedded.Claude[0].DisplayName != "Embedded Opus 5" {
		t.Fatal("merged launch model must be cloned from the embedded catalog")
	}
}

func TestMergePinnedClaudeModelsPrefersRemoteDefinition(t *testing.T) {
	remote := &staticModelsJSON{Claude: []*ModelInfo{{ID: "claude-opus-5", DisplayName: "Remote Opus 5"}}}
	embedded := &staticModelsJSON{Claude: []*ModelInfo{{ID: "claude-opus-5", DisplayName: "Embedded Opus 5"}}}

	mergePinnedClaudeModels(remote, embedded, map[string]struct{}{"claude-opus-5": {}})

	if len(remote.Claude) != 1 || remote.Claude[0].DisplayName != "Remote Opus 5" {
		t.Fatalf("remote definition was not preserved: %+v", remote.Claude)
	}
}

// TestPinnedEmbeddedClaudeModelsExistInEmbeddedCatalog guards the launch-window
// bridge against a pin that names a model the embedded catalog does not define.
// Such a pin silently preserves nothing, so the model disappears on the first
// remote refresh.

func TestPinnedEmbeddedClaudeModelsExistInEmbeddedCatalog(t *testing.T) {
	var embedded staticModelsJSON
	if err := json.Unmarshal(embeddedModelsJSON, &embedded); err != nil {
		t.Fatalf("parse embedded catalog: %v", err)
	}
	present := make(map[string]struct{}, len(embedded.Claude))
	for _, model := range embedded.Claude {
		if model != nil {
			present[model.ID] = struct{}{}
		}
	}
	for id := range pinnedEmbeddedClaudeModelIDs {
		if _, ok := present[id]; !ok {
			t.Errorf("pinned model %q is absent from the embedded catalog; add it to models/models.json or drop the pin", id)
		}
	}
}

// Entitlement-gated daybreak models are offered on every Codex tier.
var everyTierPinnedCodexModelIDs = []string{"gpt-daybreak-blue-latest", "gpt-daybreak-red-latest"}

func embeddedCodexTiers(t *testing.T) map[string][]*ModelInfo {
	t.Helper()
	var embedded staticModelsJSON
	if err := json.Unmarshal(embeddedModelsJSON, &embedded); err != nil {
		t.Fatalf("parse embedded catalog: %v", err)
	}
	return map[string][]*ModelInfo{
		"codex-free": embedded.CodexFree,
		"codex-team": embedded.CodexTeam,
		"codex-plus": embedded.CodexPlus,
		"codex-pro":  embedded.CodexPro,
	}
}

func modelIDSet(models []*ModelInfo) map[string]struct{} {
	ids := make(map[string]struct{}, len(models))
	for _, model := range models {
		if model != nil {
			ids[model.ID] = struct{}{}
		}
	}
	return ids
}

func TestPinnedEmbeddedCodexModelsExistInEmbeddedCatalogs(t *testing.T) {
	tiers := embeddedCodexTiers(t)
	for id := range pinnedEmbeddedCodexModelIDs {
		found := false
		for _, models := range tiers {
			if _, ok := modelIDSet(models)[id]; ok {
				found = true
			}
		}
		if !found {
			t.Errorf("pinned Codex model %q is absent from every embedded Codex tier", id)
		}
	}
	for _, id := range everyTierPinnedCodexModelIDs {
		if _, pinned := pinnedEmbeddedCodexModelIDs[id]; !pinned {
			t.Errorf("%q is no longer pinned", id)
		}
		for tier, models := range tiers {
			if _, ok := modelIDSet(models)[id]; !ok {
				t.Errorf("pinned Codex model %q is absent from embedded %s", id, tier)
			}
		}
	}

	var clientPayload codexClientModelsPayload
	if err := json.Unmarshal(embeddedCodexClientModelsJSON, &clientPayload); err != nil {
		t.Fatalf("decode embedded client catalog: %v", err)
	}
	clientSlugs := make(map[string]struct{}, len(clientPayload.Models))
	for _, model := range clientPayload.Models {
		clientSlugs[model["slug"].(string)] = struct{}{}
	}
	for id := range pinnedEmbeddedCodexModelIDs {
		if _, ok := clientSlugs[id]; !ok {
			t.Errorf("pinned Codex model %q is absent from the embedded client catalog", id)
		}
	}
}

// gpt-6.3-astra launched before the shared remote catalogs listed it. Until
// they do, the embedded entries must survive every remote refresh on the paid
// tiers only, and a remote definition must win once it is published.
func TestPinnedGPT63AstraBridgesRemoteCatalogLaunchWindow(t *testing.T) {
	const id = "gpt-6.3-astra"
	tiers := embeddedCodexTiers(t)
	if _, ok := modelIDSet(tiers["codex-free"])[id]; ok {
		t.Fatalf("%s must not be offered on codex-free", id)
	}

	var embedded staticModelsJSON
	if err := json.Unmarshal(embeddedModelsJSON, &embedded); err != nil {
		t.Fatalf("parse embedded catalog: %v", err)
	}
	remote := &staticModelsJSON{
		CodexFree: []*ModelInfo{{ID: "gpt-6.2-sol"}},
		CodexTeam: []*ModelInfo{{ID: "gpt-6.2-astra"}},
		CodexPlus: []*ModelInfo{{ID: "gpt-6.2-astra"}},
		CodexPro:  []*ModelInfo{{ID: "gpt-6.2-astra"}, {ID: id, DisplayName: "Remote 6.3"}},
	}
	mergePinnedCodexModels(remote, &embedded, pinnedEmbeddedCodexModelIDs)

	if _, ok := modelIDSet(remote.CodexFree)[id]; ok {
		t.Errorf("%s leaked into codex-free", id)
	}
	for tier, models := range map[string][]*ModelInfo{"codex-team": remote.CodexTeam, "codex-plus": remote.CodexPlus} {
		var bridged *ModelInfo
		for _, model := range models {
			if model.ID == id {
				bridged = model
			}
		}
		if bridged == nil {
			t.Fatalf("%s missing from %s after a remote refresh that lacks it", id, tier)
		}
		if bridged.Thinking == nil || len(bridged.Thinking.Levels) == 0 || bridged.ContextLength == 0 {
			t.Errorf("%s in %s lost its embedded definition: %+v", id, tier, bridged)
		}
	}
	count := 0
	for _, model := range remote.CodexPro {
		if model.ID == id {
			count++
			if model.DisplayName != "Remote 6.3" {
				t.Errorf("codex-pro %s = %q, want the remote definition", id, model.DisplayName)
			}
		}
	}
	if count != 1 {
		t.Errorf("codex-pro lists %s %d times, want 1", id, count)
	}

	clientRemote := []byte(`{"models":[` + mustCodexClientModelJSON(t, "gpt-6.2-astra") + `]}`)
	merged, err := mergePinnedEmbeddedCodexClientModels(clientRemote, embeddedCodexClientModelsJSON, pinnedEmbeddedCodexModelIDs)
	if err != nil {
		t.Fatalf("merge client catalog: %v", err)
	}
	var payload codexClientModelsPayload
	if err := json.Unmarshal(merged, &payload); err != nil {
		t.Fatalf("decode merged client catalog: %v", err)
	}
	var clientModel map[string]any
	for _, model := range payload.Models {
		if model["slug"] == id {
			clientModel = model
		}
	}
	if clientModel == nil {
		t.Fatalf("client catalog lost %s", id)
	}
	if clientModel["use_responses_lite"] != true || clientModel["context_window"] != float64(272000) {
		t.Errorf("client catalog %s lost OpenAI's definition: responses_lite=%v context_window=%v",
			id, clientModel["use_responses_lite"], clientModel["context_window"])
	}
}

func TestMergePinnedEmbeddedCodexClientModelsKeepsPinnedSlugs(t *testing.T) {
	remote := []byte(`{"models":[` + mustCodexClientModelJSON(t, "gpt-5.5") + `]}`)
	merged, err := mergePinnedEmbeddedCodexClientModels(remote, embeddedCodexClientModelsJSON, pinnedEmbeddedCodexModelIDs)
	if err != nil {
		t.Fatalf("merge: %v", err)
	}
	var payload codexClientModelsPayload
	if err := json.Unmarshal(merged, &payload); err != nil {
		t.Fatalf("decode merged: %v", err)
	}
	slugs := make(map[string]struct{}, len(payload.Models))
	for _, model := range payload.Models {
		slugs[model["slug"].(string)] = struct{}{}
	}
	for id := range pinnedEmbeddedCodexModelIDs {
		if _, ok := slugs[id]; !ok {
			t.Errorf("pinned client model %q missing after merge", id)
		}
	}
}

func mustCodexClientModelJSON(t *testing.T, slug string) string {
	t.Helper()
	var payload codexClientModelsPayload
	if err := json.Unmarshal(embeddedCodexClientModelsJSON, &payload); err != nil {
		t.Fatalf("decode embedded client catalog: %v", err)
	}
	for _, model := range payload.Models {
		if model["slug"] == slug {
			data, err := json.Marshal(model)
			if err != nil {
				t.Fatalf("encode %s: %v", slug, err)
			}
			return string(data)
		}
	}
	t.Fatalf("embedded client catalog lacks %s", slug)
	return ""
}
