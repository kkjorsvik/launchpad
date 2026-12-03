package api

import (
	"math"
	"sync"
	"time"

	"github.com/kkjorsvik/launchpad/platform/domain"
)

const observationReportsPerMinute = 60
const observationRateKeys = 4096

type observationRateKey struct {
	org     domain.OrganizationID
	machine domain.MachineIdentityID
}
type observationRateWindow struct {
	until time.Time
	count int
}

// Bounded, process-local fixed window. Key by identity, not credential ID.
// Never evict a live window to admit another identity.
type observationRateLimiter struct {
	mu             sync.Mutex
	now            func() time.Time
	limit, maxKeys int
	window         time.Duration
	keys           map[observationRateKey]observationRateWindow
}

func newObservationRateLimiter(limit, maxKeys int, window time.Duration, now func() time.Time) *observationRateLimiter {
	return &observationRateLimiter{limit: limit, maxKeys: maxKeys, window: window, now: now, keys: map[observationRateKey]observationRateWindow{}}
}
func (l *observationRateLimiter) allow(p domain.MachinePrincipal) (bool, int) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	key := observationRateKey{p.OrganizationID, p.MachineIdentityID}
	w, ok := l.keys[key]
	if !ok || !now.Before(w.until) {
		if !ok && len(l.keys) >= l.maxKeys {
			for k, v := range l.keys {
				if !now.Before(v.until) {
					delete(l.keys, k)
				}
			}
			if len(l.keys) >= l.maxKeys {
				return false, int(math.Ceil(l.window.Seconds()))
			}
		}
		w = observationRateWindow{until: now.Add(l.window)}
	}
	if w.count >= l.limit {
		return false, max(1, int(math.Ceil(w.until.Sub(now).Seconds())))
	}
	w.count++
	l.keys[key] = w
	return true, 0
}
