package registry

import (
	"testing"

	"github.com/MoeForge/moego/json"
)

// Entitlement-gated daybreak models are offered on every Codex tier;
// gpt-6.3-astra on the paid tiers only.
var (
	everyTierPinnedCodexModelIDs = []string{"gpt-daybreak-blue-latest", "gpt-daybreak-red-latest"}
	paidTierPinnedCodexModelIDs  = []string{"gpt-6.3-astra"}
)

func codexTiers(catalog *staticModelsJSON) map[string][]*ModelInfo {
	return map[string][]*ModelInfo{
		"codex-free": catalog.CodexFree,
		"codex-team": catalog.CodexTeam,
		"codex-plus": catalog.CodexPlus,
		"codex-pro":  catalog.CodexPro,
	}
}

func pinnedTiers() map[string][]*ModelInfo {
	tiers := codexTiers(&pinnedModels.Models)
	tiers["claude"] = pinnedModels.Models.Claude
	return tiers
}

func activeTiers() map[string][]*ModelInfo {
	tiers := codexTiers(getModels())
	tiers["claude"] = getModels().Claude
	return tiers
}

// countIDs counts each model id; a count above one is a duplicate.
func countIDs(models []*ModelInfo) map[string]int {
	counts := make(map[string]int, len(models))
	for _, model := range models {
		if model != nil {
			counts[model.ID]++
		}
	}
	return counts
}

func decodeCodexClientSlugs(t *testing.T, data []byte) map[string]int {
	t.Helper()
	var payload codexClientModelsPayload
	if err := json.Unmarshal(data, &payload); err != nil {
		t.Fatalf("decode Codex client catalog: %v", err)
	}
	counts := make(map[string]int, len(payload.Models))
	for _, model := range payload.Models {
		slug, _ := model["slug"].(string)
		counts[slug]++
	}
	return counts
}

func findModel(models []*ModelInfo, id string) *ModelInfo {
	for _, model := range models {
		if model != nil && model.ID == id {
			return model
		}
	}
	return nil
}

func TestPinnedModelsFileIsWellFormed(t *testing.T) {
	for tier, models := range pinnedTiers() {
		for id, n := range countIDs(models) {
			if id == "" || n != 1 {
				t.Errorf("pinned %s lists %q %d times", tier, id, n)
			}
		}
	}
	for tier, models := range codexTiers(&pinnedModels.Models) {
		ids := countIDs(models)
		for _, id := range everyTierPinnedCodexModelIDs {
			if ids[id] != 1 {
				t.Errorf("%s is not pinned in %s", id, tier)
			}
		}
		for _, id := range paidTierPinnedCodexModelIDs {
			if want := tier != "codex-free"; (ids[id] == 1) != want {
				t.Errorf("%s pinned in %s = %v, want %v", id, tier, ids[id] == 1, want)
			}
		}
	}
	if len(pinnedModels.CodexClientModels) == 0 {
		t.Fatal("no pinned Codex client models")
	}
	seen := map[string]bool{}
	for i, model := range pinnedModels.CodexClientModels {
		slug, err := requiredCodexClientModelString(model, "slug")
		if err != nil {
			t.Fatalf("pinned Codex client model %d: %v", i, err)
		}
		if seen[slug] {
			t.Errorf("pinned Codex client model %q listed twice", slug)
		}
		seen[slug] = true
		if err := validateCodexClientModel(model); err != nil {
			t.Errorf("pinned Codex client model %q: %v", slug, err)
		}
	}
	for _, id := range append(append([]string(nil), everyTierPinnedCodexModelIDs...), paidTierPinnedCodexModelIDs...) {
		if !seen[id] {
			t.Errorf("%s is not pinned in the Codex client catalog", id)
		}
	}
}

