package auth

import (
	"strconv"
	"time"
)

// CodexPlanUsage describes a complete, account-matched subscription report.
// An empty report means coverage is unknown.
type CodexPlanUsage struct {
	AuthID, AccountID   string
	ObservedAt, ResetAt time.Time
	HasCapacity         bool
	// UsedPercent is the fullest window of the plan, 0 to 100.
	UsedPercent float64
}

type codexPlanRank int

const (
	codexIncluded codexPlanRank = iota
	codexUnknown
	codexExhausted
)

// A response can report exhaustion before the next background usage refresh.
func codexRank(a *Auth, plan CodexPlanUsage, now time.Time) codexPlanRank {
	if plan.AccountID != authMetadataString(a, "account_id") || !plan.ResetAt.After(now) ||
		plan.ObservedAt.After(now) || now.Sub(plan.ObservedAt) > usageObservationMaxAge {
		plan = CodexPlanUsage{}
	}
	q := a.Quota
	if q.ObservedAt.After(plan.ObservedAt) && !q.ObservedAt.After(now) && now.Sub(q.ObservedAt) <= usageObservationMaxAge {
		for _, prefix := range []string{"X-Codex-Primary-", "X-Codex-Secondary-"} {
			used, err := strconv.ParseFloat(q.Signals[prefix+"Used-Percent"], 64)
			if err != nil || used != 100 {
				continue
			}
			if raw := q.Signals[prefix+"Reset-At"]; raw != "" {
				if reset, err := strconv.ParseInt(raw, 10, 64); err == nil && reset > now.Unix() {
					return codexExhausted
				}
			} else if delay, err := strconv.ParseInt(q.Signals[prefix+"Reset-After-Seconds"], 10, 64); err == nil && delay > now.Unix()-q.ObservedAt.Unix() {
				return codexExhausted
			}
		}
	}
	if plan.ObservedAt.IsZero() {
		return codexUnknown
	}
	if plan.HasCapacity {
		return codexIncluded
	}
	return codexExhausted
}

// Narrow only eligible Codex pools. Keep ties in ID order for round robin,
// and leave exhausted accounts available when all other options are gone.
func (s *UsageAwareSelector) preferCodexPlans(available []*Auth, now time.Time) []*Auth {
	if len(available) < 2 {
		return available
	}
	for _, a := range available {
		if a.Provider != "codex" {
			return available
		}
	}
	s.mu.RLock()
	provider := s.provider
	s.mu.RUnlock()
	plans := make(map[string]CodexPlanUsage)
	if provider != nil {
		for _, row := range provider.UsageSnapshot() {
			if row.OK && row.Provider == "codex" && row.CodexPlan.AuthID != "" {
				plans[row.CodexPlan.AuthID] = row.CodexPlan
			}
		}
	}
	best := codexExhausted
	var candidates []*Auth
	for _, a := range available {
		rank := codexRank(a, plans[a.ID], now)
		if rank < best {
			best = rank
			candidates = candidates[:0]
		}
		if rank == best {
			candidates = append(candidates, a)
		}
	}
	return candidates
}

// codexPlanBand is how many percentage points of plan use may separate two
// accounts before new conversations go to the emptier one.
const codexPlanBand = 2

// balanceCodexPlans gives a new conversation to an account with more of its plan
// left, so a small plan does not run out before a large one. It must not be used
// for a running conversation, which keeps its account and its prompt cache. When
// the emptier account refuses, selection falls back to the others as before.
func (s *UsageAwareSelector) balanceCodexPlans(available []*Auth, now time.Time) []*Auth {
	if len(available) < 2 {
		return available
	}
	s.mu.RLock()
	provider := s.provider
	s.mu.RUnlock()
	if provider == nil {
		return available
	}
	plans := make(map[string]CodexPlanUsage)
	for _, row := range provider.UsageSnapshot() {
		if row.OK && row.Provider == "codex" && row.CodexPlan.AuthID != "" {
			plans[row.CodexPlan.AuthID] = row.CodexPlan
		}
	}
	lowest := 101.0
	for _, a := range available {
		// Old, foreign or incomplete reports must not steer anything.
		if a.Provider != "codex" || codexRank(a, plans[a.ID], now) != codexIncluded {
			return available
		}
		lowest = min(lowest, plans[a.ID].UsedPercent)
	}
	candidates := make([]*Auth, 0, len(available))
	for _, a := range available {
		if plans[a.ID].UsedPercent <= lowest+codexPlanBand {
			candidates = append(candidates, a)
		}
	}
	return candidates
}

// Apply the same preference before looking up a soft session binding.
func (s *SessionAffinitySelector) preferCodexPlans(available []*Auth, model string, now time.Time) []*Auth {
	if usage, ok := s.fallback.(*UsageAwareSelector); ok && !s.rebindNeverForModel(model) {
		return usage.preferCodexPlans(available, now)
	}
	return available
}

// ShouldReleaseCodexPin reports whether a self-contained websocket turn can
// return to a better plan. The caller retains pins for dependent turns.
func (m *Manager) ShouldReleaseCodexPin(model, pinnedID string, available []*Auth) bool {
	selector := m.Selector()
	if affinity, ok := selector.(*SessionAffinitySelector); ok {
		if affinity.rebindNeverForModel(model) {
			return false
		}
		selector = affinity.fallback
	}
	usage, ok := selector.(*UsageAwareSelector)
	if !ok || len(available) < 2 {
		return false
	}
	pinned := pickSchedulerAuthByID(available, pinnedID)
	if pinned == nil || pinned.Provider != "codex" {
		return false
	}
	preferred := usage.preferCodexPlans(available, time.Now())
	return pickSchedulerAuthByID(preferred, pinnedID) == nil
}
