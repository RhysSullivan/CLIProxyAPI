package executor

import (
	"net/http"
	"testing"
	"time"
)

const burstLimitBody = `{"detail":"Rate limit exceeded","error":{"code":"route_rate_limit_exceeded","message":"Rate limit exceeded"}}`

func TestCodexBurstLimitRestsBrieflyAndIsNotQuota(t *testing.T) {
	for name, headers := range map[string]http.Header{"no hint": nil, "zero hint": {"Retry-After": {"0"}}} {
		err := newCodexStatusErrWithHeaders(http.StatusTooManyRequests, headers, []byte(burstLimitBody))
		if !err.IsTransientRateLimit() || err.credentialScoped {
			t.Fatalf("%s: burst refusal must be transient and not quota: %+v", name, err)
		}
		if err.retryAfter == nil || *err.retryAfter != codexBurstLimitCooldown {
			t.Fatalf("%s: retryAfter = %v, want %v", name, err.retryAfter, codexBurstLimitCooldown)
		}
	}
	err := newCodexStatusErrWithHeaders(http.StatusTooManyRequests, http.Header{"Retry-After": {"7"}}, []byte(burstLimitBody))
	if err.retryAfter == nil || *err.retryAfter != 7*time.Second {
		t.Fatalf("upstream hint must win, got %v", err.retryAfter)
	}
	wsErr, ok := parseCodexWebsocketError([]byte(`{"type":"error","status":429,"error":{"code":"route_rate_limit_exceeded","message":"Rate limit exceeded"}}`))
	if !ok {
		t.Fatal("websocket burst refusal not recognised")
	}
	hinted, ok := wsErr.(interface{ RetryAfter() *time.Duration })
	if !ok || hinted.RetryAfter() == nil || *hinted.RetryAfter() != codexBurstLimitCooldown {
		t.Fatalf("websocket burst refusal must carry the same rest: %v", wsErr)
	}
	generic := newCodexStatusErrWithHeaders(http.StatusTooManyRequests, nil, []byte(`{"error":{"code":"rate_limit_exceeded","message":"slow down"}}`))
	if generic.IsTransientRateLimit() || generic.retryAfter != nil {
		t.Fatalf("other 429s must keep their handling: %+v", generic)
	}
}
