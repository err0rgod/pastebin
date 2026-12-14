package server

import (
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
)

type ipLimit struct {
	mu    sync.Mutex
	hits  map[string]ipWindow
	max   int
	every time.Duration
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

func (l *ipLimit) allow(ip string, now time.Time) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	window := l.hits[ip]
	if window.start.IsZero() || now.Sub(window.start) >= l.every {
		window = ipWindow{start: now}
	}
	window.count++
	l.hits[ip] = window
	return window.count <= l.max
}

// limitWrites caps POST /store and GET /check so one IP cannot fill the disk.
func (s *Server) limitWrites(c *gin.Context) {
	if s.limit.allow(clientIP(c), time.Now()) {
		c.Next()
		return
	}
	c.AbortWithStatusJSON(http.StatusTooManyRequests, gin.H{"error": "too many requests"})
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
