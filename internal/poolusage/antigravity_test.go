package poolusage

import (
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/MoeForge/moego/ojson"
)

type quotaTransport func(*http.Request) (*http.Response, error)

func (f quotaTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestAntigravityModelUsage(t *testing.T) {
	dir := t.TempDir()
	writeAuthFile(t, dir, "antigravity-hash.json", `{"type":"antigravity","email":"agent@example.test","access_token":"test-only","project_id":"test-project","current_tier":"free-tier"}`)
	calls := 0
	client := &http.Client{Transport: quotaTransport(func(r *http.Request) (*http.Response, error) {
		calls++
		body, err := io.ReadAll(r.Body)
		if err != nil || r.Method != "POST" || r.URL.String() != "https://daily-cloudcode-pa.googleapis.com/v1internal:fetchAvailableModels" || r.Header.Get("Authorization") != "Bearer test-only" || ojson.GetBytes(body, "project").Str != "test-project" {
			t.Fatal("unexpected model quota request")
		}
		if calls > 2 {
			invalid := []string{`{"models":{}}`, `{"models":{"ok":{"displayName":"Healthy","quotaInfo":{"remainingFraction":1}},"bad":{"displayName":"Bad","quotaInfo":{"remainingFraction":2}}}}`, `{"models":{"missing":{"displayName":"No data","quotaInfo":{}}}}`}
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(invalid[calls-3]))}, nil
		}
		if calls == 2 {
			return &http.Response{StatusCode: 401, Body: io.NopCloser(strings.NewReader("sensitive response"))}, nil
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"models":{
  "neon-low":{"displayName":"Neon (Low)","quotaInfo":{"remainingFraction":0.75,"resetTime":"2026-12-14T00:00:00Z"}},
  "neon-high":{"displayName":"Neon (High)","quotaInfo":{"remainingFraction":0.75,"resetTime":"2026-12-14T00:00:00Z"}},
  "carbon-low":{"displayName":"Carbon (Low)","quotaInfo":{"remainingFraction":0}},
  "carbon-high":{"displayName":"Carbon (High)","quotaInfo":{"remainingFraction":1}},
  "flash":{"displayName":"Flash","quotaInfo":{"remainingFraction":0.3}},
  "alias":{"displayName":"Flash","quotaInfo":{"remainingFraction":0.3}},
  "tiered-neon":{"displayName":"Neon (High)","quotaInfo":{"remainingFraction":0.75,"resetTime":"2026-12-14T00:00:00Z"}},
  "spent":{"displayName":"Spent","quotaInfo":{"resetTime":"2026-12-14T00:00:00Z"}},
  "internal":{"internal":true,"displayName":"Internal","quotaInfo":{"remainingFraction":1}},
  "disabled":{"disabled":true,"displayName":"Disabled","quotaInfo":{"remainingFraction":1}}
 },"groupedModels":{
 "neon":{"displayName":"Neon","supportedThinkingLevels":[{"thinkingSuffix":"low"},{"thinkingSuffix":"high"}]},
 "carbon":{"displayName":"Carbon","supportedThinkingLevels":[{"thinkingSuffix":"low"},{"thinkingSuffix":"high"}]}
 }}`))}, nil
	})}
	h := newHandler(dir, handlerOptions{client: client})
	h.refreshDue(t.Context(), true)
	rows := getUsageAccounts(t, h)
	if calls != 1 || len(rows) != 1 {
		t.Fatalf("got %d calls, %d rows", calls, len(rows))
	}
	a := rows[0]
	if !a.OK || a.Stale || a.FetchedAt == nil || a.Email != "agent@example.test" || a.Tier != "free-tier" || a.Provider != "antigravity" || a.FiveHourUtil != nil || a.SevenDayUtil != nil {
		t.Fatalf("incorrect account: %+v", a)
	}
	want := []scopedLimit{
		{Name: "Carbon (High)", Percent: 0},
		{Name: "Carbon (Low)", Percent: 100},
		{Name: "Flash", Percent: 70},
		{Name: "Neon", Percent: 25, ResetsAt: "2026-12-14T00:00:00Z"},
		{Name: "Spent", Percent: 100, ResetsAt: "2026-12-14T00:00:00Z"},
	}
	if len(a.Scoped) != len(want) {
		t.Fatalf("got %+v", a.Scoped)
	}
	for i, w := range want {
		if a.Scoped[i] != w {
			t.Fatalf("scope %d: %+v, want %+v", i, a.Scoped[i], w)
		}
	}
	h.refreshDue(t.Context(), true)
	stale := getUsageAccounts(t, h)[0]
	if !stale.Stale || stale.LastError == nil || *stale.LastError != "http 401" || len(stale.Scoped) != len(want) {
		t.Fatalf("stale report: %+v", stale)
	}
	for range 3 {
		h.refreshDue(t.Context(), true)
		stale = getUsageAccounts(t, h)[0]
		if !stale.Stale || len(stale.Scoped) != len(want) {
			t.Fatalf("empty or incomplete catalog replaced good usage: %+v", stale)
		}
	}
}

func TestAntigravityRefreshDoesNotBlockOtherProviders(t *testing.T) {
	dir := t.TempDir()
	writeAuthFile(t, dir, "antigravity-one.json", `{"type":"antigravity","email":"one@example.test","access_token":"test"}`)
	writeAuthFile(t, dir, "codex-two.json", `{"type":"codex","email":"two@example.test","access_token":"test"}`)
	started, stopped, other := make(chan struct{}), make(chan struct{}), make(chan struct{})
	client := &http.Client{Transport: quotaTransport(func(r *http.Request) (*http.Response, error) {
		if r.Method == "POST" {
			close(started)
			<-r.Context().Done()
			close(stopped)
			return nil, r.Context().Err()
		}
		<-started
		close(other)
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{}`))}, nil
	})}
	h := newHandler(dir, handlerOptions{client: client, startLoop: true})
	defer h.Stop()
	select {
	case <-other:
	case <-time.After(5 * time.Second):
		t.Fatal("other refresh blocked by Google")
	}
	h.Stop()
	select {
	case <-stopped:
	case <-time.After(5 * time.Second):
		t.Fatal("Google probe not cancelled on shutdown")
	}
	if len(h.Snapshot()) != 2 {
		t.Fatal("provider loops removed each other's accounts")
	}
}
