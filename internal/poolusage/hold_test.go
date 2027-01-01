package poolusage

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v8/internal/registry"
	coreauth "github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/auth"
	cliproxyexecutor "github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/executor"
)

func TestHoldSendsWorkPastOneCodexAccountUntilItsTime(t *testing.T) {
	ctx, now := context.Background(), time.Now()
	dir := t.TempDir()
	m := coreauth.NewManager(nil, nil, nil)
	h := newHandler(dir, handlerOptions{manager: m, now: time.Now})
	index := map[string]string{}
	add := func(name, provider string) {
		id := name + ".json"
		writeAuthFile(t, dir, id, `{"access_token":"a","refresh_token":"r","account_id":"workspace","email":"`+name+`@example.test"}`)
		if _, err := m.Register(ctx, &coreauth.Auth{ID: id, Provider: provider, Metadata: map[string]any{"access_token": "a", "refresh_token": "r", "account_id": "workspace"}}); err != nil {
			t.Fatal(err)
		}
		registry.GetGlobalRegistry().RegisterClient(id, provider, []*registry.ModelInfo{{ID: "test-model"}})
		t.Cleanup(func() { registry.GetGlobalRegistry().UnregisterClient(id) })
		auth, _ := m.GetByID(id)
		index[name] = auth.EnsureIndex()
		h.accounts[id] = &accountState{Meta: authAccount{Filename: id, Provider: accountProvider(provider)}}
	}
	add("codex-kept", "codex")
	add("codex-other", "codex")
	add("codex-empty", "codex")
	add("claude-one", "claude")
	retry := 72 * time.Hour
	m.MarkResult(ctx, coreauth.Result{AuthID: "codex-empty.json", Provider: "codex", CredentialScope: true, RetryAfter: &retry,
		Error: &coreauth.Error{HTTPStatus: 429, Message: `{"error":{"type":"usage_limit_reached"}}`}})
	status := func(name string) string { return m.RoutingAvailability(name+".json", time.Now()).Status }
	until := now.Add(36 * time.Hour).Truncate(time.Second)
	socket := filepath.Join(dir, "private", "s")
	if err := errors.Join(os.Mkdir(filepath.Dir(socket), 0o700), h.serveClear(ctx, socket)); err != nil {
		t.Fatal(err)
	}
	say := func(line string) string {
		conn, err := net.Dial("unix", socket)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = conn.Close() }()
		if _, err = fmt.Fprintln(conn, line); err != nil {
			t.Fatal(err)
		}
		answer, err := io.ReadAll(conn)
		if err != nil {
			t.Fatal(err)
		}
		return strings.TrimSpace(string(answer))
	}
	hold := func(name string, at time.Time) string {
		seconds := int64(0)
		if !at.IsZero() {
			seconds = at.Unix()
		}
		return say(fmt.Sprintf("hold %d %s test", seconds, index[name]))
	}

	for _, step := range []struct {
		name string
		at   time.Time
		want string
	}{
		{"codex-kept", now.Add(-time.Minute), "refused: the time must lie within the next 7 days"},
		{"codex-kept", now.Add(8 * 24 * time.Hour), "refused: the time must lie within the next 7 days"},
		{"claude-one", until, "refused: only a Codex account can be held"},
		{"codex-empty", until, "held"},
		{"codex-kept", until.Add(time.Hour), "held"},
		{"codex-kept", until, "held"},
	} {
		if got := hold(step.name, step.at); got != step.want {
			t.Fatalf("%s until %v: %q, want %q", step.name, step.at, got, step.want)
		}
	}
	if status("codex-kept") != "blocked" || status("codex-other") != "ready" || status("claude-one") != "ready" {
		t.Fatalf("kept=%s other=%s claude=%s", status("codex-kept"), status("codex-other"), status("claude-one"))
	}
	if at := m.RoutingAvailability("codex-kept.json", time.Now()); at.Reason != "held" || at.RetryAt == nil || !at.RetryAt.Equal(until) {
		t.Fatalf("%+v, want held until %v", at, until)
	}
	// An account that is empty anyway keeps its own block after the hold.
	if got := hold("codex-empty", time.Time{}); got != "hold ended" || m.RoutingAvailability("codex-empty.json", time.Now()).Reason != "credential_quota" {
		t.Fatalf("%q: %+v", got, m.RoutingAvailability("codex-empty.json", time.Now()))
	}

	// An answer that was running, a usage report with room and the command for empty marks leave the hold alone.
	m.MarkResult(ctx, coreauth.Result{AuthID: "codex-kept.json", Provider: "codex", Model: "test-model", Success: true, CompletedResponse: true})
	m.ReconcileCodexUsage(ctx, "codex-kept.json", "a", "workspace", time.Now())
	if got := say(index["codex-kept"] + " test"); !strings.HasPrefix(got, "refused: not marked") || status("codex-kept") != "blocked" {
		t.Fatal("something else ended the hold")
	}

	// New work goes to the other account, also from a chat that was on the held one.
	used := map[string]int{}
	m.RegisterExecutor(holdExecutor{used: used})
	for range 6 {
		if _, err := m.Execute(ctx, []string{"codex"}, cliproxyexecutor.Request{Model: "test-model"}, cliproxyexecutor.Options{}); err != nil {
			t.Fatal(err)
		}
	}
	if fmt.Sprint(used) != "map[codex-other.json:6]" {
		t.Fatalf("work went to %v", used)
	}

	// It ends at once by hand, twice in a row, without the spacing of cleared marks.
	for range 2 {
		if got := hold("codex-kept", time.Time{}); got != "hold ended" || status("codex-kept") != "ready" {
			t.Fatalf("%q, %s", got, status("codex-kept"))
		}
		if got := hold("codex-kept", until); got != "held" {
			t.Fatal(got)
		}
	}
	for line, want := range map[string]string{
		"hold 0 " + index["codex-other"] + " test": "no hold",
		"hold soon " + index["codex-kept"] + " x":  "refused: no time",
		"hold 9 " + index["codex-kept"]:            "refused: say who asks",
		"hold 9 0a x":                              "refused: no such account",
	} {
		if got := say(line); got != want {
			t.Fatalf("%q: %q, want %q", line, got, want)
		}
	}

	// And by itself, to the second.
	for at, want := range map[time.Time]string{until.Add(-time.Second): "blocked", until: "ready"} {
		if got := m.RoutingAvailability("codex-kept.json", at).Status; got != want {
			t.Fatalf("at %v: %s, want %s", at, got, want)
		}
	}
}

type holdExecutor struct{ used map[string]int }

func (holdExecutor) Identifier() string { return "codex" }
func (e holdExecutor) Execute(_ context.Context, auth *coreauth.Auth, _ cliproxyexecutor.Request, _ cliproxyexecutor.Options) (cliproxyexecutor.Response, error) {
	e.used[auth.ID]++
	return cliproxyexecutor.Response{Payload: []byte("{}")}, nil
}
func (holdExecutor) ExecuteStream(context.Context, *coreauth.Auth, cliproxyexecutor.Request, cliproxyexecutor.Options) (*cliproxyexecutor.StreamResult, error) {
	return nil, nil
}
func (holdExecutor) Refresh(_ context.Context, auth *coreauth.Auth) (*coreauth.Auth, error) {
	return auth, nil
}
func (holdExecutor) CountTokens(context.Context, *coreauth.Auth, cliproxyexecutor.Request, cliproxyexecutor.Options) (cliproxyexecutor.Response, error) {
	return cliproxyexecutor.Response{}, nil
}
func (holdExecutor) HttpRequest(context.Context, *coreauth.Auth, *http.Request) (*http.Response, error) {
	return nil, nil
}
