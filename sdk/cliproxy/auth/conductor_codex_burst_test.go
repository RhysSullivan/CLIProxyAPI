package auth

import (
	"context"
	"net/http"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v8/internal/registry"
	cliproxyexecutor "github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/executor"
)

// Only the burst limit makes an account with disable_cooling rest, and only
// for seconds. Every other refusal keeps the flag's meaning.
func TestBurstRestAppliesWithCoolingDisabled(t *testing.T) {
	short, long := 3*time.Second, 5*time.Minute
	for name, c := range map[string]struct {
		code string
		hint time.Duration
		rest bool
	}{"burst": {codexBurstLimitErrorCode, short, true}, "burst, long hint": {codexBurstLimitErrorCode, long, false}, "other transient": {transientRateLimitErrorCode, short, false}} {
		m := NewManager(nil, nil, nil)
		m.auths["a"] = &Auth{ID: "a", Provider: "codex", Status: StatusActive, Metadata: map[string]any{"disable_cooling": true}}
		m.MarkResult(context.Background(), Result{AuthID: "a", Provider: "codex", Model: burstModel, RetryAfter: &c.hint, Error: &Error{Code: c.code, HTTPStatus: http.StatusTooManyRequests}})
		state := m.auths["a"].ModelStates[burstModel]
		if state == nil || state.NextRetryAfter.After(time.Now()) != c.rest || state.Quota.Exceeded {
			t.Fatalf("%s: state = %+v, want rest %v and no quota", name, state, c.rest)
		}
	}
}

func burstManager(t *testing.T, states map[string]*ModelState) *Manager {
	t.Helper()
	m := NewManager(nil, nil, nil)
	for id, state := range states {
		registry.GetGlobalRegistry().RegisterClient(id, "codex", []*registry.ModelInfo{{ID: burstModel}})
		t.Cleanup(func() { registry.GetGlobalRegistry().UnregisterClient(id) })
		m.auths[id] = &Auth{ID: id, Provider: "codex", Status: StatusActive, ModelStates: map[string]*ModelState{burstModel: state}}
	}
	return m
}

const burstModel = "gpt-burst-test"

func burstState(rest time.Duration) *ModelState {
	return &ModelState{Status: StatusError, Unavailable: true, NextRetryAfter: time.Now().Add(rest), LastError: &Error{Code: codexBurstLimitErrorCode, HTTPStatus: http.StatusTooManyRequests}}
}

func TestCodexBurstRetryWait(t *testing.T) {
	refused := &Error{Code: codexBurstLimitErrorCode, HTTPStatus: http.StatusTooManyRequests, Message: "burst"}
	bulk, session := context.Background(), cliproxyexecutor.WithDownstreamWebsocket(context.Background())
	codex, opts := []string{"codex"}, cliproxyexecutor.Options{}
	m := burstManager(t, map[string]*ModelState{"a": burstState(500 * time.Millisecond), "b": burstState(400 * time.Millisecond)})
	for attempt, step := range []time.Duration{time.Second, 2 * time.Second, 4 * time.Second, 8 * time.Second, 8 * time.Second} {
		for range 50 {
			if got, ok := m.codexBurstRetryWait(session, opts, codex, burstModel, attempt, refused); !ok || got < min(step/2, 400*time.Millisecond) || got >= step {
				t.Fatalf("round %d: session wait = %v %v, want below %v", attempt, got, ok, step)
			}
			if got, ok := m.codexBurstRetryWait(bulk, opts, codex, burstModel, attempt, refused); !ok || got >= 2*step || got > codexBurstMaxWait {
				t.Fatalf("round %d: bulk wait = %v %v, want below %v", attempt, got, ok, 2*step)
			}
		}
	}
	if _, ok := m.codexBurstRetryWait(bulk, opts, codex, burstModel, codexBurstRounds, refused); ok {
		t.Fatal("must stop after the last round")
	}
	if _, ok := m.codexBurstRetryWait(bulk, opts, []string{"claude"}, burstModel, 0, refused); ok {
		t.Fatal("must not touch other providers")
	}
	for _, other := range []*Error{{Code: transientRateLimitErrorCode, HTTPStatus: http.StatusTooManyRequests}, {HTTPStatus: http.StatusTooManyRequests, Message: "usage_limit_reached"}, {HTTPStatus: http.StatusServiceUnavailable}} {
		if _, ok := m.codexBurstRetryWait(bulk, opts, codex, burstModel, 0, markUpstreamExecutionAttempt(other)); ok {
			t.Fatalf("must not add waits for another refusal: %v", other)
		}
	}
}

