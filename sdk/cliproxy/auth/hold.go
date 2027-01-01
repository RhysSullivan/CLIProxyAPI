package auth

import (
	"sync"
	"time"
)

const (
	maxHold = 7 * 24 * time.Hour
	// heldReason is what RoutingAvailability says about a held account.
	heldReason = "held"
)

// holds maps the ID of a held account to the end of its hold. A hold is a fact of
// its own beside an account's state: results, errors, usage reports, renewed tokens
// and reloaded files neither end nor extend it, and it writes nothing to them. It
// lives in memory only; whoever wants a hold repeats it after a restart.
var holds sync.Map

// heldUntil returns the end of auth's hold, or the zero time without one.
func heldUntil(auth *Auth, now time.Time) time.Time {
	if auth == nil {
		return time.Time{}
	}
	if until, ok := holds.Load(auth.ID); ok && until.(time.Time).After(now) {
		return until.(time.Time)
	}
	return time.Time{}
}

func isHeld(auth *Auth, now time.Time) bool { return !heldUntil(auth, now).IsZero() }

// withHold adds auth's hold to the other reasons to skip it. A block that outlasts
// the hold, or has no known end, stays the answer.
func withHold(auth *Auth, now time.Time, blocked bool, reason blockReason, next time.Time) (bool, blockReason, time.Time) {
	until := heldUntil(auth, now)
	if until.IsZero() || blocked && (next.IsZero() || !next.Before(until)) {
		return blocked, reason, next
	}
	return true, blockReasonCooldown, until
}

// HoldAccount sends new work past a Codex account until a fixed time, the same way
// as if its plan were used up: running answers finish and chats go on elsewhere.
// Repeating it sets the new time. The answer says what happened.
func (m *Manager) HoldAccount(authID string, until time.Time) string {
	now := time.Now()
	if m == nil || !until.After(now) || until.Sub(now) > maxHold {
		return "refused: the time must lie within the next 7 days"
	}
	if auth, ok := m.GetByID(authID); !ok || auth.Provider != "codex" {
		return "refused: only a Codex account can be held"
	}
	holds.Store(authID, until)
	m.scheduler.reevaluate(authID)
	return "held"
}

// EndHold ends a hold early and leaves every other block alone. It reports whether
// there was one.
func (m *Manager) EndHold(authID string) bool {
	if m == nil {
		return false
	}
	until, ok := holds.LoadAndDelete(authID)
	m.scheduler.reevaluate(authID)
	return ok && until.(time.Time).After(time.Now())
}

// reevaluate sorts an account's entries anew after something outside its state changed.
func (s *authScheduler) reevaluate(authID string) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if state := s.providers[s.authProviders[authID]]; state != nil {
		if meta := state.auths[authID]; meta != nil {
			state.upsertAuthForModelsLocked(meta, nil, true, time.Now())
		}
	}
}
