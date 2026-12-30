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

func TestCodexBulkRetryWaitLetsSessionsGoFirst(t *testing.T) {
	refused := &Error{HTTPStatus: http.StatusTooManyRequests, Message: "burst"}
	bulk, session := context.Background(), cliproxyexecutor.WithDownstreamWebsocket(context.Background())
	codex, limit := []string{"codex"}, 15*time.Second
	if got := codexBulkRetryWait(session, codex, refused, 3*time.Second, limit); got != 3*time.Second {
		t.Fatalf("session wait = %v, want 3s", got)
	}
	if got := codexBulkRetryWait(bulk, codex, refused, 3*time.Second, limit); got < 4*time.Second || got >= 6*time.Second {
		t.Fatalf("bulk wait = %v, want 4s to 6s", got)
	}
	if got := codexBulkRetryWait(bulk, codex, refused, 0, limit); got != 0 {
		t.Fatalf("bulk must not wait while an account has room, got %v", got)
	}
	if got := codexBulkRetryWait(bulk, codex, refused, 14*time.Second, limit); got > limit {
		t.Fatalf("bulk wait %v exceeds the limit", got)
	}
	if got := codexBulkRetryWait(bulk, []string{"claude"}, refused, 3*time.Second, limit); got != 3*time.Second {
		t.Fatalf("other providers must be unchanged, got %v", got)
	}
}
