package playconsole

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/chrisgreg/boop/server/internal/config"
)

func TestParseServiceAccount(t *testing.T) {
	raw := saJSON(t, "")
	sa, err := ParseServiceAccount([]byte(raw))
	if err != nil {
		t.Fatal(err)
	}
	if sa.ClientEmail != "boop@proj.iam.gserviceaccount.com" || sa.TokenURI != DefaultTokenURI {
		t.Errorf("sa = %+v", sa)
	}
	if _, err := ParseServiceAccount([]byte(base64.StdEncoding.EncodeToString([]byte(raw)))); err != nil {
		t.Errorf("base64 key: %v", err)
	}
	for _, bad := range []string{"", "not json", `{"client_email":"x"}`, `{"client_email":"x","private_key":"nope"}`} {
		if _, err := ParseServiceAccount([]byte(bad)); err == nil {
			t.Errorf("%q: want error", bad)
		}
	}
	// The error never echoes the key material.
	_, err = ParseServiceAccount([]byte(`{"client_email":"x","private_key":"-----BEGIN PRIVATE KEY-----\nAAAA\n-----END PRIVATE KEY-----\n"}`))
	if err == nil || strings.Contains(err.Error(), "AAAA") {
		t.Errorf("err = %v", err)
	}
}

func TestServiceAccountTokenCaching(t *testing.T) {
	f := newFakeGoogle(t)
	sa, err := ParseServiceAccount([]byte(saJSON(t, f.srv.URL+"/token")))
	if err != nil {
		t.Fatal(err)
	}
	clk := &clock{t: time.Unix(1_800_000_000, 0)}
	ts := NewServiceAccountTokens(sa, f.srv.Client())
	ts.Now = clk.Now
	ctx := context.Background()
	a, err := ts.Token(ctx)
	if err != nil || a != "ya29.tok-1" {
		t.Fatalf("token = %q, %v", a, err)
	}
	clk.Add(50 * time.Minute)
	if b, _ := ts.Token(ctx); b != a {
		t.Errorf("token should be cached until 2 minutes before expiry, got %q", b)
	}
	clk.Add(9 * time.Minute) // 59 min: within the 2 minute margin
	if c, _ := ts.Token(ctx); c != "ya29.tok-2" {
		t.Errorf("token should refresh near expiry, got %q", c)
	}
	// The assertion carries the expected claims and verifies with the key.
	asr, err := ts.assertion(clk.Now())
	if err != nil {
		t.Fatal(err)
	}
	parts := strings.Split(asr, ".")
	cb, _ := base64.RawURLEncoding.DecodeString(parts[1])
	var claims map[string]any
	_ = json.Unmarshal(cb, &claims)
	if claims["iss"] != sa.ClientEmail || claims["aud"] != f.srv.URL+"/token" ||
		claims["scope"] != "https://www.googleapis.com/auth/androidpublisher https://www.googleapis.com/auth/devstorage.read_only" {
		t.Errorf("claims = %v", claims)
	}
}

type oidcFixture struct {
	v   *OIDCVerifier
	f   *fakeGoogle
	clk *clock
	key *rsa.PrivateKey
}

const (
	testAud   = "https://boop.example.com/api/v1/integrations/play/rtdn"
	testEmail = "pubsub-push@proj.iam.gserviceaccount.com"
)

func newOIDCFixture(t *testing.T) *oidcFixture {
	f := newFakeGoogle(t)
	key := testKey(t)
	f.jwks = jwksFor("kid-1", &key.PublicKey)
	f.jwksMaxAge = 3600
	clk := &clock{t: time.Unix(1_800_000_000, 0)}
	v := NewOIDCVerifier(testAud, testEmail, f.srv.Client())
	v.JWKSURL = f.srv.URL + "/certs"
	v.Now = clk.Now
	return &oidcFixture{v: v, f: f, clk: clk, key: key}
}

func (o *oidcFixture) token(t *testing.T, mutate func(map[string]any), kid string, key *rsa.PrivateKey) string {
	t.Helper()
	now := o.clk.Now().Unix()
	claims := map[string]any{"iss": "https://accounts.google.com", "aud": testAud, "sub": "1234", "email": testEmail,
		"email_verified": true, "iat": now, "exp": now + 3600}
	if mutate != nil {
		mutate(claims)
	}
	if key == nil {
		key = o.key
	}
	tok, err := SignRS256(key, map[string]string{"alg": "RS256", "kid": kid, "typ": "JWT"}, claims)
	if err != nil {
		t.Fatal(err)
	}
	return tok
}

