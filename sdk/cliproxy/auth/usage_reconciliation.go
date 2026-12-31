package auth

import (
	"context"
	"math"
	"net/http"
	"strings"
	"time"

	"github.com/MoeForge/moego/ojson"
)

const quotaRevalidationGrace = 2 * time.Minute
const usageObservationMaxAge = 5 * time.Minute

// ClaudeUsageObservation is a successful, uncached usage request. AccessToken
// binds it to the credential that was queried; it must never be logged or saved.
type ClaudeUsageObservation struct {
	AuthID       string
	AccessToken  string `json:"-"`
	StartedAt    time.Time
	FiveHourUtil *float64
	SevenDayUtil *float64
	// FiveHourIdle reports that the response carried "five_hour": null, which
	// Anthropic sends when no session window is open (for example right after a
	// usage reset). A missing or malformed five_hour field is not idle.
	FiveHourIdle bool
}

// ReconcileClaudeUsage releases an old credential quota when a newer usage
// request confirms both shared windows have capacity. It permits normal routing
// to try upstream again; it does not assert that inference will succeed.
func (m *Manager) ReconcileClaudeUsage(ctx context.Context, observation ClaudeUsageObservation) bool {
	return m.reconcileClaudeUsage(ctx, observation, time.Now())
}

func (m *Manager) reconcileClaudeUsage(ctx context.Context, observation ClaudeUsageObservation, now time.Time) bool {
	if !claudeSessionHasCapacity(observation) || !healthyClaudeUsage(observation.SevenDayUtil) {
		return false
	}
	return m.releaseRecoveredQuota(ctx, "claude", observation.AuthID, observation.AccessToken, "", observation.StartedAt, now)
}

// ReconcileCodexUsage takes a fresh capacity confirmation from /wham/usage.
// A token can span multiple workspaces, so bind the report to both identities.
func (m *Manager) ReconcileCodexUsage(ctx context.Context, authID, accessToken, accountID string, startedAt time.Time) bool {
	if accountID == "" {
		return false
	}
	return m.releaseRecoveredQuota(ctx, "codex", authID, accessToken, accountID, startedAt, time.Now())
}

// RenewRefusedQuotaToken renews the access token of a Codex account that waits out
// a credential quota, after the provider refused that token for a usage report.
// Requests renew a refused token, but a waiting account gets none, so without
// this its usage stays unknown and an early refill or plan change goes unseen.
//
// It takes the path of a request that got a 401: one renewal per account at a
// time, and the Codex refresh journal records the grant before it is sent and
// the new one before it is used, so no grant is sent twice or lost. Other
// providers have no such journal, and an account with a second, nested sign-in
// (siwc) is left out so that its grant is not spent along. The quota itself
// stays; only a later usage report can release it.
func (m *Manager) RenewRefusedQuotaToken(ctx context.Context, authID, accessToken string) bool {
	if m == nil || accessToken == "" {
		return false
	}
	m.mu.Lock()
	auth := m.auths[authID].Clone()
	// Shutdown clears refreshLoop before it waits for renewals in flight, so none
	// starts behind its back and a rotated grant is not lost.
	if m.refreshLoop == nil || auth == nil || !strings.EqualFold(auth.Provider, "codex") || authMetadataString(auth, "refresh_token") == "" ||
		auth.Disabled || auth.Status == StatusDisabled || auth.RequiresSignIn || hasUnauthorizedAuthFailure(auth) ||
		!auth.Quota.Exceeded || auth.Quota.Reason != "credential_quota" || !auth.Quota.NextRecoverAt.After(time.Now()) ||
		authOuterAccessToken(auth) != accessToken || auth.Metadata["siwc"] != nil {
		m.mu.Unlock()
		return false
	}
	m.autoRefreshInFlight++
	if m.autoRefreshIdleCh == nil {
		m.autoRefreshIdleCh = make(chan struct{})
	}
	m.mu.Unlock()
	defer m.finishAutoRefreshInFlight()
	_, renewed := m.RefreshAfterUnauthorized(ctx, auth, &Error{HTTPStatus: http.StatusUnauthorized, Message: "usage report refused"}, false)
	return renewed
}

// Billing and Subscription Sharing failures also produce credential-scoped
// 429s. The subscription windows cannot confirm recovery from those errors.
func codexPlanLimit(err *Error) bool {
	if err == nil || !ojson.Valid(err.Message) {
		return false
	}
	found := false
	for _, prefix := range []string{"", "error.", "body.error.", "response.error."} {
		switch ojson.Get(err.Message, prefix+"code").String() {
		case "", "usage_limit_reached":
		default:
			return false
		}
		switch ojson.Get(err.Message, prefix+"type").String() {
		case "usage_limit_reached":
			found = true
		case "insufficient_quota":
			return false
		}
	}
	return found
}

