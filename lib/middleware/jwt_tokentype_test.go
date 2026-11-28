package middleware_test

import (
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v5"
	"github.com/pilinux/gorest/lib/middleware"
)

var (
	allAlgs        = []string{"HS256", "HS384", "HS512", "ES256", "ES384", "ES512", "EdDSA", "RS256", "RS384", "RS512"}
	asymmetricAlgs = []string{"ES256", "ES384", "ES512", "EdDSA", "RS256", "RS384", "RS512"}
)

// setTokenTypeParams sets JWT params for alg with keys generated in memory,
// and restores the previous params when the test ends.
func setTokenTypeParams(t *testing.T, alg string) {
	t.Helper()
	saved := middleware.JWTParams
	t.Cleanup(func() { middleware.JWTParams = saved })

	middleware.JWTParams = middleware.JWTParameters{} // drop keys left by other tests
	setParamsJWT()
	middleware.JWTParams.Algorithm = alg
	loadKeys(t, alg)
}

// loadKeys generates a key pair for alg and loads both halves.
func loadKeys(t *testing.T, alg string) {
	t.Helper()
	switch alg {
	case "ES256", "ES384", "ES512":
		curve := map[string]elliptic.Curve{"ES256": elliptic.P256(), "ES384": elliptic.P384(), "ES512": elliptic.P521()}[alg]
		key, err := ecdsa.GenerateKey(curve, rand.Reader)
		if err != nil {
			t.Fatalf("failed to generate ECDSA key: %v", err)
		}
		middleware.JWTParams.PrivKeyECDSA = key
		middleware.JWTParams.PubKeyECDSA = &key.PublicKey
	case "EdDSA":
		pub, priv, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			t.Fatalf("failed to generate EdDSA key: %v", err)
		}
		middleware.JWTParams.PrivKeyEdDSA = priv
		middleware.JWTParams.PubKeyEdDSA = pub
	case "RS256", "RS384", "RS512":
		key, err := rsa.GenerateKey(rand.Reader, 2048)
		if err != nil {
			t.Fatalf("failed to generate RSA key: %v", err)
		}
		middleware.JWTParams.PrivKeyRSA = key
		middleware.JWTParams.PubKeyRSA = &key.PublicKey
	}
}

// dropPrivateKeys leaves only the public keys, like a verify-only setup.
func dropPrivateKeys() {
	middleware.JWTParams.PrivKeyECDSA = nil
	middleware.JWTParams.PrivKeyEdDSA = nil
	middleware.JWTParams.PrivKeyRSA = nil
}

// dropPublicKeys leaves only the private keys.
func dropPublicKeys() {
	middleware.JWTParams.PubKeyECDSA = nil
	middleware.JWTParams.PubKeyEdDSA = nil
	middleware.JWTParams.PubKeyRSA = nil
}

// swapPrivateKey loads the private key of a fresh pair and keeps the public
// key, like an own private key next to an external issuer's public key.
func swapPrivateKey(t *testing.T, alg string) {
	t.Helper()
	ecdsaPub, edPub, rsaPub := middleware.JWTParams.PubKeyECDSA, middleware.JWTParams.PubKeyEdDSA, middleware.JWTParams.PubKeyRSA
	loadKeys(t, alg)
	middleware.JWTParams.PubKeyECDSA, middleware.JWTParams.PubKeyEdDSA, middleware.JWTParams.PubKeyRSA = ecdsaPub, edPub, rsaPub
}

// tokenTypeRouter mounts JWT() on /access and RefreshJWT() on /refresh.
func tokenTypeRouter() *gin.Engine {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.GET("/access", middleware.JWT(), func(c *gin.Context) {
		c.Status(http.StatusOK)
	})
	router.POST("/refresh", middleware.RefreshJWT(), func(c *gin.Context) {
		c.Status(http.StatusOK)
	})
	return router
}

// typeErrBody is the response body when validTokenType rejects a token.
const typeErrBody = `"invalid token type"`