// The catalogs active after startup hold every pin exactly once, and no
// model twice, whether or not upstream's embedded files already define it.
func TestActiveCatalogsHoldEveryPinOnce(t *testing.T) {
	active := activeTiers()
	for tier, pins := range pinnedTiers() {
		counts := countIDs(active[tier])
		if len(active[tier]) == 0 {
			t.Errorf("active %s is empty", tier)
		}
		for id, n := range counts {
			if n != 1 {
				t.Errorf("active %s lists %q %d times", tier, id, n)
			}
		}
		for _, pin := range pins {
			if counts[pin.ID] != 1 {
				t.Errorf("active %s lacks pinned %q", tier, pin.ID)
			}
		}
	}

	data := GetCodexClientModelsJSON()
	if err := ValidateCodexClientModelsJSON(data); err != nil {
		t.Fatalf("active Codex client catalog is invalid: %v", err)
	}
	slugs := decodeCodexClientSlugs(t, data)
	if len(slugs) == 0 {
		t.Fatal("active Codex client catalog is empty")
	}
	for slug, n := range slugs {
		if n != 1 {
			t.Errorf("active Codex client catalog lists %q %d times", slug, n)
		}
	}
	for _, pin := range pinnedModels.CodexClientModels {
		if slugs[pin["slug"].(string)] != 1 {
			t.Errorf("active Codex client catalog lacks pinned %q", pin["slug"])
		}
	}
}

func TestMergePinnedModelsAddsMissingPinAsClone(t *testing.T) {
	pins := []*ModelInfo{{ID: "claude-opus-5", DisplayName: "Pinned Opus 5"}}
	merged := mergePinnedModels([]*ModelInfo{{ID: "claude-opus-4-8", DisplayName: "Remote 4.8"}}, pins)

	if len(merged) != 2 || merged[1].ID != "claude-opus-5" {
		t.Fatalf("merged = %+v, want the catalog's model plus pinned Opus 5", merged)
	}
	merged[1].DisplayName = "mutated"
	if pins[0].DisplayName != "Pinned Opus 5" {
		t.Fatal("a merged pin must be a clone")
	}
}

func TestMergePinnedModelsPrefersCatalogDefinition(t *testing.T) {
	merged := mergePinnedModels(
		[]*ModelInfo{{ID: "claude-opus-5", DisplayName: "Remote Opus 5"}},
		[]*ModelInfo{{ID: "claude-opus-5", DisplayName: "Pinned Opus 5"}},
	)
	if len(merged) != 1 || merged[0].DisplayName != "Remote Opus 5" {
		t.Fatalf("catalog definition was not kept alone: %+v", merged)
	}
}

// A catalog that lacks gpt-6.3-astra gets the pinned definition on the paid
// tiers only; a catalog that defines it keeps its own, once.
func TestPinnedGPT63AstraBridgesCatalogsThatLackIt(t *testing.T) {
	const id = "gpt-6.3-astra"
	catalog := &staticModelsJSON{
		CodexFree: []*ModelInfo{{ID: "gpt-6.2-sol"}},
		CodexTeam: []*ModelInfo{{ID: "gpt-6.2-astra"}},
		CodexPlus: []*ModelInfo{{ID: "gpt-6.2-astra"}},
		CodexPro:  []*ModelInfo{{ID: id, DisplayName: "Remote 6.3"}, {ID: "gpt-6.2-astra"}},
	}
	if err := preservePinnedEmbeddedModels(catalog); err != nil {
		t.Fatal(err)
	}
	if findModel(catalog.CodexFree, id) != nil {
		t.Errorf("%s leaked into codex-free", id)
	}
	for tier, models := range map[string][]*ModelInfo{"codex-team": catalog.CodexTeam, "codex-plus": catalog.CodexPlus} {
		bridged := findModel(models, id)
		if bridged == nil {
			t.Fatalf("%s missing from %s", id, tier)
		}
		if bridged.Thinking == nil || len(bridged.Thinking.Levels) == 0 || bridged.ContextLength == 0 {
			t.Errorf("%s in %s lost its pinned definition: %+v", id, tier, bridged)
		}
	}
	if n := countIDs(catalog.CodexPro)[id]; n != 1 {
		t.Errorf("codex-pro lists %s %d times, want 1", id, n)
	}
	if got := findModel(catalog.CodexPro, id).DisplayName; got != "Remote 6.3" {
		t.Errorf("codex-pro %s = %q, want the catalog's definition", id, got)
	}
}