func (m *Manager) releaseRecoveredQuota(ctx context.Context, provider, authID, accessToken, accountID string, startedAt, now time.Time) bool {
	if m == nil || authID == "" || accessToken == "" || startedAt.IsZero() || startedAt.After(now) || now.Sub(startedAt) > usageObservationMaxAge {
		return false
	}
	releaseMutation := m.lockAuthMutation(authID)
	defer releaseMutation()
	m.mu.Lock()
	auth := m.auths[authID]
	if auth == nil || auth.Provider != provider || auth.Disabled || auth.Status == StatusDisabled || hasUnauthorizedAuthFailure(auth) ||
		authOuterAccessToken(auth) != accessToken ||
		!auth.Quota.Exceeded || auth.Quota.Reason != "credential_quota" || !auth.Quota.NextRecoverAt.After(now) ||
		auth.UpdatedAt.IsZero() || startedAt.Sub(auth.UpdatedAt) < quotaRevalidationGrace ||
		(auth.LastError != nil && auth.LastError.HTTPStatus != 429) ||
		(provider == "codex" && (authMetadataString(auth, "account_id") != accountID || !codexPlanLimit(auth.LastError))) {
		m.mu.Unlock()
		return false
	}
	m.releaseQuotaAndUnlock(ctx, auth, now, releaseMutation)
	return true
}

// ReleaseWaitingAccount ends the credential quota of a Codex or Claude account by
// hand. It changes nothing else and asks no provider: if the account is really
// empty, its next request parks it again. Like a usage report, it leaves Codex
// blocks for billing or subscription sharing alone.
func (m *Manager) ReleaseWaitingAccount(ctx context.Context, authID string) bool {
	if m == nil || authID == "" {
		return false
	}
	now := time.Now()
	releaseMutation := m.lockAuthMutation(authID)
	defer releaseMutation()
	m.mu.Lock()
	auth := m.auths[authID]
	if auth == nil || (auth.Provider != "codex" && auth.Provider != "claude") || auth.Disabled || auth.Status == StatusDisabled ||
		auth.RequiresSignIn || hasUnauthorizedAuthFailure(auth) || (auth.LastError != nil && auth.LastError.HTTPStatus != http.StatusTooManyRequests) ||
		(auth.Provider == "codex" && !codexPlanLimit(auth.LastError)) ||
		!auth.Quota.Exceeded || auth.Quota.Reason != "credential_quota" || !auth.Quota.NextRecoverAt.After(now) {
		m.mu.Unlock()
		return false
	}
	m.releaseQuotaAndUnlock(ctx, auth, now, releaseMutation)
	return true
}

// releaseQuotaAndUnlock ends auth's credential quota and publishes the change.
// The caller holds m.mu and the account's mutation lock; both are released here.
func (m *Manager) releaseQuotaAndUnlock(ctx context.Context, auth *Auth, now time.Time, releaseMutation func()) {
	applyCooldownFields(&auth.Quota, QuotaState{})
	for _, state := range auth.ModelStates {
		if state == nil || (!state.credentialQuotaPropagated && state.Quota.Reason != "credential_quota") {
			continue
		}
		if shadow := state.credentialQuotaShadow; shadow != nil && isModelStateActiveCooldown(shadow, now) {
			*state = *shadow.cloneShallow()
			state.UpdatedAt = now
		} else {
			resetModelState(state, now)
		}
	}
	auth.Unavailable = false
	auth.NextRetryAfter = time.Time{}
	auth.LastError = nil
	auth.StatusMessage = ""
	auth.Status = StatusActive
	updateAggregatedAvailability(auth, now)
	auth.Generation++
	auth.UpdatedAt = now
	snapshot := auth.Clone()
	m.mu.Unlock()
	releaseMutation()
	if m.scheduler != nil {
		m.scheduler.upsertAuth(snapshot)
	}
	if !m.applyAuthRegistryProjections(snapshot, now) {
		m.scheduleAuthRegistryProjectionResync(snapshot)
	}
	m.persistCooldownStates(ctx)
}

// claudeSessionHasCapacity accepts a reported five-hour utilization below the
// limit, or an idle session window with no utilization at all.
func claudeSessionHasCapacity(observation ClaudeUsageObservation) bool {
	if observation.FiveHourUtil == nil {
		return observation.FiveHourIdle
	}
	return healthyClaudeUsage(observation.FiveHourUtil)
}

func healthyClaudeUsage(util *float64) bool {
	return util != nil && !math.IsNaN(*util) && !math.IsInf(*util, 0) && *util >= 0 && *util < 100
}
