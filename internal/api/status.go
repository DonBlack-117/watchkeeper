package api

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/DonBlack-117/watchkeeper/internal/check"
)

type statusCheck struct {
	ID            int64        `json:"id"`
	Name          string       `json:"name"`
	Kind          check.Kind   `json:"kind"`
	Status        check.Status `json:"status"`
	Uptime90      *float64     `json:"uptime90"`
	LastCheckedAt *time.Time   `json:"lastCheckedAt"`
	Daily         []*float64   `json:"daily"` // 90 daily percentages, oldest first; null = no runs
}

// statusCache keeps the encoded public status for a short time, so a burst of
// visitors costs one set of queries instead of three per request.
type statusCache struct {
	ttl     time.Duration
	mu      sync.Mutex
	body    []byte
	expires time.Time
}

// publicStatus is the summary for a status page: names and states only, never
// targets, errors or timings.
func (s *Server) publicStatus(w http.ResponseWriter, r *http.Request) {
	if !s.limiter.allow(s.clientIP(r), s.now()) {
		w.Header().Set("Retry-After", "60")
		tooManyRequests(w)
		return
	}

	c := s.status
	c.mu.Lock()
	defer c.mu.Unlock()
	now := s.now()
	if c.body == nil || now.After(c.expires) {
		body, err := s.buildStatus(r.Context(), now)
		if err != nil {
			s.fail(w, r, "build status", err)
			return
		}
		c.body, c.expires = body, now.Add(c.ttl)
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "public, max-age="+strconv.Itoa(int(c.ttl.Seconds())))
	_, _ = w.Write(c.body)
}

func (s *Server) buildStatus(ctx context.Context, now time.Time) ([]byte, error) {
	checks, err := s.store.ListChecks(ctx)
	if err != nil {
		return nil, err
	}
	recent, err := s.store.RecentResults(ctx, 3)
	if err != nil {
		return nil, err
	}
	uptime, err := s.store.UptimeSince(ctx, now.Add(-statusLookback))
	if err != nil {
		return nil, err
	}
	daily, err := s.store.DailyUptimeAll(ctx, maxUptimeDays, now)
	if err != nil {
		return nil, err
	}
	incidents, err := s.publicIncidents(ctx, now)
	if err != nil {
		return nil, err
	}

	out := []statusCheck{}
	var statuses []check.Status
	for _, c := range checks {
		if !c.Enabled {
			continue
		}
		sc := statusCheck{ID: c.ID, Name: c.Name, Kind: c.Kind, Status: check.StatusFrom(recent[c.ID]),
			Daily: percents(daily[c.ID], maxUptimeDays)}
		if u, ok := uptime[c.ID]; ok {
			sc.Uptime90 = &u
		}
		if rs := recent[c.ID]; len(rs) > 0 {
			sc.LastCheckedAt = &rs[0].StartedAt
		}
		statuses = append(statuses, sc.Status)
		out = append(out, sc)
	}
	return json.Marshal(map[string]any{"data": map[string]any{
		"overall":   check.Overall(statuses),
		"updatedAt": now.UTC(),
		"checks":    out,
		"incidents": incidents,
	}})
}

// rateLimiter is a fixed-window counter per client IP. It is small on purpose:
// one process and a couple of public endpoints.
type rateLimiter struct {
	limit  int
	window time.Duration
	mu     sync.Mutex
	start  time.Time
	counts map[string]int
}

func newRateLimiter(limit int, window time.Duration) *rateLimiter {
	return &rateLimiter{limit: limit, window: window, counts: map[string]int{}}
}

func (l *rateLimiter) allow(ip string, now time.Time) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if now.Sub(l.start) >= l.window {
		l.start, l.counts = now, map[string]int{}
	}
	key := limitKey(ip)
	l.counts[key]++
	return l.counts[key] <= l.limit
}

// limitKey groups IPv6 clients by their /64, which one subscriber usually
// owns whole, so rotating addresses inside it does not reset the limit.
func limitKey(ip string) string {
	addr, err := netip.ParseAddr(ip)
	if err != nil || addr.Unmap().Is4() {
		return ip
	}
	if p, err := addr.Prefix(64); err == nil {
		return p.String()
	}
	return ip
}

// clientIP is the address rate limits count. Behind a trusted reverse proxy it
// walks X-Forwarded-For from the right and returns the first address that is
// not a trusted proxy, so a client cannot spoof it by sending the header itself.
func (s *Server) clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	if !s.trusted(host) {
		return host
	}
	hops := strings.Split(strings.Join(r.Header.Values("X-Forwarded-For"), ","), ",")
	for i := len(hops) - 1; i >= 0; i-- {
		hop := strings.TrimSpace(hops[i])
		if hop == "" {
			continue
		}
		if !s.trusted(hop) {
			return hop
		}
	}
	return host
}

func (s *Server) trusted(ip string) bool {
	addr, err := netip.ParseAddr(ip)
	if err != nil {
		return false
	}
	addr = addr.Unmap()
	for _, p := range s.opts.TrustedProxies {
		if p.Contains(addr) {
			return true
		}
	}
	return false
}
