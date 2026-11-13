package serviceapi

import (
	"sync"
	"time"

	"github.com/google/uuid"
)

// keyLimiter ist ein Fixed-Window-Limiter pro API-Schlüssel (Limit je Schlüssel konfigurierbar).
// Zustand liegt im Prozess; bei mehreren Service-Containern gilt das Limit je Container.
type keyLimiter struct {
	mu      sync.Mutex
	window  time.Duration
	entries map[uuid.UUID]*limitEntry
	now     func() time.Time
	sweepAt time.Time
}

type limitEntry struct {
	count     int
	windowEnd time.Time
}

func newKeyLimiter(window time.Duration) *keyLimiter {
	return &keyLimiter{window: window, entries: map[uuid.UUID]*limitEntry{}, now: time.Now}
}

// allow zählt einen Aufruf. Rückgabe: erlaubt, verbleibendes Kontingent, Sekunden bis Fensterende.
func (l *keyLimiter) allow(id uuid.UUID, limit int) (ok bool, remaining int, resetSec int) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	if now.After(l.sweepAt) { // abgelaufene Fenster gelegentlich entfernen (kein eigener Goroutine)
		for k, e := range l.entries {
			if now.After(e.windowEnd) {
				delete(l.entries, k)
			}
		}
		l.sweepAt = now.Add(10 * l.window)
	}
	e, found := l.entries[id]
	if !found || now.After(e.windowEnd) {
		e = &limitEntry{windowEnd: now.Add(l.window)}
		l.entries[id] = e
	}
	resetSec = int(e.windowEnd.Sub(now).Seconds()) + 1
	if e.count >= limit {
		return false, 0, resetSec
	}
	e.count++
	return true, limit - e.count, resetSec
}
