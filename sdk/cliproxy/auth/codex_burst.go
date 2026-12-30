package auth

import (
	"context"
	"errors"
	"math/rand/v2"
	"net/http"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v8/internal/registry"
	cliproxyexecutor "github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/executor"
)

// Codex refuses bursts of requests with a limit that clears within seconds and
// does not touch the plan's allowance. These numbers apply to that refusal
// alone, so request-retry and max-retry-interval keep their meaning for every
// other failure and provider.
const (
	codexBurstRounds  = 7
	codexBurstMaxWait = 15 * time.Second
	// maxCodexBurstRest is the longest rest an account with disable_cooling
	// takes. The flag keeps an account from being held for minutes; a rest of
	// seconds is what lets the other accounts take their share.
	maxCodexBurstRest = 10 * time.Second
)

func isCodexBurstLimitError(err error) bool {
	burst, ok := errors.AsType[cliproxyexecutor.CodexBurstLimitError](err)
	if ok && burst != nil && burst.IsCodexBurstLimit() {
		return true
	}
	var authErr *Error
	return errors.As(err, &authErr) && isCodexBurstLimitResult(authErr)
}

func isCodexBurstLimitResult(err *Error) bool {
	return err != nil && err.Code == codexBurstLimitErrorCode
}

func isShortCodexBurstRest(err *Error, rest *time.Duration) bool {
	return isCodexBurstLimitResult(err) && rest != nil && *rest > 0 && *rest <= maxCodexBurstRest
}

// stoppedByCodexBurst reports whether the burst limit was the account's last
// failure for the model.
func stoppedByCodexBurst(auth *Auth, model string) bool {
	if state := existingModelState(auth, model); state != nil {
		return isCodexBurstLimitResult(state.LastError)
	}
	return isCodexBurstLimitResult(auth.LastError)
}

// codexBurstRetryWait reports how long to wait before the next round, and
// whether the burst limit is what stands in the way. Each request waits its own
// random time, longer after each round, so waiting requests do not all return
// at once. Interactive sessions hold a websocket and go first; bulk clients
// send single HTTP requests and wait up to twice as long.
func (m *Manager) codexBurstRetryWait(ctx context.Context, opts cliproxyexecutor.Options, providers []string, model string, attempt int, err error) (time.Duration, bool) {
	if m == nil || attempt < 0 || attempt >= codexBurstRounds || m.HomeEnabled() ||
		len(providers) != 1 || canonicalSchedulingProvider(providers[0]) != "codex" {
		return 0, false
	}
	// Either an account just refused with the burst limit, or none was free to
	// try because all of them are resting.
	if !isCodexBurstLimitError(err) && hasUpstreamExecutionAttempt(err) {
		return 0, false
	}
	if status := statusCodeFromError(err); status != http.StatusTooManyRequests && status != http.StatusServiceUnavailable {
		return 0, false
	}
	rest, found := m.codexBurstRest(ctx, opts, model, time.Now())
	if !found || rest > codexBurstMaxWait {
		return 0, false
	}
	step := time.Second << min(attempt, 3)
	wait := step/2 + rand.N(step/2)
	if !cliproxyexecutor.DownstreamWebsocket(ctx) {
		wait += rand.N(step)
	}
	return min(max(wait, rest), codexBurstMaxWait), true
}

// codexBurstRest returns the shortest rest left among the accounts that could
// serve the request and were last stopped by the burst limit. An account whose
// plan is used up does not count.
func (m *Manager) codexBurstRest(ctx context.Context, opts cliproxyexecutor.Options, model string, now time.Time) (rest time.Duration, found bool) {
	eligibility := authSelectionEligibilityForRequest(ctx, opts)
	pinnedAuthID := pinnedAuthIDFromMetadata(opts.Metadata)
	registryRef := registry.GetGlobalRegistry()
	m.mu.RLock()
	defer m.mu.RUnlock()
	for _, auth := range m.auths {
		if auth == nil || isAuthDisabled(auth) || (pinnedAuthID != "" && auth.ID != pinnedAuthID) ||
			canonicalSchedulingProvider(executorKeyFromAuth(auth)) != "codex" || !eligibility.allows(auth, model) ||
			(model != "" && !m.authSupportsRouteModel(registryRef, auth, model)) {
			continue
		}
		checkModel := m.selectionModelForAuth(auth, model)
		if !stoppedByCodexBurst(auth, checkModel) || hasLiveQuotaCooldown(auth, checkModel, now) {
			continue
		}
		left := time.Duration(0)
		if blocked, _, next := isAuthBlockedForModelForRequest(ctx, auth, checkModel, now, opts.Headers); blocked {
			if next.IsZero() {
				continue
			}
			left = max(next.Sub(now), 0)
		}
		if !found || left < rest {
			rest, found = left, true
		}
	}
	return rest, found
}
