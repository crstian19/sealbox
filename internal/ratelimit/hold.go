package ratelimit

import (
	"context"
	"time"
)

// hold is what one holder has under a key until it renews or drops it.
type hold struct {
	weight  int64
	expires time.Time
}

// Hold implements Limiter.
func (l *MemLimiter) Hold(_ context.Context, key, holder string, weight, limit int64, ttl time.Duration) (bool, time.Duration, error) {
	if weight <= 0 || limit <= 0 || ttl <= 0 {
		return false, 0, ErrBadLimit
	}
	now := l.clock.Now()
	l.mu.Lock()
	defer l.mu.Unlock()
	e := l.get(key)
	var others int64
	var oldest time.Time
	for name, h := range e.holds {
		if !now.Before(h.expires) {
			delete(e.holds, name)
			continue
		}
		if name == holder {
			continue
		}
		others += h.weight
		if oldest.IsZero() || h.expires.Before(oldest) {
			oldest = h.expires
		}
	}
	if weight > limit || others > limit-weight {
		if oldest.IsZero() {
			// Nobody else is in the way: the weight alone is over the limit.
			return false, ttl, nil
		}
		return false, oldest.Sub(now), nil
	}
	if e.holds == nil {
		e.holds = make(map[string]hold)
	}
	e.holds[holder] = hold{weight: weight, expires: now.Add(ttl)}
	return true, 0, nil
}

// Drop implements Limiter.
func (l *MemLimiter) Drop(_ context.Context, key, holder string) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if el, ok := l.byKey[key]; ok {
		e, _ := el.Value.(*entry)
		delete(e.holds, holder)
	}
	return nil
}

// Draw implements Limiter.
func (l *MemLimiter) Draw(_ context.Context, key string, amount, limit int64, window time.Duration) (bool, time.Duration, error) {
	if limit <= 0 || window <= 0 {
		return false, 0, ErrBadLimit
	}
	now := l.clock.Now()
	l.mu.Lock()
	defer l.mu.Unlock()
	e := l.get(key)
	e.window(now, window)
	if amount > 0 && (amount > limit || e.spent > limit-amount) {
		return false, e.reset.Sub(now), nil
	}
	// What comes back after the window ended belongs to a budget that is gone.
	e.spent = max(0, e.spent+amount)
	return true, 0, nil
}