// checkTokenType sends token as a Bearer token and checks the status code and
// whether the tokenType check (not the signature check) rejected it.
func checkTokenType(t *testing.T, router *gin.Engine, name, method, path, token string, wantCode int, wantTypeErr bool) {
	t.Helper()
	req := httptest.NewRequest(method, path, nil)
	req.Header.Set("Authorization", "Bearer "+token)
	res := httptest.NewRecorder()
	router.ServeHTTP(res, req)

	if res.Code != wantCode {
		t.Errorf("%s: expected status code %d, got %d", name, wantCode, res.Code)
	}
	if gotTypeErr := res.Body.String() == typeErrBody; gotTypeErr != wantTypeErr {
		t.Errorf("%s: expected rejection by tokenType check %v, got %v (body: %s)", name, wantTypeErr, gotTypeErr, res.Body.String())
	}
}

// isAsymmetric reports whether alg signs both token types with one key.
func isAsymmetric(alg string) bool {
	return !strings.HasPrefix(alg, "HS")
}

// signToken signs a token with the key GetJWT uses for keyType and sets the
// tokenType claim to claimType; an empty claimType gives an untyped token.
func signToken(t *testing.T, keyType, claimType string) string {
	t.Helper()
	key := any(middleware.JWTParams.AccessKey)
	ttl := middleware.JWTParams.AccessKeyTTL
	if keyType == middleware.TokenTypeRefresh {
		key = middleware.JWTParams.RefreshKey
		ttl = middleware.JWTParams.RefreshKeyTTL
	}
	switch middleware.JWTParams.Algorithm {
	case "ES256", "ES384", "ES512":
		key = middleware.JWTParams.PrivKeyECDSA
	case "EdDSA":
		key = middleware.JWTParams.PrivKeyEdDSA
	case "RS256", "RS384", "RS512":
		key = middleware.JWTParams.PrivKeyRSA
	}
	claims := middleware.JWTClaims{
		MyCustomClaims: customClaims,
		TokenType:      claimType,
		RegisteredClaims: jwt.RegisteredClaims{
			ExpiresAt: jwt.NewNumericDate(time.Now().Add(time.Minute * time.Duration(ttl))),
			IssuedAt:  jwt.NewNumericDate(time.Now()),
			ID:        "test-" + keyType + "-" + claimType,
		},
	}
	token := jwt.NewWithClaims(jwt.GetSigningMethod(middleware.JWTParams.Algorithm), claims)
	signed, err := token.SignedString(key)
	if err != nil {
		t.Fatalf("failed to sign %s token: %v", keyType, err)
	}
	return signed
}

// legacyToken signs a token the way GetJWT did before the tokenType claim
// existed: same keys, no tokenType.
func legacyToken(t *testing.T, keyType string) string {
	t.Helper()
	return signToken(t, keyType, "")
}

// TestJWTTokenTypeSeparation checks that an access token is refused by
// RefreshJWT() and a refresh token by JWT(), for every algorithm family.
func TestJWTTokenTypeSeparation(t *testing.T) {
	for _, alg := range allAlgs {
		t.Run(alg, func(t *testing.T) {
			setTokenTypeParams(t, alg)
			router := tokenTypeRouter()

			accessJWT, _, err := middleware.GetJWT(customClaims, middleware.TokenTypeAccess)
			if err != nil {
				t.Fatalf("error creating access JWT: %v", err)
			}
			refreshJWT, _, err := middleware.GetJWT(customClaims, middleware.TokenTypeRefresh)
			if err != nil {
				t.Fatalf("error creating refresh JWT: %v", err)
			}

			// with HMAC a swapped token already fails the signature check
			asym := isAsymmetric(alg)
			tests := []struct {
				name        string
				method      string
				path        string
				token       string
				wantCode    int
				wantTypeErr bool
			}{
				{"access token on JWT()", "GET", "/access", accessJWT, http.StatusOK, false},
				{"refresh token on RefreshJWT()", "POST", "/refresh", refreshJWT, http.StatusOK, false},
				{"refresh token on JWT()", "GET", "/access", refreshJWT, http.StatusUnauthorized, asym},
				{"access token on RefreshJWT()", "POST", "/refresh", accessJWT, http.StatusUnauthorized, asym},
			}
			for _, tc := range tests {
				checkTokenType(t, router, tc.name, tc.method, tc.path, tc.token, tc.wantCode, tc.wantTypeErr)
			}
		})
	}
}