func TestOIDCVerify(t *testing.T) {
	o := newOIDCFixture(t)
	other, err := rsa.GenerateKey(rand.Reader, 1024)
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name   string
		mutate func(map[string]any)
		key    *rsa.PrivateKey
		ok     bool
	}{
		{"valid", nil, nil, true},
		{"issuer without scheme", func(c map[string]any) { c["iss"] = "accounts.google.com" }, nil, true},
		{"email case-insensitive", func(c map[string]any) { c["email"] = strings.ToUpper(testEmail) }, nil, true},
		{"audience list", func(c map[string]any) { c["aud"] = []string{"x", testAud} }, nil, true},
		{"within clock skew", func(c map[string]any) { c["exp"] = o.clk.Now().Unix() - 60 }, nil, true},
		{"wrong audience", func(c map[string]any) { c["aud"] = "https://evil.example.com/" }, nil, false},
		{"wrong email", func(c map[string]any) { c["email"] = "attacker@evil.iam.gserviceaccount.com" }, nil, false},
		{"expired", func(c map[string]any) { c["exp"] = o.clk.Now().Unix() - 300 }, nil, false},
		{"no exp", func(c map[string]any) { delete(c, "exp") }, nil, false},
		{"not yet valid", func(c map[string]any) { c["nbf"] = o.clk.Now().Unix() + 600 }, nil, false},
		{"issued in future", func(c map[string]any) { c["iat"] = o.clk.Now().Unix() + 600 }, nil, false},
		{"email unverified", func(c map[string]any) { c["email_verified"] = false }, nil, false},
		{"email_verified missing", func(c map[string]any) { delete(c, "email_verified") }, nil, false},
		{"wrong issuer", func(c map[string]any) { c["iss"] = "https://evil.example.com" }, nil, false},
		{"bad signature", nil, other, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := o.v.Verify(context.Background(), o.token(t, c.mutate, "kid-1", c.key))
			if (err == nil) != c.ok {
				t.Errorf("err = %v, want ok=%v", err, c.ok)
			}
			if err != nil && !errors.Is(err, ErrInvalidToken) {
				t.Errorf("err %v should wrap ErrInvalidToken", err)
			}
		})
	}
	// alg=none and garbage are refused.
	tok := o.token(t, nil, "kid-1", nil)
	parts := strings.Split(tok, ".")
	none := b64([]byte(`{"alg":"none","kid":"kid-1"}`)) + "." + parts[1] + "."
	for _, bad := range []string{none, "abc", "a.b.c", parts[0] + "." + parts[1] + ".AAAA"} {
		if _, err := o.v.Verify(context.Background(), bad); err == nil {
			t.Errorf("%q verified", bad)
		}
	}
}

func TestOIDCJWKSCacheAndRotation(t *testing.T) {
	o := newOIDCFixture(t)
	ctx := context.Background()
	for i := 0; i < 3; i++ {
		if _, err := o.v.Verify(ctx, o.token(t, nil, "kid-1", nil)); err != nil {
			t.Fatal(err)
		}
	}
	if n := o.v.Fetches(); n != 1 {
		t.Errorf("JWKS fetched %d times, want 1 (cached by max-age)", n)
	}
	// Unknown kid triggers one refresh, but not again within the rate limit.
	if _, err := o.v.Verify(ctx, o.token(t, nil, "kid-unknown", nil)); err == nil {
		t.Error("unknown kid verified")
	}
	if _, err := o.v.Verify(ctx, o.token(t, nil, "kid-unknown", nil)); err == nil {
		t.Error("unknown kid verified")
	}
	if n := o.v.Fetches(); n != 1 {
		t.Errorf("refreshes for unknown kid inside rate limit: fetches = %d, want 1", n)
	}
	// Google rotates keys: after the rate limit the new kid is picked up.
	o.f.set(func(f *fakeGoogle) { f.jwks = jwksFor("kid-2", &o.key.PublicKey) })
	o.clk.Add(31 * time.Second)
	if _, err := o.v.Verify(ctx, o.token(t, nil, "kid-2", nil)); err != nil {
		t.Errorf("rotated key: %v", err)
	}
	if n := o.v.Fetches(); n != 2 {
		t.Errorf("fetches = %d, want 2", n)
	}
	// The cache expires after max-age.
	o.clk.Add(2 * time.Hour)
	if _, err := o.v.Verify(ctx, o.token(t, nil, "kid-2", nil)); err != nil {
		t.Fatal(err)
	}
	if n := o.v.Fetches(); n != 3 {
		t.Errorf("fetches after max-age = %d, want 3", n)
	}
}

