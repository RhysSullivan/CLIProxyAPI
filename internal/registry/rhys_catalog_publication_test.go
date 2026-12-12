package registry

import (
	"testing"

	"github.com/MoeForge/moego/json"
)

func pinnedIDs(models []*ModelInfo) map[string]bool {
	ids := make(map[string]bool, len(models))
	for _, model := range models {
		ids[model.ID] = true
	}
	return ids
}

// Exercise v8's actual publication boundary: a remote catalog without the
// pins still publishes every pin, in exactly the tiers that pin it, once.
func TestCatalogPublicationPreservesPersonalModelPins(t *testing.T) {
	original := getModels()
	t.Cleanup(func() {
		modelsCatalogStore.mu.Lock()
		modelsCatalogStore.data = original
		modelsCatalogStore.mu.Unlock()
	})
	var remote staticModelsJSON
	if err := json.Unmarshal(embeddedModelsJSON, &remote); err != nil {
		t.Fatal(err)
	}
	withoutPins := func(models []*ModelInfo, pins map[string]bool) []*ModelInfo {
		var out []*ModelInfo
		for _, model := range models {
			if !pins[model.ID] {
				out = append(out, model)
			}
		}
		return out
	}
	allPins := map[string]bool{}
	for _, models := range pinnedTiers() {
		for id := range pinnedIDs(models) {
			allPins[id] = true
		}
	}
	remote.Claude = withoutPins(remote.Claude, allPins)
	remote.CodexFree = withoutPins(remote.CodexFree, allPins)
	remote.CodexTeam = withoutPins(remote.CodexTeam, allPins)
	remote.CodexPlus = withoutPins(remote.CodexPlus, allPins)
	remote.CodexPro = withoutPins(remote.CodexPro, allPins)
	payload, err := json.Marshal(remote)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := generalCatalogUpdater.publish(payload); err != nil {
		t.Fatal(err)
	}
	published := activeTiers()
	for tier, pins := range pinnedTiers() {
		tierPins := pinnedIDs(pins)
		counts := countIDs(published[tier])
		for id := range allPins {
			if tierPins[id] && counts[id] != 1 {
				t.Errorf("publication lists pinned model %s %d times in %s, want 1", id, counts[id], tier)
			}
			if !tierPins[id] && counts[id] != 0 {
				t.Errorf("publication added pinned model %s to %s, which does not pin it", id, tier)
			}
		}
	}
}

func TestCodexClientPublicationPreservesPersonalModelPins(t *testing.T) {
	original := GetCodexClientModelsJSON()
	t.Cleanup(func() {
		if _, err := loadCodexClientModelsFromBytes(original, "cleanup"); err != nil {
			t.Error(err)
		}
	})
	pinned := map[string]bool{}
	for _, pin := range pinnedModels.CodexClientModels {
		pinned[pin["slug"].(string)] = true
	}
	var remote codexClientModelsPayload
	if err := json.Unmarshal(embeddedCodexClientModelsJSON, &remote); err != nil {
		t.Fatal(err)
	}
	var filtered []map[string]any
	for _, m := range remote.Models {
		if !pinned[m["slug"].(string)] {
			filtered = append(filtered, m)
		}
	}
	remote.Models = filtered
	payload, err := json.Marshal(remote)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := codexCatalogUpdater.publish(payload); err != nil {
		t.Fatal(err)
	}
	slugs := decodeCodexClientSlugs(t, GetCodexClientModelsJSON())
	for slug := range pinned {
		if slugs[slug] != 1 {
			t.Errorf("publication lists pinned client model %s %d times, want 1", slug, slugs[slug])
		}
	}
}
