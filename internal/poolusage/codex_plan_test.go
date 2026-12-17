package poolusage

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	coreauth "github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/auth"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/executor"
)

func TestCodexPlanBeforeCredits(t *testing.T) {
	dir := t.TempDir()
	var auths []*coreauth.Auth
	for _, id := range []string{"a", "b", "c"} {
		filename := "codex-" + id + "-pro.json"
		writeAuthFile(t, dir, filename, fmt.Sprintf(`{"access_token":"synthetic","account_id":%q,"email":"same@example.test"}`, id))
		auths = append(auths, &coreauth.Auth{ID: filename, Provider: "codex", Metadata: map[string]any{"account_id": id, "email": "same@example.test"}})
	}
	reset := time.Now().Add(time.Hour).Unix()
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := r.Header.Get("ChatGPT-Account-Id")
		used := 25
		if id == "a" {
			used = 100
		}
		_, _ = fmt.Fprintf(w, `{"account_id":%q,"credits":{"has_credits":true},"rate_limit":{"allowed":%t,"limit_reached":%t,"primary_window":{"used_percent":%d,"limit_window_seconds":604800,"reset_at":%d},"secondary_window":null}}`, id, used < 100, used == 100, used, reset)
	}))
	defer upstream.Close()
	h := newHandler(dir, handlerOptions{client: upstream.Client(), codexBase: upstream.URL})
	h.refreshDue(context.Background(), true)
	usage := &coreauth.UsageAwareSelector{}
	usage.SetUsageSnapshotProvider(h)
	affinity := coreauth.NewSessionAffinitySelector(usage)
	defer affinity.Stop()
	pick := func(t *testing.T, selector coreauth.Selector, candidates []*coreauth.Auth, opts executor.Options, want *coreauth.Auth) {
		t.Helper()
		got, err := selector.Pick(context.Background(), "mixed", "test-model", opts, candidates)
		if err != nil || got == nil {
			t.Fatalf("pick failed: %v", err)
		}
		if got.ID != want.ID {
			t.Fatalf("pick = %s, want %s", got.ID, want.ID)
		}
	}
	t.Run("round robin within plans", func(t *testing.T) {
		for _, want := range []int{1, 2, 1} {
			pick(t, usage, auths, executor.Options{}, auths[want])
		}
	})
	t.Run("sticky credit fallback moves back to a plan", func(t *testing.T) {
		opts := executor.Options{Headers: http.Header{"Session-Id": {"test-session"}}}
		pick(t, affinity, auths[:1], opts, auths[0])
		pick(t, affinity, auths[:2], opts, auths[1])
		pick(t, affinity, auths, opts, auths[1])
	})
}