func TestAuthenticateRTDN(t *testing.T) {
	ctx := context.Background()
	o := newOIDCFixture(t)
	mk := func(cfg config.PlayConsole) *Service {
		s := New(Options{Config: cfg, DB: nil, HTTP: o.f.srv.Client(), JWKSURL: o.f.srv.URL + "/certs", Now: o.clk.Now})
		return s
	}
	req := func(bearer, header, query string) *http.Request {
		u := "/api/v1/integrations/play/rtdn"
		if query != "" {
			u += "?token=" + query
		}
		r := httptest.NewRequest("POST", u, nil).WithContext(ctx)
		if bearer != "" {
			r.Header.Set("Authorization", "Bearer "+bearer)
		}
		if header != "" {
			r.Header.Set(TokenHeader, header)
		}
		return r
	}
	good := o.token(t, nil, "kid-1", nil)
	const secret = "s3cret-token-0123456789"

	// Unconfigured: fail closed, even with credentials.
	none := mk(config.PlayConsole{})
	if err := none.AuthenticateRTDN(req(good, secret, "")); !errors.Is(err, ErrRTDNUnconfigured) {
		t.Errorf("unconfigured: %v", err)
	}
	// Service account without an audience is not OIDC.
	noAud := mk(config.PlayConsole{RTDNServiceAccount: testEmail})
	if err := noAud.AuthenticateRTDN(req(good, "", "")); !errors.Is(err, ErrRTDNUnconfigured) {
		t.Errorf("no audience: %v", err)
	}

	oidc := mk(config.PlayConsole{RTDNServiceAccount: testEmail, RTDNAudience: testAud})
	if err := oidc.AuthenticateRTDN(req(good, "", "")); err != nil {
		t.Errorf("oidc valid: %v", err)
	}
	if err := oidc.AuthenticateRTDN(req("", "", "")); !errors.Is(err, ErrRTDNUnauthorized) {
		t.Errorf("oidc missing: %v", err)
	}
	if err := oidc.AuthenticateRTDN(req(o.token(t, func(c map[string]any) { c["aud"] = "x" }, "kid-1", nil), "", "")); !errors.Is(err, ErrRTDNUnauthorized) {
		t.Errorf("oidc wrong aud: %v", err)
	}
	if err := oidc.AuthenticateRTDN(req("", secret, "")); !errors.Is(err, ErrRTDNUnauthorized) {
		t.Errorf("token without token configured: %v", err)
	}

	tok := mk(config.PlayConsole{RTDNToken: secret})
	if err := tok.AuthenticateRTDN(req("", secret, "")); err != nil {
		t.Errorf("header token: %v", err)
	}
	// The query parameter is refused: it would leak into proxy access logs.
	if err := tok.AuthenticateRTDN(req("", "", secret)); !errors.Is(err, ErrRTDNUnauthorized) {
		t.Errorf("query token must be refused: %v", err)
	}
	if err := tok.AuthenticateRTDN(req("", "wrong-token-0123456789", "")); !errors.Is(err, ErrRTDNUnauthorized) {
		t.Errorf("wrong token: %v", err)
	}
	if err := tok.AuthenticateRTDN(req(good, "", "")); !errors.Is(err, ErrRTDNUnauthorized) {
		t.Errorf("bearer with token-only mode: %v", err)
	}

	both := mk(config.PlayConsole{RTDNServiceAccount: testEmail, RTDNAudience: testAud, RTDNToken: secret})
	if both.AuthenticateRTDN(req(good, "", "")) != nil || both.AuthenticateRTDN(req("", secret, "")) != nil {
		t.Error("both modes should be accepted")
	}
	if config.PlayConsole.RTDNAuthMode(config.PlayConsole{RTDNServiceAccount: testEmail, RTDNAudience: testAud, RTDNToken: secret}) != config.RTDNAuthOIDC {
		t.Error("oidc is the preferred mode")
	}
}