// TestJWTTokenTypeLegacy checks untyped tokens when gorest auth signs them:
// accepted with HMAC (separate keys keep the types apart), refused with an
// asymmetric algorithm (the signature cannot tell them apart).
func TestJWTTokenTypeLegacy(t *testing.T) {
	tests := []struct {
		alg      string
		expected int
	}{
		{"HS256", http.StatusOK},
		{"HS384", http.StatusOK},
		{"HS512", http.StatusOK},
		{"ES256", http.StatusUnauthorized},
		{"ES384", http.StatusUnauthorized},
		{"ES512", http.StatusUnauthorized},
		{"EdDSA", http.StatusUnauthorized},
		{"RS256", http.StatusUnauthorized},
		{"RS384", http.StatusUnauthorized},
		{"RS512", http.StatusUnauthorized},
	}
	for _, tc := range tests {
		t.Run(tc.alg, func(t *testing.T) {
			setTokenTypeParams(t, tc.alg)
			router := tokenTypeRouter()

			asym := isAsymmetric(tc.alg)
			checkTokenType(t, router, "legacy access token on JWT()", "GET", "/access",
				legacyToken(t, middleware.TokenTypeAccess), tc.expected, asym)
			checkTokenType(t, router, "legacy refresh token on RefreshJWT()", "POST", "/refresh",
				legacyToken(t, middleware.TokenTypeRefresh), tc.expected, asym)
			// a swapped legacy token is refused by the separate HMAC keys or
			// by the missing tokenType claim
			checkTokenType(t, router, "legacy access token on RefreshJWT()", "POST", "/refresh",
				legacyToken(t, middleware.TokenTypeAccess), http.StatusUnauthorized, asym)
			checkTokenType(t, router, "legacy refresh token on JWT()", "GET", "/access",
				legacyToken(t, middleware.TokenTypeRefresh), http.StatusUnauthorized, asym)
		})
	}
}

// TestJWTTokenTypeThirdParty checks a verify-only setup (public key only, as
// with Clerk): untyped tokens pass JWT() but never RefreshJWT(), and typed
// gorest tokens are still kept apart.
func TestJWTTokenTypeThirdParty(t *testing.T) {
	for _, alg := range asymmetricAlgs {
		t.Run(alg, func(t *testing.T) {
			setTokenTypeParams(t, alg)
			router := tokenTypeRouter()

			untypedJWT := legacyToken(t, middleware.TokenTypeAccess)
			accessJWT, _, err := middleware.GetJWT(customClaims, middleware.TokenTypeAccess)
			if err != nil {
				t.Fatalf("error creating access JWT: %v", err)
			}
			refreshJWT, _, err := middleware.GetJWT(customClaims, middleware.TokenTypeRefresh)
			if err != nil {
				t.Fatalf("error creating refresh JWT: %v", err)
			}
			dropPrivateKeys()

			tests := []struct {
				name        string
				method      string
				path        string
				token       string
				wantCode    int
				wantTypeErr bool
			}{
				{"untyped token on JWT()", "GET", "/access", untypedJWT, http.StatusOK, false},
				{"untyped token on RefreshJWT()", "POST", "/refresh", untypedJWT, http.StatusUnauthorized, true},
				{"access token on JWT()", "GET", "/access", accessJWT, http.StatusOK, false},
				{"refresh token on RefreshJWT()", "POST", "/refresh", refreshJWT, http.StatusOK, false},
				{"refresh token on JWT()", "GET", "/access", refreshJWT, http.StatusUnauthorized, true},
				{"access token on RefreshJWT()", "POST", "/refresh", accessJWT, http.StatusUnauthorized, true},
			}
			for _, tc := range tests {
				checkTokenType(t, router, tc.name, tc.method, tc.path, tc.token, tc.wantCode, tc.wantTypeErr)
			}
		})
	}
}

