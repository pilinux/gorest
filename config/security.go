package config

import (
	"crypto"
	"net/http"
	"net/netip"

	"github.com/pilinux/gorest/lib"
	"github.com/pilinux/gorest/lib/middleware"
)

// SecurityConfig holds security-related configuration.
type SecurityConfig struct {
	UserPassMinLength int

	MustBasicAuth string
	BasicAuth     struct {
		Username string `json:"-"`
		Password string `json:"-"`
	}

	MustJWT string
	JWT     middleware.JWTParameters

	InvalidateJWT string // when user logs off, invalidate the tokens

	AuthCookieActivate bool
	AuthCookiePath     string
	AuthCookieDomain   string
	AuthCookieSecure   bool
	AuthCookieHTTPOnly bool
	AuthCookieSameSite http.SameSite
	ServeJwtAsResBody  bool

	MustHash string
	HashPass lib.HashPassConfig
	HashSec  string `json:"-"` // optional secret for argon2id hashing

	// data encryption at rest
	MustCipher bool
	CipherKey  []byte `json:"-"` // for 256-bit ChaCha20-Poly1305
	Blake2bSec []byte `json:"-"` // optional secret for blake2b hashing

	VerifyEmail bool
	RecoverPass bool

	MustFW   string
	Firewall struct {
		ListType string
		IP       string
	}

	MustCORS string
	CORS     []middleware.CORSPolicy

	CheckOrigin      string
	RateLimit        string
	RateLimitExclude []netip.Prefix // client IPs/CIDRs that skip the rate limiter
	TrustedPlatform  string

	Must2FA string
	TwoFA   struct {
		Issuer string
		Crypto crypto.Hash
		Digits int

		Status Status2FA
		PathQR string

		DoubleHash bool
	}
}

// Status2FA holds user's 2FA statuses.
type Status2FA struct {
	Verified string
	On       string
	Off      string
	Invalid  string
}
