package middleware_test

import (
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/ulule/limiter/v3"
	"github.com/ulule/limiter/v3/drivers/store/memory"

	"github.com/pilinux/gorest/lib"
	"github.com/pilinux/gorest/lib/middleware"
)

// TestRateLimit tests the RateLimit middleware.
func TestRateLimit(t *testing.T) {
	tests := []struct {
		name           string
		rateLimit      string
		trustedProxy   string
		expectedStatus int
	}{
		{
			name:           "Nil limiter instance, should pass",
			rateLimit:      "",
			trustedProxy:   "",
			expectedStatus: http.StatusOK,
		},
		{
			name:           "Non-nil limiter instance, pass 2 requests in a second, then fail",
			rateLimit:      "2-S",
			trustedProxy:   "",
			expectedStatus: http.StatusTooManyRequests,
		},
	}

	for i := range tests {
		test := tests[i]
		t.Run(test.name, func(t *testing.T) {
			limiterInstance, err := lib.InitRateLimiter(test.rateLimit, test.trustedProxy)
			if err != nil {
				t.Errorf("expected error: %v, got: %v", nil, err)
			}

			// set up a gin router and handler
			gin.SetMode(gin.TestMode)
			router := gin.New()
			err = router.SetTrustedProxies(nil)
			if err != nil {
				t.Errorf("failed to set trusted proxies to nil")
			}
			router.TrustedPlatform = "X-Real-Ip"

			// define the handler function
			handler := middleware.RateLimit(limiterInstance)

			// add the handler to the router
			router.Use(handler)

			router.GET("/", func(c *gin.Context) {
				c.JSON(200, gin.H{
					"message": "ok",
				})
			})

			// create 3 test requests
			for i := range 3 {
				req, err := http.NewRequest("GET", "/", nil)
				if err != nil {
					t.Fatalf("expected no error, got: %v", err)
				}

				// create a test recorder
				w := httptest.NewRecorder()

				// serve the request
				router.ServeHTTP(w, req)

				// check the response status code for the first 2 requests
				if i < 2 && w.Code != http.StatusOK {
					t.Errorf("expected status code: %v, got: %v", http.StatusOK, w.Code)
				}

				// check the response status code for the 3rd request
				if i == 2 && w.Code != test.expectedStatus {
					t.Errorf("expected status code: %v, got: %v", test.expectedStatus, w.Code)
				}
			}
		})
	}
}

// rateLimitRequest is one request sent by a rate limit test.
type rateLimitRequest struct {
	header     string // X-Real-Ip value; empty sends none
	remoteAddr string // empty keeps httptest's default
}

type rateLimitExcludeTest struct {
	name        string
	exclude     []string
	req         rateLimitRequest
	wantLimited bool // the second request gets 429
}

// newRateLimitRouter builds a router with a fresh 1-M limiter, trusting X-Real-Ip.
func newRateLimitRouter(t *testing.T, exclude ...netip.Prefix) *gin.Engine {
	t.Helper()
	limiterInstance, err := lib.InitRateLimiter("1-M", "X-Real-Ip")
	if err != nil {
		t.Fatalf("InitRateLimiter: %v", err)
	}
	return newRateLimitRouterWith(t, limiterInstance, exclude...)
}

// newRateLimitRouterWith builds a router around the given limiter, trusting X-Real-Ip.
func newRateLimitRouterWith(t *testing.T, limiterInstance *limiter.Limiter, exclude ...netip.Prefix) *gin.Engine {
	t.Helper()
	gin.SetMode(gin.TestMode)
	router := gin.New()
	if err := router.SetTrustedProxies(nil); err != nil {
		t.Fatalf("SetTrustedProxies: %v", err)
	}
	router.TrustedPlatform = "X-Real-Ip"
	router.Use(middleware.RateLimit(limiterInstance, exclude...))
	router.GET("/", func(c *gin.Context) {
		c.String(http.StatusOK, "ok")
	})
	return router
}

// serveRateLimit sends one request and returns the recorder.
func serveRateLimit(router *gin.Engine, r rateLimitRequest) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	if r.header != "" {
		req.Header.Set("X-Real-Ip", r.header)
	}
	if r.remoteAddr != "" {
		req.RemoteAddr = r.remoteAddr
	}
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	return w
}

