package poolusage

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v8/internal/registry"
	coreauth "github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/auth"
)

type renewalExecutor struct {
	coreauth.ProviderExecutor
	provider string
	calls    int
	renew    func(*coreauth.Auth) (*coreauth.Auth, error)
}

func (e *renewalExecutor) Identifier() string { return e.provider }

func (e *renewalExecutor) Refresh(_ context.Context, auth *coreauth.Auth) (*coreauth.Auth, error) {
	e.calls++
	return e.renew(auth)
}

// A waiting account gets no requests, so the usage pass has to renew its refused token.
func TestRefusedUsageRenewsOnlyWaitingAccounts(t *testing.T) {
	ctx := context.Background()
	transient := errors.New("synthetic network error")
	ended := &coreauth.Error{HTTPStatus: http.StatusUnauthorized, Code: "invalid_grant", Message: `{"error":"invalid_grant"}`}
	for _, tc := range []struct {
		name, provider string
		waiting        bool
		status         int   // answer to the usage request with the old token
		renewErr       error // answer to the renewal
		calls          [4]int
		routing        string
	}{
		{"plan changed", "codex", true, 401, nil, [4]int{0, 1, 1, 1}, "credential_quota"},
		{"claude has its scheduled renewal", "claude", true, 401, nil, [4]int{}, "credential_quota"},
		{"working account", "codex", false, 401, nil, [4]int{}, ""},
		{"provider error", "codex", true, 500, nil, [4]int{}, "credential_quota"},
		{"forbidden", "codex", true, 403, nil, [4]int{}, "credential_quota"},
		{"renewal fails for now", "codex", true, 401, transient, [4]int{0, 1, 1, 2}, "credential_quota"},
		{"sign-in ended", "codex", true, 401, ended, [4]int{0, 1, 1, 1}, "sign_in_required"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			id := tc.provider + "-user@example.test.json"
			dir, now := t.TempDir(), time.Now()
			file := func(token string) {
				writeAuthFile(t, dir, id, fmt.Sprintf(`{"access_token":%q,"refresh_token":"r","account_id":"workspace"}`, token))
			}
			file("old")
			m := coreauth.NewManager(nil, nil, nil)
			executor := &renewalExecutor{provider: tc.provider, renew: func(auth *coreauth.Auth) (*coreauth.Auth, error) {
				if tc.renewErr != nil {
					return nil, tc.renewErr
				}
				auth.Metadata["access_token"], auth.Metadata["refresh_token"] = "new", "r2"
				file("new")
				return auth, nil
			}}
			m.RegisterExecutor(executor)
			if _, err := m.Register(ctx, &coreauth.Auth{ID: id, Provider: tc.provider, Metadata: map[string]any{"access_token": "old", "refresh_token": "r", "account_id": "workspace",
				"expired": now.Add(200 * time.Hour).Format(time.RFC3339)}}); err != nil {
				t.Fatal(err)
			}
			m.StartAutoRefresh(ctx, 24*time.Hour)
			t.Cleanup(m.StopAutoRefresh)
			registry.GetGlobalRegistry().RegisterClient(id, tc.provider, []*registry.ModelInfo{{ID: "test-model"}})
			t.Cleanup(func() { registry.GetGlobalRegistry().UnregisterClient(id) })
			if tc.waiting {
				retry := 72 * time.Hour
				m.MarkResult(ctx, coreauth.Result{AuthID: id, Provider: tc.provider, Model: "test-model", CredentialScope: true, RetryAfter: &retry,
					Error: &coreauth.Error{HTTPStatus: 429, Message: `{"error":{"type":"usage_limit_reached"}}`}})
			}
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Header.Get("Authorization") == "Bearer old" {
					w.WriteHeader(tc.status)
					return
				}
				_, _ = w.Write([]byte(`{}`)) // readable, but no confirmation of room
			}))
			t.Cleanup(upstream.Close)
			h := newHandler(dir, handlerOptions{manager: m, client: upstream.Client(), codexBase: upstream.URL, anthropicBase: upstream.URL, now: func() time.Time { return now }})
			for i, after := range []time.Duration{0, 59 * time.Minute, time.Minute, 119 * time.Minute} {
				now = now.Add(after)
				h.refreshDue(ctx, true)
				h.renewals.Wait()
				if executor.calls != tc.calls[i] {
					t.Fatalf("pass %d: %d renewals, want %d", i, executor.calls, tc.calls[i])
				}
			}
			if a := accountByProvider(t, getUsageAccounts(t, h), tc.provider); a.Routing.Reason != tc.routing {
				t.Fatalf("routing=%+v, want reason %q", a.Routing, tc.routing)
			}
		})
	}
}

// Two refusals count only for the same token, and only while the account waits.
func TestClaimRenewalNeedsTwoRefusalsOfOneToken(t *testing.T) {
	now := time.Now()
	h := &Handler{now: func() time.Time { return now }, accounts: map[string]*accountState{"a": {}}}
	for i, step := range []struct {
		token         string
		refused, want bool
	}{{"A", true, false}, {"B", true, false}, {"B", false, false}, {"B", true, false}, {"B", true, true}, {"B", true, false}} {
		if got := h.claimRenewal("a", step.token, step.refused); got != step.want {
			t.Fatalf("step %d: claimed=%t, want %t", i, got, step.want)
		}
	}
}
