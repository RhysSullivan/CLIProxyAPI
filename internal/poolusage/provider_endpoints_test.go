package poolusage

import (
	"testing"

	"github.com/router-for-me/CLIProxyAPI/v8/internal/config"
)

// The usage bases follow provider-endpoints changed by a config reload,
// without rebuilding the handler.
func TestUsageBaseFollowsProviderEndpointsReload(t *testing.T) {
	t.Setenv("POOL_USAGE_ANTHROPIC_BASE_URL", "")
	t.Setenv("POOL_USAGE_CODEX_BASE_URL", "")
	t.Cleanup(func() { config.SetProviderEndpoints(config.ProviderEndpoints{}) })

	h := newHandler(t.TempDir(), handlerOptions{liveBases: true, startLoop: false})
	defer h.Stop()
	if got := h.usageBase("claude"); got != defaultAnthropicBase {
		t.Fatalf("claude default = %q, want %q", got, defaultAnthropicBase)
	}
	if got := h.usageBase("codex"); got != defaultCodexBase {
		t.Fatalf("codex default = %q, want %q", got, defaultCodexBase)
	}

	config.SetProviderEndpoints(config.ProviderEndpoints{
		Claude: config.ClaudeProviderEndpoints{UsageBaseURL: "http://127.0.0.1:9/"},
		Codex:  config.CodexProviderEndpoints{UsageBaseURL: "http://127.0.0.1:10"},
	})
	if got := h.usageBase("claude"); got != "http://127.0.0.1:9" {
		t.Fatalf("claude after reload = %q", got)
	}
	if got := h.usageBase("codex"); got != "http://127.0.0.1:10" {
		t.Fatalf("codex after reload = %q", got)
	}

	t.Setenv("POOL_USAGE_CODEX_BASE_URL", "http://127.0.0.1:11")
	if got := h.usageBase("codex"); got != "http://127.0.0.1:11" {
		t.Fatalf("env should win over provider-endpoints, got %q", got)
	}
}