// TestRateLimitExclude tests that excluded IPs and CIDRs skip the limiter.
func TestRateLimitExclude(t *testing.T) {
	exclude := []string{"203.0.113.7/32", "10.0.0.0/8", "2001:db8::/32", "192.0.2.0/24"}
	tests := []rateLimitExcludeTest{
		{name: "exempt IPv4 via header", exclude: exclude, req: rateLimitRequest{header: "203.0.113.7"}},
		{name: "non-exempt IPv4 via header", exclude: exclude, req: rateLimitRequest{header: "203.0.113.8"}, wantLimited: true},
		{name: "IPv4 inside exempt CIDR", exclude: exclude, req: rateLimitRequest{header: "10.1.2.3"}},
		{name: "IPv4-mapped IPv6 inside exempt CIDR", exclude: exclude, req: rateLimitRequest{header: "::ffff:10.1.2.3"}},
		{name: "exempt IPv6 via header", exclude: exclude, req: rateLimitRequest{header: "2001:db8:abcd::1"}},
		{name: "non-exempt IPv6 via header", exclude: exclude, req: rateLimitRequest{header: "2001:db9::1"}, wantLimited: true},
		{name: "exempt IPv4 via RemoteAddr", exclude: exclude, req: rateLimitRequest{remoteAddr: "192.0.2.10:1234"}},
		{name: "non-exempt IPv4 via RemoteAddr", exclude: exclude, req: rateLimitRequest{remoteAddr: "198.51.100.1:1234"}, wantLimited: true},
		{name: "exempt IPv6 via RemoteAddr", exclude: exclude, req: rateLimitRequest{remoteAddr: "[2001:db8::5]:1234"}},
		{name: "non-exempt IPv6 via RemoteAddr", exclude: exclude, req: rateLimitRequest{remoteAddr: "[2001:db9::5]:1234"}, wantLimited: true},
		{name: "unparseable header is not exempt", exclude: exclude, req: rateLimitRequest{header: "not-an-ip"}, wantLimited: true},
		{name: "zoned IPv6 inside exempt CIDR", exclude: []string{"fe80::/10"}, req: rateLimitRequest{header: "fe80::1%eth0"}},
		{name: "no exclusions", req: rateLimitRequest{header: "203.0.113.7"}, wantLimited: true},
	}

	for i := range tests {
		tc := tests[i]
		t.Run(tc.name, func(t *testing.T) {
			var prefixes []netip.Prefix
			for _, p := range tc.exclude {
				prefixes = append(prefixes, netip.MustParsePrefix(p))
			}
			router := newRateLimitRouter(t, prefixes...)

			for n := range 3 {
				w := serveRateLimit(router, tc.req)
				limitHeader := w.Header().Get("X-RateLimit-Limit")

				if !tc.wantLimited {
					if w.Code != http.StatusOK {
						t.Errorf("request %d: expected %d, got %d", n+1, http.StatusOK, w.Code)
					}
					if limitHeader != "" {
						t.Errorf("request %d: expected no X-RateLimit-Limit, got %q", n+1, limitHeader)
					}
					continue
				}

				want := http.StatusTooManyRequests
				if n == 0 {
					want = http.StatusOK
				}
				if w.Code != want {
					t.Errorf("request %d: expected %d, got %d", n+1, want, w.Code)
				}
				if limitHeader != "1" {
					t.Errorf("request %d: expected X-RateLimit-Limit 1, got %q", n+1, limitHeader)
				}
			}
		})
	}
}

type rateLimitIPv6MaskTest struct {
	name        string
	exclude     []string
	first       rateLimitRequest
	second      rateLimitRequest
	wantLimited bool // the second request gets 429
}

