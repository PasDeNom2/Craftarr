package auth

import (
	"strings"
	"sync"
	"time"
)

// Limiter limite les échecs de connexion par clé (IP et nom de compte) sur une fenêtre glissante.
// En mémoire : suffisant pour une instance unique, et rien n'est écrit sur disque à chaque essai.
type Limiter struct {
	mu     sync.Mutex
	max    int
	window time.Duration
	hits   map[string][]time.Time
	now    func() time.Time
}

func NewLimiter(max int, window time.Duration) *Limiter {
	return &Limiter{max: max, window: window, hits: map[string][]time.Time{}, now: time.Now}
}

func (l *Limiter) prune(k string, now time.Time) []time.Time {
	h := l.hits[k]
	i := 0
	for i < len(h) && now.Sub(h[i]) >= l.window {
		i++
	}
	h = h[i:]
	if len(h) == 0 {
		delete(l.hits, k)
		return nil
	}
	l.hits[k] = h
	return h
}

// Blocked indique si l'une des clés a atteint la limite, et le délai avant le prochain essai autorisé.
func (l *Limiter) Blocked(keys ...string) (bool, time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	var wait time.Duration
	for _, k := range keys {
		k = strings.ToLower(k)
		if h := l.prune(k, now); len(h) >= l.max {
			if w := l.window - now.Sub(h[0]); w > wait {
				wait = w
			}
		}
	}
	return wait > 0, wait
}

// Fail enregistre un échec pour chaque clé.
func (l *Limiter) Fail(keys ...string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	for _, k := range keys {
		k = strings.ToLower(k)
		l.hits[k] = append(l.prune(k, now), now)
	}
	// garde-fou mémoire : au-delà de 10 000 clés, on purge tout ce qui est expiré
	if len(l.hits) > 10000 {
		for k := range l.hits {
			l.prune(k, now)
		}
	}
}

// Reset efface l'historique d'une clé (connexion réussie).
func (l *Limiter) Reset(keys ...string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, k := range keys {
		delete(l.hits, strings.ToLower(k))
	}
}
