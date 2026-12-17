package auth

import (
	"context"
	"net/http"
	"strconv"
	"testing"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/executor"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/translator"
)

func TestCodexPlanFreshness(t *testing.T) {
	now := time.Now()
	a := &Auth{ID: "a", Provider: "codex", Metadata: map[string]any{"account_id": "workspace"}}
	plan := CodexPlanUsage{AuthID: a.ID, AccountID: "workspace", ObservedAt: now.Add(-time.Minute), ResetAt: now.Add(time.Hour), HasCapacity: true}
	check := func(want codexPlanRank) {
		t.Helper()
		if got := codexRank(a, plan, now); got != want {
			t.Fatalf("rank %d, want %d", got, want)
		}
	}
	check(codexIncluded)
	a.Quota.ObserveResponseHeadersForProvider("codex", http.Header{
		"X-Codex-Secondary-Used-Percent": {"100.0"},
		"X-Codex-Secondary-Reset-At":     {strconv.FormatInt(now.Add(time.Hour).Unix(), 10)},
	}, now.Add(-30*time.Second))
	check(codexExhausted)
	plan.ObservedAt = now.Add(-time.Second)
	check(codexIncluded)
	a.Quota.ObserveResponseHeadersForProvider("codex", http.Header{
		"X-Codex-Primary-Used-Percent":        {"100"},
		"X-Codex-Primary-Reset-After-Seconds": {"120"},
	}, now)
	check(codexExhausted)
	now = now.Add(2 * time.Minute)
	check(codexIncluded)
	plan.AccountID = "other"
	check(codexUnknown)
	plan.AccountID = "workspace"
	plan.ResetAt = now
	check(codexUnknown)
	plan.ResetAt = now.Add(time.Hour)
	plan.ObservedAt = now.Add(-usageObservationMaxAge - time.Second)
	check(codexUnknown)
}

func TestCodexPlanAffinityAndFallback(t *testing.T) {
	now := time.Now()
	a := &Auth{ID: "a", Provider: "codex", Metadata: map[string]any{"account_id": "a"}}
	b := &Auth{ID: "b", Provider: "codex", Metadata: map[string]any{"account_id": "b"}}
	auths := []*Auth{a, b}
	usage := &UsageAwareSelector{}
	usage.SetUsageSnapshotProvider(usageSnapshotProviderFunc(func() []AccountUsage {
		return []AccountUsage{
			{Provider: "codex", OK: true, CodexPlan: CodexPlanUsage{AuthID: "a", AccountID: "a", ObservedAt: now, ResetAt: now.Add(time.Hour)}},
			{Provider: "codex", OK: true, CodexPlan: CodexPlanUsage{AuthID: "b", AccountID: "b", ObservedAt: now, ResetAt: now.Add(time.Hour), HasCapacity: true}},
		}
	}))
	pick := func(s Selector, opts executor.Options, want *Auth) {
		t.Helper()
		got, err := s.Pick(context.Background(), "codex", "model", opts, auths)
		if err != nil || got != want {
			t.Fatalf("pick failed: want %s, got expected account %t, err %v", want.ID, got == want, err)
		}
	}
	affinity := NewSessionAffinitySelector(usage)
	defer affinity.Stop()
	never := NewSessionAffinitySelectorWithConfig(SessionAffinityConfig{Fallback: usage, RebindOn: SessionAffinityRebindOnNever})
	defer never.Stop()
	session := executor.Options{Headers: http.Header{"Session-Id": {"bound"}}}
	lcp := executor.Options{SourceFormat: translator.FormatOpenAI, OriginalRequest: []byte(`{"messages":[{"role":"system","content":"stable"},{"role":"user","content":"first"}]}`), Metadata: map[string]any{executor.CallerScopeMetadataKey: "caller"}}
	b.ModelStates = map[string]*ModelState{"model": {Unavailable: true, NextRetryAfter: now.Add(time.Hour)}}
	pick(usage, executor.Options{}, a)
	pick(never, session, a)
	pick(affinity, lcp, a)
	if lcp.Metadata[executor.LCPAffinitySessionIDMetadataKey] == nil {
		t.Fatal("missing prefix binding")
	}
	b.ModelStates = nil
	pick(never, session, a)
	pick(affinity, lcp, b)
	if lcp.Metadata[executor.CrossAccountFailoverMetadataKey] != true {
		t.Fatal("missing cross-account failover marker")
	}
}
