package server

import (
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"sync"
	"time"
)

// limiter is an in-memory fixed-window rate limiter keyed by client IP or user.
type limiter struct {
	name   string // shown in the log
	mu     sync.Mutex
	max    int
	window time.Duration
	hits   map[string]*hit
	swept  time.Time
}

type hit struct {
	count   int
	reset   time.Time
	refused bool
}

func newLimiter(name string, max int, window time.Duration) *limiter {
	return &limiter{name: name, max: max, window: window, hits: map[string]*hit{}}
}

// take counts one attempt and reports whether it is allowed. If not, it tells
// whether this is the first refusal of the window, and when to retry.
func (l *limiter) take(key string) (ok, firstRefusal bool, retry time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	if len(l.hits) > 1000 && now.Sub(l.swept) > time.Minute {
		l.swept = now
		for k, h := range l.hits {
			if now.After(h.reset) {
				delete(l.hits, k)
			}
		}
	}
	h := l.hits[key]
	if h == nil || now.After(h.reset) {
		h = &hit{reset: now.Add(l.window)}
		l.hits[key] = h
	}
	if h.count >= l.max {
		first := !h.refused
		h.refused = true
		return false, first, time.Until(h.reset)
	}
	h.count++
	return true, false, 0
}

// refund gives back an attempt that should not count.
func (l *limiter) refund(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if h := l.hits[key]; h != nil && h.count > 0 {
		h.count--
	}
}

// clear forgets the attempts of a key.
func (l *limiter) clear(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.hits, key)
}

// allow takes one attempt, answering 429 and returning false when none is left.
func (s *Server) allow(w http.ResponseWriter, r *http.Request, l *limiter, key string) bool {
	ok, first, retry := l.take(key)
	if ok {
		return true
	}
	if first { // once per window: a flood must not fill the log
		s.logEvent(r, logWarning, "Limite atteinte : %s", l.name)
	}
	w.Header().Set("Retry-After", fmt.Sprint(int(retry.Seconds())+1))
	http.Error(w, "too many requests, retry later", http.StatusTooManyRequests)
	return false
}

func userKey(action string, u *User) string { return fmt.Sprintf("%s:%d", action, u.ID) }

// clientIP returns the peer address or, behind a trusted proxy, the last
// X-Forwarded-For entry: the one the proxy added, which clients cannot forge.
func (s *Server) clientIP(r *http.Request) string {
	if s.trustProxy {
		if v := r.Header.Values("X-Forwarded-For"); len(v) > 0 {
			parts := strings.Split(v[len(v)-1], ",")
			if ip := strings.TrimSpace(parts[len(parts)-1]); ip != "" {
				return ip
			}
		}
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

// clientNetwork is the key of the per-IP limits. An IPv6 subscriber owns a whole
// /64 and could otherwise use a new address for each attempt.
func (s *Server) clientNetwork(r *http.Request) string {
	ip := s.clientIP(r)
	addr, err := netip.ParseAddr(ip)
	if err != nil || addr.Unmap().Is4() {
		return ip
	}
	network, err := addr.WithZone("").Prefix(64)
	if err != nil {
		return ip
	}
	return network.String()
}