// TestRateLimitIPv6Mask tests that IPv6 clients are limited per /64 and that
// exemptions are checked on the unmasked IP.
func TestRateLimitIPv6Mask(t *testing.T) {
	tests := []rateLimitIPv6MaskTest{
		{
			name:        "two addresses in one /64 share a bucket (header)",
			first:       rateLimitRequest{header: "2001:db8:1:2::1"},
			second:      rateLimitRequest{header: "2001:db8:1:2:ffff:ffff:ffff:ffff"},
			wantLimited: true,
		},
		{
			name:        "two addresses in one /64 share a bucket (RemoteAddr)",
			first:       rateLimitRequest{remoteAddr: "[2001:db8:1:2::1]:1234"},
			second:      rateLimitRequest{remoteAddr: "[2001:db8:1:2::2]:4321"},
			wantLimited: true,
		},
		{
			name:   "addresses in different /64s have separate buckets",
			first:  rateLimitRequest{header: "2001:db8:1:2::1"},
			second: rateLimitRequest{header: "2001:db8:1:3::1"},
		},
		{
			name:   "IPv4 stays per address",
			first:  rateLimitRequest{header: "198.51.100.1"},
			second: rateLimitRequest{header: "198.51.100.2"},
		},
		{
			name:        "IPv4-mapped IPv6 shares a bucket with its IPv4 address",
			first:       rateLimitRequest{header: "::ffff:198.51.100.1"},
			second:      rateLimitRequest{header: "198.51.100.1"},
			wantLimited: true,
		},
		{
			name:        "exempt /128 does not exempt its /64 neighbour",
			exclude:     []string{"2001:db8:1:2::1/128"},
			first:       rateLimitRequest{header: "2001:db8:1:2::2"},
			second:      rateLimitRequest{header: "2001:db8:1:2::3"},
			wantLimited: true,
		},
		{
			name:    "exempt /128 passes while its /64 neighbour is limited",
			exclude: []string{"2001:db8:1:2::1/128"},
			first:   rateLimitRequest{header: "2001:db8:1:2::2"},
			second:  rateLimitRequest{header: "2001:db8:1:2::1"},
		},
	}

	for i := range tests {
		tc := tests[i]
		t.Run(tc.name, func(t *testing.T) {
			var prefixes []netip.Prefix
			for _, p := range tc.exclude {
				prefixes = append(prefixes, netip.MustParsePrefix(p))
			}
			router := newRateLimitRouter(t, prefixes...)

			if w := serveRateLimit(router, tc.first); w.Code != http.StatusOK {
				t.Fatalf("first request: expected %d, got %d", http.StatusOK, w.Code)
			}
			want := http.StatusOK
			if tc.wantLimited {
				want = http.StatusTooManyRequests
			}
			if w := serveRateLimit(router, tc.second); w.Code != want {
				t.Errorf("second request: expected %d, got %d", want, w.Code)
			}
		})
	}
}

type rateLimitMaskTest struct {
	name        string
	options     []limiter.Option
	first       rateLimitRequest
	second      rateLimitRequest
	wantLimited bool // the second request gets 429
}

// TestRateLimitLimiterMasks tests that the key follows the limiter's own masks.
func TestRateLimitLimiterMasks(t *testing.T) {
	tests := []rateLimitMaskTest{
		{
			name:        "custom IPv4 /24 mask shares a bucket",
			options:     []limiter.Option{limiter.WithIPv4Mask(net.CIDRMask(24, 32))},
			first:       rateLimitRequest{header: "198.51.100.1"},
			second:      rateLimitRequest{header: "198.51.100.2"},
			wantLimited: true,
		},
		{
			name:   "default masks keep IPv6 per address",
			first:  rateLimitRequest{header: "2001:db8:1:2::1"},
			second: rateLimitRequest{header: "2001:db8:1:2::2"},
		},
		{
			name:    "IPv6 mask of the wrong size falls back to /128",
			options: []limiter.Option{limiter.WithIPv6Mask(net.CIDRMask(24, 32))},
			first:   rateLimitRequest{header: "2001:db8:1:2::1"},
			second:  rateLimitRequest{header: "2001:db8:1:2::2"},
		},
		{
			name:    "nil IPv4 mask falls back to /32",
			options: []limiter.Option{limiter.WithIPv4Mask(nil)},
			first:   rateLimitRequest{header: "198.51.100.1"},
			second:  rateLimitRequest{header: "198.51.100.2"},
		},
	}

	for i := range tests {
		tc := tests[i]
		t.Run(tc.name, func(t *testing.T) {
			rate, err := limiter.NewRateFromFormatted("1-M")
			if err != nil {
				t.Fatalf("NewRateFromFormatted: %v", err)
			}
			router := newRateLimitRouterWith(t, limiter.New(memory.NewStore(), rate, tc.options...))

			if w := serveRateLimit(router, tc.first); w.Code != http.StatusOK {
				t.Fatalf("first request: expected %d, got %d", http.StatusOK, w.Code)
			}
			want := http.StatusOK
			if tc.wantLimited {
				want = http.StatusTooManyRequests
			}
			if w := serveRateLimit(router, tc.second); w.Code != want {
				t.Errorf("second request: expected %d, got %d", want, w.Code)
			}
		})
	}
}
