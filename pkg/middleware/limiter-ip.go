package middleware

import (
	"hash/maphash"
	"math"
	"net/http"
	"sync"
	"time"

	"github.com/dgraph-io/ristretto/v2"
	"github.com/gin-gonic/gin"
	"golang.org/x/time/rate"
)

type IPRateLimiter struct {
	mu      sync.RWMutex
	stripes [64]sync.Mutex
	seed    maphash.Seed
	ips     *ristretto.Cache[string, *rate.Limiter]
	rate    rate.Limit
	burst   int
	ttl     time.Duration
	closed  bool
	denied  *rate.Limiter
}

// NewIPRateLimiter requires positive requests per minute and burst capacity.
// The optional idle TTL defaults to ten minutes and is extended, if necessary,
// to cover a full bucket refill. Call Close when the limiter is no longer used.
// This is a process-local limit; cache eviction can reset an IP's bucket.
func NewIPRateLimiter(rateLimit int, burst int, idleTTL ...time.Duration) *IPRateLimiter {
	if rateLimit <= 0 || burst <= 0 {
		panic("middleware: rateLimit and burst must be positive")
	}
	ttl := 10 * time.Minute
	if len(idleTTL) > 1 || (len(idleTTL) == 1 && idleTTL[0] <= 0) {
		panic("middleware: provide at most one positive idle TTL")
	}
	if len(idleTTL) == 1 {
		ttl = idleTTL[0]
	}
	refill := math.Ceil(float64(burst) / float64(rateLimit) * float64(time.Minute))
	if refill >= float64(math.MaxInt64) {
		panic("middleware: bucket refill duration overflows time.Duration")
	}
	if ttl < time.Duration(refill) {
		ttl = time.Duration(refill)
	}
	cache, err := ristretto.NewCache(&ristretto.Config[string, *rate.Limiter]{
		NumCounters:        1_000_000,
		MaxCost:            100_000,
		BufferItems:        64,
		IgnoreInternalCost: true, // Each bucket costs one capacity unit.
	})
	if err != nil {
		panic(err)
	}
	return &IPRateLimiter{
		ips: cache, rate: rate.Limit(float64(rateLimit) / 60), burst: burst, ttl: ttl,
		seed:   maphash.MakeSeed(),
		denied: rate.NewLimiter(0, 0),
	}
}

func (l *IPRateLimiter) AddIP(ip string) *rate.Limiter {
	// The read lock guards the cache lifecycle, while a fixed number of striped
	// locks serializes compound operations for each IP without an unbounded map
	// of locks. Different stripes can publish new buckets concurrently.
	l.mu.RLock()
	defer l.mu.RUnlock()
	if l.closed {
		return l.denied
	}
	stripe := &l.stripes[maphash.String(l.seed, ip)%uint64(len(l.stripes))]
	stripe.Lock()
	defer stripe.Unlock()
	// Serialize TTL refreshes too: concurrent SetWithTTL calls can otherwise
	// apply their expiry timestamps out of order and shorten the idle lifetime.
	if limiter, ok := l.ips.Get(ip); ok {
		l.ips.SetWithTTL(ip, limiter, 1, l.ttl)
		return limiter
	}
	limiter := rate.NewLimiter(l.rate, l.burst)
	if !l.ips.SetWithTTL(ip, limiter, 1, l.ttl) {
		return l.denied
	}
	// New writes are buffered. Publish before another request for this IP enters.
	l.ips.Wait()
	// Admission may reject an item even when SetWithTTL returned true.
	if cached, ok := l.ips.Get(ip); ok {
		return cached
	}
	return l.denied
}

// Close releases the cache's background goroutines. It is safe to call repeatedly
// or concurrently with requests; requests after Close are rejected.
func (l *IPRateLimiter) Close() {
	l.mu.Lock()
	defer l.mu.Unlock()
	if !l.closed {
		l.closed = true
		l.ips.Close()
	}
}

func (l *IPRateLimiter) IpLimiter() gin.HandlerFunc {
	return func(ctx *gin.Context) {
		if !l.AddIP(ctx.ClientIP()).Allow() {
			ctx.AbortWithStatus(http.StatusTooManyRequests)
			return
		}
		ctx.Next()
	}
}