func TestCodexBurstRetryStopsWhenPlansAreUsedUp(t *testing.T) {
	if _, ok := burstManager(t, map[string]*ModelState{"a": burstState(time.Second)}).codexBurstRetryWait(context.Background(), cliproxyexecutor.Options{}, []string{"codex"}, burstModel, 0, &Error{Code: codexBurstLimitErrorCode, HTTPStatus: http.StatusTooManyRequests}); !ok {
		t.Fatal("setup: a burst refusal must be retried")
	}
	used := &ModelState{Status: StatusError, Unavailable: true, NextRetryAfter: time.Now().Add(time.Hour), LastError: &Error{HTTPStatus: http.StatusTooManyRequests},
		Quota: QuotaState{Exceeded: true, Reason: "quota", NextRecoverAt: time.Now().Add(time.Hour)}}
	refused := &Error{Code: codexBurstLimitErrorCode, HTTPStatus: http.StatusTooManyRequests}
	if _, ok := burstManager(t, map[string]*ModelState{"a": used}).codexBurstRetryWait(context.Background(), cliproxyexecutor.Options{}, []string{"codex"}, burstModel, 0, refused); ok {
		t.Fatal("a used-up plan must fail at once")
	}
	if _, ok := burstManager(t, map[string]*ModelState{"a": burstState(time.Minute)}).codexBurstRetryWait(context.Background(), cliproxyexecutor.Options{}, []string{"codex"}, burstModel, 0, refused); ok {
		t.Fatal("a rest longer than the limit must fail at once")
	}
}

type planUsage map[string]float64

func (p planUsage) UsageSnapshot() []AccountUsage {
	rows := make([]AccountUsage, 0, len(p))
	for id, used := range p {
		rows = append(rows, AccountUsage{Provider: "codex", OK: true, CodexPlan: CodexPlanUsage{AuthID: id, AccountID: id, HasCapacity: true, UsedPercent: used, ObservedAt: time.Now().Add(-time.Second), ResetAt: time.Now().Add(time.Hour)}})
	}
	return rows
}

// A week of new conversations on a large and a four times smaller plan: both
// fill up together, and running conversations stay where they are.
func TestNewCodexConversationsFillBothPlansTogether(t *testing.T) {
	used := planUsage{"large": 0, "small": 0}
	usage := &UsageAwareSelector{}
	usage.SetUsageSnapshotProvider(used)
	selector := NewSessionAffinitySelector(usage)
	auths := []*Auth{}
	for id := range used {
		auths = append(auths, &Auth{ID: id, Provider: "codex", Status: StatusActive, Metadata: map[string]any{"account_id": id}})
	}
	pick := func(session string) string {
		got, err := selector.Pick(context.Background(), "codex", burstModel, cliproxyexecutor.Options{Headers: http.Header{"X-Session-Id": {session}}}, auths)
		if err != nil {
			t.Fatal(err)
		}
		return got.ID
	}
	first, count := pick("first"), map[string]int{}
	for i := range 1000 {
		id := pick(strconv.Itoa(i))
		count[id]++
		used[id] += map[string]float64{"large": 0.08, "small": 0.32}[id]
		if again := pick("first"); again != first {
			t.Fatalf("a running conversation moved from %s to %s", first, again)
		}
	}
	if gap := used["small"] - used["large"]; gap > codexPlanBand+1 || gap < -codexPlanBand-1 {
		t.Fatalf("plans drifted apart: %v after %v", used, count)
	}
	t.Logf("conversations %v, plan used %v", count, used)
}

func TestOldPlanReportsDoNotSteerConversations(t *testing.T) {
	auths := []*Auth{}
	for _, id := range []string{"a", "b"} {
		auths = append(auths, &Auth{ID: id, Provider: "codex", Status: StatusActive, Metadata: map[string]any{"account_id": id}})
	}
	fresh := planUsage{"a": 0, "b": 50}.UsageSnapshot()
	for name, change := range map[string]func(*CodexPlanUsage){
		"old":     func(p *CodexPlanUsage) { p.ObservedAt = time.Now().Add(-time.Hour) },
		"reset":   func(p *CodexPlanUsage) { p.ResetAt = time.Now().Add(-time.Minute) },
		"foreign": func(p *CodexPlanUsage) { p.AccountID = "someone else" },
	} {
		rows := slices.Clone(fresh)
		for i := range rows {
			if rows[i].CodexPlan.AuthID == "a" {
				change(&rows[i].CodexPlan)
			}
		}
		selector := &UsageAwareSelector{}
		selector.SetUsageSnapshotProvider(fixedUsage(rows))
		if got := selector.balanceCodexPlans(auths, time.Now()); len(got) != 2 {
			t.Fatalf("%s report: %d accounts left, want both", name, len(got))
		}
	}
	selector := &UsageAwareSelector{}
	selector.SetUsageSnapshotProvider(fixedUsage(fresh))
	if got := selector.balanceCodexPlans(auths, time.Now()); len(got) != 1 || got[0].ID != "a" {
		t.Fatalf("fresh reports must prefer the emptier plan, got %v", got)
	}
}

type fixedUsage []AccountUsage

func (f fixedUsage) UsageSnapshot() []AccountUsage { return f }
