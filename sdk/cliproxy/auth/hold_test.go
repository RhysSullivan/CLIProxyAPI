package auth

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v8/internal/registry"
	cliproxyexecutor "github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/executor"
)

type holdRecorder struct {
	used   []string
	during func()
}

func (*holdRecorder) Identifier() string { return "codex" }
func (e *holdRecorder) Execute(_ context.Context, auth *Auth, _ cliproxyexecutor.Request, _ cliproxyexecutor.Options) (cliproxyexecutor.Response, error) {
	e.used = append(e.used, auth.ID)
	if e.during != nil {
		e.during()
	}
	return cliproxyexecutor.Response{Payload: []byte("{}")}, nil
}
func (*holdRecorder) ExecuteStream(context.Context, *Auth, cliproxyexecutor.Request, cliproxyexecutor.Options) (*cliproxyexecutor.StreamResult, error) {
	return nil, nil
}
func (*holdRecorder) Refresh(_ context.Context, auth *Auth) (*Auth, error) { return auth, nil }
func (*holdRecorder) CountTokens(context.Context, *Auth, cliproxyexecutor.Request, cliproxyexecutor.Options) (cliproxyexecutor.Response, error) {
	return cliproxyexecutor.Response{}, nil
}
func (*holdRecorder) HttpRequest(context.Context, *Auth, *http.Request) (*http.Response, error) {
	return nil, nil
}

func holdManager(t *testing.T, selector Selector, ids ...string) (*Manager, *holdRecorder) {
	t.Helper()
	withQuotaCooldownEnabled(t)
	m, e := NewManager(nil, selector, nil), &holdRecorder{}
	m.RegisterExecutor(e)
	for _, id := range ids {
		registry.GetGlobalRegistry().RegisterClient(id, "codex", []*registry.ModelInfo{{ID: "hold-a"}, {ID: "hold-b"}})
		if _, err := m.Register(context.Background(), &Auth{ID: id, Provider: "codex", Status: StatusActive, Metadata: map[string]any{"access_token": "one"}}); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { registry.GetGlobalRegistry().UnregisterClient(id); holds.Delete(id) })
	}
	return m, e
}

// Nothing that happens to the account ends its hold or stops a new one, and the hold changes nothing about the account.
func TestHoldStandsBesideTheAccountsOwnState(t *testing.T) {
	ctx, id := context.Background(), "hold-own-state"
	m, _ := holdManager(t, nil, id)
	until, retry := time.Now().Add(30*time.Hour), 72*time.Hour
	before, _ := m.GetByID(id)
	if got := m.HoldAccount(id, until); got != "held" {
		t.Fatal(got)
	}
	if after, _ := m.GetByID(id); after.Generation != before.Generation || !after.UpdatedAt.Equal(before.UpdatedAt) || after.Failed != before.Failed || after.Quota.Exceeded {
		t.Fatalf("the hold changed the account: %+v", after)
	}
	held := func(when string) {
		t.Helper()
		if at := m.RoutingAvailability(id, time.Now()); at.Status != "blocked" || at.Reason != "held" || at.RetryAt == nil || !at.RetryAt.Equal(until) {
			t.Fatalf("%s: %+v", when, at)
		}
		if _, err := m.scheduler.pickSingle(ctx, "codex", "hold-a", cliproxyexecutor.Options{}, nil); err == nil {
			t.Fatalf("%s: the scheduler still picks it", when)
		}
	}
	held("held")
	m.MarkResult(ctx, Result{AuthID: id, Provider: "codex", Model: "hold-a", Success: true, CompletedResponse: true})
	held("after an answer that was running")
	m.MarkResult(ctx, Result{AuthID: id, Provider: "codex", Model: "hold-a", Error: &Error{HTTPStatus: 503, Message: "late"}})
	held("after a late error")
	renewed, _ := m.GetByID(id)
	renewed.Metadata["access_token"] = "two"
	if _, err := m.Update(ctx, renewed); err != nil {
		t.Fatal(err)
	}
	held("after a renewed sign-in")
	if got := m.HoldAccount(id, until); got != "held" {
		t.Fatalf("held again after a renewed sign-in: %s", got)
	}
	m.ReleaseWaitingAccount(ctx, id)
	held("after the command for empty marks")

	// An empty plan under the hold survives its end.
	m.MarkResult(ctx, Result{AuthID: id, Provider: "codex", CredentialScope: true, CredentialVersion: renewed.CredentialVersion, RetryAfter: &retry, Error: &Error{HTTPStatus: 429, Message: `{"error":{"type":"usage_limit_reached"}}`}})
	if !m.EndHold(id) || m.EndHold(id) {
		t.Fatal("a hold ends once")
	}
	if at := m.RoutingAvailability(id, time.Now()); at.Status != "blocked" || at.Reason != "credential_quota" {
		t.Fatalf("the empty plan was forgotten: %+v", at)
	}
}

// A chat that is bound to the held account moves, its running answer finishes, and nothing waits for the hold.
func TestHoldMovesABoundChat(t *testing.T) {
	for _, mode := range []string{"", "quota"} {
		selector := NewSessionAffinitySelectorWithConfig(SessionAffinityConfig{Fallback: &UsageAwareSelector{}, RebindOn: mode})
		t.Cleanup(selector.Stop)
		m, e := holdManager(t, selector, "hold-one", "hold-two")
		turn := func(metadata map[string]any) error {
			_, err := m.Execute(context.Background(), []string{"codex"}, cliproxyexecutor.Request{Model: "hold-a"}, cliproxyexecutor.Options{Headers: http.Header{"X-Session-Id": {"chat-" + mode}}, Metadata: metadata})
			return err
		}
		e.during = func() {
			if len(e.used) == 2 {
				m.HoldAccount(e.used[0], time.Now().Add(time.Hour))
			}
		}
		for range 4 {
			if err := turn(nil); err != nil {
				t.Fatal(err)
			}
		}
		if e.used[0] != e.used[1] || e.used[2] == e.used[1] || e.used[3] != e.used[2] {
			t.Fatalf("%q: the chat ran on %v", mode, e.used)
		}
		start := time.Now()
		if err := turn(map[string]any{cliproxyexecutor.PinnedAuthMetadataKey: e.used[0]}); statusCodeFromError(err) != 429 || time.Since(start) > time.Second {
			t.Fatalf("an open connection to the held account gets %v after %v, want 429 at once", err, time.Since(start))
		}
		// It is free again to the second, without anyone ending the hold.
		m.HoldAccount(e.used[0], time.Now().Add(time.Second))
		time.Sleep(1100 * time.Millisecond)
		if _, err := m.scheduler.pickSingle(context.Background(), "codex", "hold-a", cliproxyexecutor.Options{}, map[string]struct{}{e.used[2]: {}}); err != nil {
			t.Fatal(err)
		}
		m.EndHold(e.used[0])
	}
}
