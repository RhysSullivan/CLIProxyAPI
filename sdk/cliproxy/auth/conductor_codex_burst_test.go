package auth

import (
	"context"
	"net/http"
	"testing"
	"time"

	cliproxyexecutor "github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/executor"
)

func TestTransientRestAppliesWithCoolingDisabled(t *testing.T) {
	now := time.Now()
	short, long, zero := 3*time.Second, 5*time.Minute, time.Duration(0)
	if got := transientRateLimitRetryAfter(now, &short, true); !got.Equal(now.Add(short)) {
		t.Fatalf("short rest = %v, want %v", got, now.Add(short))
	}
	for name, hint := range map[string]*time.Duration{"long": &long, "zero": &zero, "none": nil} {
		if got := transientRateLimitRetryAfter(now, hint, true); !got.IsZero() {
			t.Fatalf("%s hint must not hold an account with disable_cooling, got %v", name, got)
		}
	}
}

func TestCodexRetryWaitSpacesOutAndLetsSessionsGoFirst(t *testing.T) {
	refused := &Error{HTTPStatus: http.StatusTooManyRequests, Message: "burst"}
	bulk, session := context.Background(), cliproxyexecutor.WithDownstreamWebsocket(context.Background())
	codex, limit := []string{"codex"}, 15*time.Second
	for attempt, step := range []time.Duration{time.Second, 2 * time.Second, 4 * time.Second, 8 * time.Second, 8 * time.Second} {
		for range 50 {
			if got := codexRetryWait(session, codex, refused, attempt, 0, limit); got < step/2 || got >= step {
				t.Fatalf("round %d: session wait = %v, want %v to %v", attempt, got, step/2, step)
			}
			if got := codexRetryWait(bulk, codex, refused, attempt, 0, limit); got < step/2 || got >= 2*step {
				t.Fatalf("round %d: bulk wait = %v, want %v to %v", attempt, got, step/2, 2*step)
			}
		}
	}
	if got := codexRetryWait(session, codex, refused, 0, 9*time.Second, limit); got != 9*time.Second {
		t.Fatalf("a longer account rest must win, got %v", got)
	}
	if got := codexRetryWait(bulk, codex, refused, 0, 20*time.Second, limit); got != limit {
		t.Fatalf("wait %v exceeds the limit", got)
	}
	if got := codexRetryWait(bulk, []string{"claude"}, refused, 0, 3*time.Second, limit); got != 3*time.Second {
		t.Fatalf("other providers must be unchanged, got %v", got)
	}
}