// A JWKS refresh in flight never blocks a request whose (stale) key is
// already cached, and concurrent unknown-kid requests share one download.
func TestOIDCJWKSRefreshDoesNotBlockCachedReads(t *testing.T) {
	o := newOIDCFixture(t)
	ctx := context.Background()
	if _, err := o.v.Verify(ctx, o.token(t, nil, "kid-1", nil)); err != nil {
		t.Fatal(err)
	}
	gate := make(chan struct{})
	o.f.set(func(f *fakeGoogle) { f.jwksGate = gate })
	o.clk.Add(2 * time.Hour) // cache expired: the next verify refreshes
	started := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		close(started)
		// Unknown kid: must wait for the refresh.
		_, err := o.v.Verify(ctx, o.token(t, nil, "kid-new", nil))
		done <- err
	}()
	<-started
	deadline := time.Now().Add(2 * time.Second)
	for o.v.Fetches() < 2 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if o.v.Fetches() != 2 {
		t.Fatalf("refresh did not start: fetches=%d", o.v.Fetches())
	}
	// The download is stuck; a cached-kid request still verifies at once.
	t0 := time.Now()
	for i := 0; i < 5; i++ {
		if _, err := o.v.Verify(ctx, o.token(t, nil, "kid-1", nil)); err != nil {
			t.Fatalf("cached key during refresh: %v", err)
		}
	}
	if d := time.Since(t0); d > time.Second {
		t.Fatalf("cached reads blocked for %v", d)
	}
	if o.v.Fetches() != 2 {
		t.Errorf("cached reads started extra downloads: %d", o.v.Fetches())
	}
	o.f.set(func(f *fakeGoogle) { f.jwks = jwksFor("kid-new", &o.key.PublicKey) })
	close(gate)
	if err := <-done; err != nil {
		t.Errorf("unknown kid after refresh: %v", err)
	}
}

// Failed refreshes back off 5s, 10s, 20s ... 60s, and a stale key set stops
// verifying MaxStale after its expiry (fail closed).
func TestOIDCJWKSBackoffAndMaxStale(t *testing.T) {
	o := newOIDCFixture(t)
	o.v.MaxStale = 3 * time.Hour
	ctx := context.Background()
	verify := func() error {
		_, err := o.v.Verify(ctx, o.token(t, nil, "kid-1", nil))
		return err
	}
	if err := verify(); err != nil {
		t.Fatal(err)
	}
	o.f.set(func(f *fakeGoogle) { f.jwksStatus = 503 })
	o.clk.Add(time.Hour + time.Second) // expired (max-age 3600)
	if err := verify(); err != nil {
		t.Fatalf("stale key within MaxStale: %v", err)
	}
	if o.v.Fetches() != 2 {
		t.Fatalf("fetches = %d, want 2", o.v.Fetches())
	}
	// Inside the 5s backoff: no new download.
	o.clk.Add(4 * time.Second)
	_ = verify()
	if o.v.Fetches() != 2 {
		t.Errorf("download inside 5s backoff: %d", o.v.Fetches())
	}
	o.clk.Add(time.Second) // 5s after the first failure
	if err := verify(); err != nil || o.v.Fetches() != 3 {
		t.Fatalf("after 5s backoff: fetches=%d err=%v", o.v.Fetches(), err)
	}
	for i, wait := range []time.Duration{10, 20, 40, 60, 60} {
		o.clk.Add(wait*time.Second - time.Second)
		_ = verify()
		if o.v.Fetches() != 3+i {
			t.Fatalf("step %d: download before the %ds backoff ended (fetches=%d)", i, wait, o.v.Fetches())
		}
		o.clk.Add(time.Second)
		if err := verify(); err != nil {
			t.Fatalf("step %d: stale key: %v", i, err)
		}
		if o.v.Fetches() != 4+i {
			t.Fatalf("step %d: no download after the %ds backoff (fetches=%d)", i, wait, o.v.Fetches())
		}
	}
	// Past expiry + MaxStale the stale keys are refused.
	o.clk.Add(3 * time.Hour)
	if err := verify(); err == nil || !errors.Is(err, ErrInvalidToken) {
		t.Fatalf("stale beyond MaxStale verified: %v", err)
	}
	// Recovery: the endpoint is back, the next attempt after backoff succeeds.
	o.f.set(func(f *fakeGoogle) { f.jwksStatus = 0 })
	o.clk.Add(time.Minute)
	if err := verify(); err != nil {
		t.Fatalf("after recovery: %v", err)
	}
}
