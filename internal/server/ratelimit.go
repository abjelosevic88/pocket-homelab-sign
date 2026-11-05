package server

import (
	"fmt"
	"net/http"
	"strconv"
	"sync"
	"time"
)

// ---- rate limits for the public pages (in memory, per IP) ----

type window struct {
	start time.Time
	n     int
}

type limiter struct {
	mu   sync.Mutex
	hits map[string]*window
	seen time.Time
}

var limits = &limiter{hits: map[string]*window{}}

// allow counts one hit for key and says whether it is within n per period.
func (l *limiter) allow(key string, n int, period time.Duration) (bool, time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	if now.Sub(l.seen) > 10*time.Minute { // forget old windows now and then
		for k, w := range l.hits {
			if now.Sub(w.start) > 2*time.Hour {
				delete(l.hits, k)
			}
		}
		l.seen = now
	}
	w := l.hits[key]
	if w == nil || now.Sub(w.start) >= period {
		w = &window{start: now}
		l.hits[key] = w
	}
	w.n++
	if w.n > n {
		return false, period - now.Sub(w.start)
	}
	return true, 0
}

// rateLimit allows n requests per period per IP for this group of routes.
func (s *Server) rateLimit(name string, n int, period time.Duration) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if ok, wait := limits.allow(fmt.Sprintf("%p|%s|%s", s, name, clientIP(r)), n, period); !ok {
				w.Header().Set("Retry-After", strconv.Itoa(int(wait.Seconds())+1))
				writeErr(w, http.StatusTooManyRequests, "Too many tries from here. Wait a little and try again.")
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}
