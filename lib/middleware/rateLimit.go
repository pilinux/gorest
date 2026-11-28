package middleware

import (
	"net"
	"net/netip"

	"github.com/gin-gonic/gin"
	"github.com/ulule/limiter/v3"
	mgin "github.com/ulule/limiter/v3/drivers/middleware/gin"
)

// RateLimit returns a rate limiting middleware. Requests whose client IP
// falls inside one of the exclude prefixes skip the limiter.
func RateLimit(limiterInstance *limiter.Limiter, exclude ...netip.Prefix) gin.HandlerFunc {
	// limiter instance is nil
	if limiterInstance == nil {
		return func(c *gin.Context) {
			c.Next()
		}
	}

	// give the limiter instance to the middleware initializer
	limit := mgin.NewMiddleware(limiterInstance, mgin.WithKeyGetter(rateLimitKey(limiterInstance.Options)))
	if len(exclude) == 0 {
		return limit
	}

	// check exemptions on the unmasked IP, not on the masked limiter key
	return func(c *gin.Context) {
		if ipExcluded(c.ClientIP(), exclude) {
			c.Next()
			return
		}
		limit(c)
	}
}

// rateLimitKey keys requests on c.ClientIP() masked with the limiter's masks,
// so an IPv6 client can't dodge the limit by rotating addresses in its /64.
func rateLimitKey(opts limiter.Options) mgin.KeyGetter {
	v4Bits := maskBits(opts.IPv4Mask, 32)
	v6Bits := maskBits(opts.IPv6Mask, 128)

	return func(c *gin.Context) string {
		ip := c.ClientIP()
		addr, err := netip.ParseAddr(ip)
		if err != nil {
			return ip
		}
		addr = addr.WithZone("").Unmap()

		bits := v6Bits
		if addr.Is4() {
			bits = v4Bits
		}
		return netip.PrefixFrom(addr, bits).Masked().Addr().String()
	}
}

// maskBits returns the prefix length of mask, or size if mask isn't size bits long.
func maskBits(mask net.IPMask, size int) int {
	ones, bits := mask.Size()
	if bits != size {
		return size
	}
	return ones
}

// ipExcluded reports whether ip is inside any of the prefixes.
// An unparseable ip is never excluded.
func ipExcluded(ip string, exclude []netip.Prefix) bool {
	addr, err := netip.ParseAddr(ip)
	if err != nil {
		return false
	}
	addr = addr.WithZone("").Unmap()

	for _, prefix := range exclude {
		if prefix.Contains(addr) {
			return true
		}
	}
	return false
}
