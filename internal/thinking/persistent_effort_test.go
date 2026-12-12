package thinking_test

import (
	"bytes"
	"strings"
	"testing"

	"github.com/MoeForge/moego/ojson"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/registry"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/thinking"
	_ "github.com/router-for-me/CLIProxyAPI/v8/internal/thinking/provider/codex"
)

func codexPlusModel(t *testing.T, id string, nativeUpdates bool) *registry.ModelInfo {
	t.Helper()
	for _, candidate := range registry.GetCodexPlusModels() {
		if candidate.ID == id {
			info := *candidate
			info.SupportConfigurationUpdate = nativeUpdates
			return &info
		}
	}
	t.Fatalf("missing codex-plus model %s", id)
	return nil
}

// Codex 0.177 keeps "persistent" in its settings and sends "disabled" to the
// Responses API. The shared models catalog lists gpt-6.3-astra only up to max,
// so the level comes from the Codex client catalog.
func TestApplyThinkingPersistentEffortForCatalogModel(t *testing.T) {
	if thinking.HasLevel(codexPlusModel(t, "gpt-6.3-astra", true).Thinking.Levels, "persistent") {
		t.Fatal("test premise: models.json must not list persistent; the client catalog supplies it")
	}
	for _, native := range []bool{true, false} {
		for _, format := range []string{"openai-response", "codex"} {
			for _, tc := range []struct {
				name string
				body string
				want string
			}{
				{
					name: "codex wire value passes unchanged",
					body: `{"model":"gpt-6.3-astra","reasoning":{"effort":"disabled","context":"all_turns"},"input":[{"role":"user","content":"hi"}]}`,
				},
				{
					name: "canonical name is sent with the wire spelling",
					body: `{"reasoning":{"effort":"persistent"},"input":[{"role":"user","content":"hi"}]}`,
					want: `{"reasoning":{"effort":"disabled"},"input":[{"role":"user","content":"hi"}]}`,
				},
			} {
				name := format + "/" + tc.name
				if native {
					name = "native/" + name
				}
				t.Run(name, func(t *testing.T) {
					info := codexPlusModel(t, "gpt-6.3-astra", native)
					got, errApply := thinking.ApplyThinkingWithModelInfo([]byte(tc.body), []byte(tc.body), "gpt-6.3-astra", format, "codex", "codex", info)
					if errApply != nil {
						t.Fatalf("ApplyThinkingWithModelInfo() error = %v", errApply)
					}
					want := tc.want
					if want == "" {
						want = tc.body
					}
					if gotEffort, wantEffort := ojson.GetBytes(got, "reasoning.effort").String(), ojson.Get(want, "reasoning.effort").String(); gotEffort != wantEffort {
						t.Fatalf("reasoning.effort = %q, want %q; body %s", gotEffort, wantEffort, got)
					}
					if native && !bytes.Equal(got, []byte(want)) {
						t.Fatalf("body = %s, want %s", got, want)
					}
				})
			}
		}
	}
}

func TestApplyThinkingPersistentConfigurationUpdates(t *testing.T) {
	info := codexPlusModel(t, "gpt-6.3-astra", true)
	body := `{"reasoning":{"effort":"high"},"input":[{"type":"configuration_update","reasoning":{"effort":"disabled"}},{"role":"user","content":"a"},{"type":"configuration_update","reasoning":{"effort":"persistent"}}]}`
	want := `{"reasoning":{"effort":"high"},"input":[{"type":"configuration_update","reasoning":{"effort":"disabled"}},{"role":"user","content":"a"},{"type":"configuration_update","reasoning":{"effort":"disabled"}}]}`
	got, errApply := thinking.ApplyThinkingWithModelInfo([]byte(body), []byte(body), "gpt-6.3-astra", "openai-response", "codex", "codex", info)
	if errApply != nil {
		t.Fatalf("ApplyThinkingWithModelInfo() error = %v", errApply)
	}
	if string(got) != want {
		t.Fatalf("body = %s, want %s", got, want)
	}

	// SIWC targets collapse updates into the top-level effort after the
	// thinking layer, so the wire spelling must survive the collapse.
	collapsed := thinking.CollapseConfigurationUpdates(got)
	if effort := ojson.GetBytes(collapsed, "reasoning.effort").String(); effort != "disabled" {
		t.Fatalf("collapsed reasoning.effort = %q, want disabled; body %s", effort, collapsed)
	}
	if effort := thinking.ExtractReasoningEffort([]byte(body), "openai-response", "gpt-6.3-astra"); effort != "persistent" {
		t.Fatalf("ExtractReasoningEffort() = %q, want persistent", effort)
	}
}

func TestApplyThinkingPersistentRejectedWithoutCatalogSupport(t *testing.T) {
	body := []byte(`{"reasoning":{"effort":"disabled"},"input":[{"role":"user","content":"hi"}]}`)
	for _, tc := range []struct {
		name        string
		model       string
		providerKey string
	}{
		{name: "model catalog lacks persistent", model: "gpt-6.2-astra", providerKey: "codex"},
		{name: "non-codex provider", model: "gpt-6.3-astra", providerKey: "openai-compat"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			info := codexPlusModel(t, tc.model, true)
			_, errApply := thinking.ApplyThinkingWithModelInfo(body, body, tc.model, "openai-response", "codex", tc.providerKey, info)
			if errApply == nil || !strings.Contains(errApply.Error(), `level "persistent" not supported`) {
				t.Fatalf("ApplyThinkingWithModelInfo() error = %v, want persistent unsupported", errApply)
			}
		})
	}
}

func TestApplyThinkingPersistentFromChatCompletions(t *testing.T) {
	info := codexPlusModel(t, "gpt-6.3-astra", true)
	// The chat-completions translator copies reasoning_effort into reasoning.effort.
	body := []byte(`{"reasoning":{"effort":"persistent"},"input":[{"role":"user","content":"hi"}]}`)
	source := []byte(`{"reasoning_effort":"persistent","messages":[{"role":"user","content":"hi"}]}`)
	got, errApply := thinking.ApplyThinkingWithModelInfo(body, source, "gpt-6.3-astra", "openai", "codex", "codex", info)
	if errApply != nil {
		t.Fatalf("ApplyThinkingWithModelInfo() error = %v", errApply)
	}
	if effort := ojson.GetBytes(got, "reasoning.effort").String(); effort != "disabled" {
		t.Fatalf("reasoning.effort = %q, want disabled; body %s", effort, got)
	}
}
