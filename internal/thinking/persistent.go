package thinking

import (
	"strings"

	"github.com/router-for-me/CLIProxyAPI/v8/internal/registry"
)

// responsesPersistentWireEffort is the Responses API reasoning.effort value for
// LevelPersistent. Codex keeps "persistent" in its settings and model catalog
// but sends "disabled" to the Responses API.
const responsesPersistentWireEffort = "disabled"

// canonicalResponsesEffort maps a Responses reasoning.effort wire value to its
// canonical level name. Every other value is returned unchanged.
func canonicalResponsesEffort(effort string) string {
	if strings.EqualFold(strings.TrimSpace(effort), responsesPersistentWireEffort) {
		return string(LevelPersistent)
	}
	return effort
}

// ResponsesWireEffort maps a canonical level to the reasoning.effort value the
// Responses API accepts. Only LevelPersistent is spelled differently.
func ResponsesWireEffort(level ThinkingLevel) string {
	if strings.EqualFold(strings.TrimSpace(string(level)), string(LevelPersistent)) {
		return responsesPersistentWireEffort
	}
	return string(level)
}

// withCodexCatalogPersistentLevel adds LevelPersistent to a Codex model whose
// Codex client catalog advertises it. The shared models catalog lists only the
// standard effort levels and wins over embedded entries on every refresh,
// while the client catalog mirrors OpenAI's live supported_reasoning_levels.
// Other client-only presets such as "ultra" are resolved by the client to a
// standard level before the request is sent, so they are not added.
func withCodexCatalogPersistentLevel(modelInfo *registry.ModelInfo, providerKey string) *registry.ModelInfo {
	if providerKey != "codex" || modelInfo == nil || modelInfo.UserDefined || modelInfo.Thinking == nil {
		return modelInfo
	}
	if HasLevel(modelInfo.Thinking.Levels, string(LevelPersistent)) {
		return modelInfo
	}
	if !HasLevel(registry.CodexClientModelThinkingLevels(modelInfo.ID), string(LevelPersistent)) {
		return modelInfo
	}
	augmented, support := *modelInfo, *modelInfo.Thinking
	support.Levels = append(append([]string(nil), modelInfo.Thinking.Levels...), string(LevelPersistent))
	augmented.Thinking = &support
	return &augmented
}
