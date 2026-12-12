package registry

import (
	_ "embed"
	"fmt"

	"github.com/MoeForge/moego/json"
)

// Models this build ships before the catalogs it loads define them. The
// daybreak models are gated by account entitlement (Trusted Access for Cyber)
// and the shared catalogs never list them; gpt-6.3-astra launched before the
// shared catalogs published it.
//
// The pins live in their own file, never in upstream's models.json or
// codex_client_models.json. Every catalog that becomes active (the embedded
// one at startup, a remote refresh, a local file) gets each pinned model that
// it lacks, matched by id (models.json, per tier) or slug (the Codex client
// catalog). A definition already in the catalog always wins, so when upstream
// or the remote catalog publishes a pinned model the pin stops having effect
// and can be removed.
//
//go:embed models/pinned_models.json
var pinnedModelsJSON []byte

type pinnedModelsPayload struct {
	// Models has the shape of models.json; only claude and the codex tiers are read.
	Models staticModelsJSON `json:"models"`
	// CodexClientModels are entries of codex_client_models.json's "models".
	CodexClientModels []map[string]any `json:"codex_client_models"`
}

var pinnedModels = mustParsePinnedModels(pinnedModelsJSON)

func mustParsePinnedModels(data []byte) pinnedModelsPayload {
	var pins pinnedModelsPayload
	if err := json.Unmarshal(data, &pins); err != nil {
		panic(fmt.Sprintf("registry: parse models/pinned_models.json: %v", err))
	}
	return pins
}

// preservePinnedEmbeddedModels adds the pinned models a catalog lacks.
func preservePinnedEmbeddedModels(catalog *staticModelsJSON) error {
	if catalog == nil {
		return fmt.Errorf("pin models: catalog is nil")
	}
	mergePinnedTiers(catalog, &pinnedModels.Models)
	return nil
}

// mergePinnedTiers adds, tier by tier, each pinned model whose id the tier lacks.
func mergePinnedTiers(catalog, pins *staticModelsJSON) {
	catalog.Claude = mergePinnedModels(catalog.Claude, pins.Claude)
	catalog.CodexFree = mergePinnedModels(catalog.CodexFree, pins.CodexFree)
	catalog.CodexTeam = mergePinnedModels(catalog.CodexTeam, pins.CodexTeam)
	catalog.CodexPlus = mergePinnedModels(catalog.CodexPlus, pins.CodexPlus)
	catalog.CodexPro = mergePinnedModels(catalog.CodexPro, pins.CodexPro)
}

// mergePinnedModels appends clones of the pinned models whose id models lacks.
func mergePinnedModels(models, pins []*ModelInfo) []*ModelInfo {
	present := make(map[string]struct{}, len(models)+len(pins))
	for _, model := range models {
		if model != nil {
			present[model.ID] = struct{}{}
		}
	}
	for _, pin := range pins {
		if pin == nil {
			continue
		}
		if _, exists := present[pin.ID]; exists {
			continue
		}
		models = append(models, cloneModelInfo(pin))
		present[pin.ID] = struct{}{}
	}
	return models
}

// mergePinnedCodexClientModels adds the pinned Codex client models whose slug
// the catalog lacks. A catalog that does not decode, or has no models, is
// returned unchanged so that its own validation rejects it.
func mergePinnedCodexClientModels(catalog []byte) ([]byte, error) {
	return mergeCodexClientModels(catalog, pinnedModels.CodexClientModels)
}

func mergeCodexClientModels(catalog []byte, pins []map[string]any) ([]byte, error) {
	if len(pins) == 0 {
		return catalog, nil
	}
	var payload codexClientModelsPayload
	if err := json.Unmarshal(catalog, &payload); err != nil || len(payload.Models) == 0 {
		return catalog, nil
	}
	present := make(map[string]struct{}, len(payload.Models)+len(pins))
	for _, model := range payload.Models {
		if slug, ok := model["slug"].(string); ok {
			present[slug] = struct{}{}
		}
	}
	added := false
	for _, pin := range pins {
		slug, _ := pin["slug"].(string)
		if _, exists := present[slug]; exists {
			continue
		}
		payload.Models = append(payload.Models, pin)
		present[slug] = struct{}{}
		added = true
	}
	if !added {
		return catalog, nil
	}
	merged, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("pin Codex client models: encode catalog: %w", err)
	}
	return merged, nil
}