// TestIsGorestIssuer checks that gorest counts as the issuer only when the
// loaded private key matches the loaded public key of the configured algorithm.
func TestIsGorestIssuer(t *testing.T) {
	tests := []struct {
		name   string
		alg    string           // algorithm under test
		keyAlg string           // algorithm whose keys are loaded
		modify func(*testing.T) // changes the loaded keys, if set
		want   bool
	}{
		{"ECDSA matching pair", "ES256", "ES256", nil, true},
		{"EdDSA matching pair", "EdDSA", "EdDSA", nil, true},
		{"RSA matching pair", "RS256", "RS256", nil, true},
		{"ECDSA mismatched pair", "ES256", "ES256", func(t *testing.T) { swapPrivateKey(t, "ES256") }, false},
		{"EdDSA mismatched pair", "EdDSA", "EdDSA", func(t *testing.T) { swapPrivateKey(t, "EdDSA") }, false},
		{"RSA mismatched pair", "RS256", "RS256", func(t *testing.T) { swapPrivateKey(t, "RS256") }, false},
		{"ECDSA public key only", "ES256", "ES256", func(*testing.T) { dropPrivateKeys() }, false},
		{"EdDSA public key only", "EdDSA", "EdDSA", func(*testing.T) { dropPrivateKeys() }, false},
		{"RSA public key only", "RS256", "RS256", func(*testing.T) { dropPrivateKeys() }, false},
		{"ECDSA private key only", "ES256", "ES256", func(*testing.T) { dropPublicKeys() }, false},
		{"EdDSA private key only", "EdDSA", "EdDSA", func(*testing.T) { dropPublicKeys() }, false},
		{"RSA private key only", "RS256", "RS256", func(*testing.T) { dropPublicKeys() }, false},
		{"ECDSA with RSA keys only", "ES256", "RS256", nil, false},
		{"HMAC with ECDSA keys loaded", "HS256", "ES256", nil, false},
		{"empty algorithm", "", "ES256", nil, false},
		{"unknown algorithm", "none", "RS256", nil, false},
		{"non-canonical algorithm name", "es256", "ES256", nil, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			setTokenTypeParams(t, tc.keyAlg)
			if tc.modify != nil {
				tc.modify(t)
			}
			middleware.JWTParams.Algorithm = tc.alg

			if got := middleware.IsGorestIssuer(); got != tc.want {
				t.Errorf("expected %v, got %v", tc.want, got)
			}
		})
	}
}

// TestJWTTokenTypeExternalIssuer checks an own private key next to an external
// issuer's public key: untyped external tokens pass JWT() but never
// RefreshJWT().
func TestJWTTokenTypeExternalIssuer(t *testing.T) {
	for _, alg := range asymmetricAlgs {
		t.Run(alg, func(t *testing.T) {
			setTokenTypeParams(t, alg)
			router := tokenTypeRouter()

			externalJWT := legacyToken(t, middleware.TokenTypeAccess) // signed by the external issuer
			swapPrivateKey(t, alg)

			checkTokenType(t, router, "external token on JWT()", "GET", "/access",
				externalJWT, http.StatusOK, false)
			checkTokenType(t, router, "external token on RefreshJWT()", "POST", "/refresh",
				externalJWT, http.StatusUnauthorized, true)
		})
	}
}

// TestJWTTokenTypeUnknown checks that a tokenType other than "access" or
// "refresh" is refused by both middlewares, for every algorithm family.
func TestJWTTokenTypeUnknown(t *testing.T) {
	for _, alg := range allAlgs {
		t.Run(alg, func(t *testing.T) {
			setTokenTypeParams(t, alg)
			router := tokenTypeRouter()

			for _, claimType := range []string{"foo", "ACCESS", "Refresh", " access"} {
				checkTokenType(t, router, "tokenType "+strconv.Quote(claimType)+" on JWT()", "GET", "/access",
					signToken(t, middleware.TokenTypeAccess, claimType), http.StatusUnauthorized, true)
				checkTokenType(t, router, "tokenType "+strconv.Quote(claimType)+" on RefreshJWT()", "POST", "/refresh",
					signToken(t, middleware.TokenTypeRefresh, claimType), http.StatusUnauthorized, true)
			}
		})
	}
}
