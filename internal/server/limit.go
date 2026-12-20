package server

import (
	"math"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
)

type ipLimit struct {
	mu        sync.Mutex
	hits      map[string]ipWindow
	max       int
	every     time.Duration
	lastSweep time.Time
}

type ipWindow struct {
	start time.Time
	count int
}

func newIPLimit(max int, every time.Duration) *ipLimit {
	return &ipLimit{
		hits:  make(map[string]ipWindow),
		max:   max,
		every: every,
	}
}

func (l *ipLimit) allow(ip string, now time.Time) (bool, time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.every > 0 && (l.lastSweep.IsZero() || now.Sub(l.lastSweep) >= l.every) {
		for k, w := range l.hits {
			if now.Sub(w.start) >= l.every {
				delete(l.hits, k)
			}
		}
		l.lastSweep = now
	}
	window := l.hits[ip]
	if window.start.IsZero() || (l.every > 0 && now.Sub(window.start) >= l.every) {
		window = ipWindow{start: now}
	}
	window.count++
	l.hits[ip] = window
	if window.count <= l.max {
		return true, 0
	}
	if l.every <= 0 {
		return false, time.Second
	}
	wait := l.every - now.Sub(window.start)
	if wait < time.Second {
		wait = time.Second
	}
	return false, wait
}

func (l *ipLimit) middleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		allowed, retryAfter := l.allow(clientIP(c), time.Now())
		if allowed {
			c.Next()
			return
		}
		secs := int(math.Ceil(retryAfter.Seconds()))
		if secs < 1 {
			secs = 1
		}
		c.Header("Retry-After", strconv.Itoa(secs))
		c.AbortWithStatusJSON(http.StatusTooManyRequests, gin.H{"error": "too many requests"})
	}
}

func clientIP(c *gin.Context) string {
	host := remoteHost(c)
	if fromTrustedProxy(c) {
		if fwd := c.GetHeader("X-Forwarded-For"); fwd != "" {
			return strings.TrimSpace(strings.Split(fwd, ",")[0])
		}
	}
	return host
}