func mustPinnedCodexClientModel(t *testing.T, slug string) map[string]any {
	t.Helper()
	for _, model := range pinnedModels.CodexClientModels {
		if model["slug"] == slug {
			return model
		}
	}
	t.Fatalf("no pinned Codex client model %s", slug)
	return nil
}

func mustEmbeddedCodexClientModelJSON(t *testing.T, slug string) string {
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

func TestMergePinnedCodexClientModelsAddsMissingSlugs(t *testing.T) {
	const id = "gpt-6.3-astra"
	catalog := []byte(`{"models":[` + mustEmbeddedCodexClientModelJSON(t, "gpt-5.5") + `]}`)
	merged, err := mergePinnedCodexClientModels(catalog)
	if err != nil {
		t.Fatal(err)
	}
	if err := ValidateCodexClientModelsJSON(merged); err != nil {
		t.Fatalf("merged catalog is invalid: %v", err)
	}
	slugs := decodeCodexClientSlugs(t, merged)
	for _, pin := range pinnedModels.CodexClientModels {
		if slugs[pin["slug"].(string)] != 1 {
			t.Errorf("pinned client model %q missing after merge", pin["slug"])
		}
	}
	var payload codexClientModelsPayload
	if err := json.Unmarshal(merged, &payload); err != nil {
		t.Fatal(err)
	}
	for _, model := range payload.Models {
		if model["slug"] == id && (model["use_responses_lite"] != true || model["context_window"] != float64(272000)) {
			t.Errorf("client catalog %s lost its pinned definition: responses_lite=%v context_window=%v",
				id, model["use_responses_lite"], model["context_window"])
		}
	}

	again, err := mergePinnedCodexClientModels(merged)
	if err != nil || string(again) != string(merged) {
		t.Errorf("merging twice changed the catalog (err %v)", err)
	}
}

// When the catalog already defines a pinned slug (as upstream's embedded
// catalog does from v8.1.22 for gpt-6.3-astra), its definition is kept and
// the slug is not added a second time.
func TestMergePinnedCodexClientModelsKeepsCatalogDefinition(t *testing.T) {
	const id = "gpt-6.3-astra"
	own := map[string]any{}
	for key, value := range mustPinnedCodexClientModel(t, id) {
		own[key] = value
	}
	own["display_name"] = "Catalog 6.3"
	ownJSON, err := json.Marshal(own)
	if err != nil {
		t.Fatal(err)
	}
	merged, err := mergePinnedCodexClientModels([]byte(`{"models":[` + string(ownJSON) + `]}`))
	if err != nil {
		t.Fatal(err)
	}
	if err := ValidateCodexClientModelsJSON(merged); err != nil {
		t.Fatalf("merged catalog is invalid: %v", err)
	}
	if n := decodeCodexClientSlugs(t, merged)[id]; n != 1 {
		t.Fatalf("merged catalog lists %s %d times, want 1", id, n)
	}
	var payload codexClientModelsPayload
	if err := json.Unmarshal(merged, &payload); err != nil {
		t.Fatal(err)
	}
	for _, model := range payload.Models {
		if model["slug"] == id && model["display_name"] != "Catalog 6.3" {
			t.Errorf("%s = %v, want the catalog's definition", id, model["display_name"])
		}
	}
}

func TestMergePinnedCodexClientModelsLeavesEmptyCatalogInvalid(t *testing.T) {
	for _, catalog := range []string{`{"models":[]}`, `not json`} {
		merged, err := mergePinnedCodexClientModels([]byte(catalog))
		if err != nil {
			t.Fatal(err)
		}
		if string(merged) != catalog {
			t.Errorf("merge changed %q into %q", catalog, merged)
		}
		if ValidateCodexClientModelsJSON(merged) == nil {
			t.Errorf("%q validates after merge", catalog)
		}
	}
}
