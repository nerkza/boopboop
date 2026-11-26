package playconsole

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Scopes requested for the service account access token.
var Scopes = []string{
	"https://www.googleapis.com/auth/androidpublisher",
	"https://www.googleapis.com/auth/devstorage.read_only",
}

// DefaultTokenURI is Google's OAuth 2.0 token endpoint.
const DefaultTokenURI = "https://oauth2.googleapis.com/token"

// DefaultJWKSURL serves the keys that sign Google OIDC ID tokens.
const DefaultJWKSURL = "https://www.googleapis.com/oauth2/v3/certs"

// ServiceAccount is the part of a Google service account key file Boop uses.
type ServiceAccount struct {
	ClientEmail  string `json:"client_email"`
	PrivateKeyID string `json:"private_key_id"`
	PrivateKey   string `json:"private_key"`
	TokenURI     string `json:"token_uri"`

	key *rsa.PrivateKey
}

// ParseServiceAccount parses a service account key. raw is the JSON itself or
// its base64 encoding.
func ParseServiceAccount(raw []byte) (*ServiceAccount, error) {
	text := strings.TrimSpace(string(raw))
	if text == "" {
		return nil, errors.New("service account key is empty")
	}
	if !strings.HasPrefix(text, "{") {
		dec, err := decodeBase64(text)
		if err != nil {
			return nil, errors.New("service account key is neither JSON nor base64-encoded JSON")
		}
		text = strings.TrimSpace(string(dec))
	}
	var sa ServiceAccount
	if err := json.Unmarshal([]byte(text), &sa); err != nil {
		return nil, errors.New("service account key is not valid JSON")
	}
	if sa.ClientEmail == "" || sa.PrivateKey == "" {
		return nil, errors.New("service account key needs client_email and private_key")
	}
	if sa.TokenURI == "" {
		sa.TokenURI = DefaultTokenURI
	}
	key, err := parseRSAPrivateKey(sa.PrivateKey)
	if err != nil {
		return nil, err
	}
	sa.key = key
	return &sa, nil
}

// LoadServiceAccount reads the key from path when set, otherwise from inline.
func LoadServiceAccount(inline, path string) (*ServiceAccount, error) {
	if path != "" {
		b, err := os.ReadFile(path)
		if err != nil {
			return nil, fmt.Errorf("read service account key: %w", err)
		}
		return ParseServiceAccount(b)
	}
	return ParseServiceAccount([]byte(inline))
}

func decodeBase64(s string) ([]byte, error) {
	s = strings.Map(func(r rune) rune {
		if r == '\n' || r == '\r' || r == ' ' || r == '\t' {
			return -1
		}
		return r
	}, s)
	for _, enc := range []*base64.Encoding{base64.StdEncoding, base64.RawStdEncoding, base64.URLEncoding, base64.RawURLEncoding} {
		if b, err := enc.DecodeString(s); err == nil {
			return b, nil
		}
	}
	return nil, errors.New("invalid base64")
}

func parseRSAPrivateKey(p string) (*rsa.PrivateKey, error) {
	block, _ := pem.Decode([]byte(p))
	if block == nil {
		return nil, errors.New("service account private_key is not PEM")
	}
	if k, err := x509.ParsePKCS8PrivateKey(block.Bytes); err == nil {
		rk, ok := k.(*rsa.PrivateKey)
		if !ok {
			return nil, errors.New("service account private_key is not an RSA key")
		}
		return rk, nil
	}
	k, err := x509.ParsePKCS1PrivateKey(block.Bytes)
	if err != nil {
		return nil, errors.New("service account private_key cannot be parsed")
	}
	return k, nil
}

// TokenSource returns OAuth 2.0 access tokens.
type TokenSource interface {
	Token(ctx context.Context) (string, error)
}

// ServiceAccountTokens mints RS256 JWT assertions for a service account and
// exchanges them for access tokens, caching each token until two minutes
// before it expires.
type ServiceAccountTokens struct {
	SA     *ServiceAccount
	Scopes []string
	HTTP   *http.Client
	Now    func() time.Time

	mu      sync.Mutex
	token   string
	expires time.Time
}

// NewServiceAccountTokens returns a token source for sa with the default scopes.
func NewServiceAccountTokens(sa *ServiceAccount, hc *http.Client) *ServiceAccountTokens {
	return &ServiceAccountTokens{SA: sa, Scopes: Scopes, HTTP: hc}
}

func (t *ServiceAccountTokens) now() time.Time {
	if t.Now != nil {
		return t.Now()
	}
	return time.Now()
}

// tokenRefreshMargin is how long before expiry a cached token is replaced.
const tokenRefreshMargin = 2 * time.Minute

// Token returns a cached access token or fetches a new one.
func (t *ServiceAccountTokens) Token(ctx context.Context) (string, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	now := t.now()
	if t.token != "" && now.Before(t.expires.Add(-tokenRefreshMargin)) {
		return t.token, nil
	}
	assertion, err := t.assertion(now)
	if err != nil {
		return "", err
	}
	form := url.Values{"grant_type": {"urn:ietf:params:oauth:grant-type:jwt-bearer"}, "assertion": {assertion}}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, t.SA.TokenURI, strings.NewReader(form.Encode()))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	hc := t.HTTP
	if hc == nil {
		hc = http.DefaultClient
	}
	res, err := hc.Do(req)
	if err != nil {
		return "", fmt.Errorf("token request: %w", err)
	}
	defer res.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(res.Body, 64<<10))
	if res.StatusCode != http.StatusOK {
		return "", fmt.Errorf("token request: HTTP %d: %s", res.StatusCode, oneLine(body))
	}
	var out struct {
		AccessToken string `json:"access_token"`
		ExpiresIn   int64  `json:"expires_in"`
	}
	if err := json.Unmarshal(body, &out); err != nil || out.AccessToken == "" {
		return "", errors.New("token request: response has no access_token")
	}
	if out.ExpiresIn <= 0 {
		out.ExpiresIn = 3600
	}
	t.token = out.AccessToken
	t.expires = now.Add(time.Duration(out.ExpiresIn) * time.Second)
	return t.token, nil
}

func (t *ServiceAccountTokens) assertion(now time.Time) (string, error) {
	header := map[string]string{"alg": "RS256", "typ": "JWT"}
	if t.SA.PrivateKeyID != "" {
		header["kid"] = t.SA.PrivateKeyID
	}
	claims := map[string]any{
		"iss":   t.SA.ClientEmail,
		"scope": strings.Join(t.Scopes, " "),
		"aud":   t.SA.TokenURI,
		"iat":   now.Unix(),
		"exp":   now.Add(time.Hour).Unix(),
	}
	return SignRS256(t.SA.key, header, claims)
}

// SignRS256 builds a compact RS256 JWT.
func SignRS256(key *rsa.PrivateKey, header map[string]string, claims any) (string, error) {
	h, err := json.Marshal(header)
	if err != nil {
		return "", err
	}
	c, err := json.Marshal(claims)
	if err != nil {
		return "", err
	}
	signing := b64(h) + "." + b64(c)
	sum := sha256.Sum256([]byte(signing))
	sig, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, sum[:])
	if err != nil {
		return "", err
	}
	return signing + "." + b64(sig), nil
}

func b64(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }

// ---- Pub/Sub OIDC verification ----

// ErrInvalidToken is returned for an ID token that fails verification.
var ErrInvalidToken = errors.New("invalid OIDC token")

// Accepted issuers of Google ID tokens.
var googleIssuers = map[string]bool{"https://accounts.google.com": true, "accounts.google.com": true}

// clockSkew tolerates small clock differences on exp, nbf and iat.
const clockSkew = 2 * time.Minute

// jwksRefetchInterval rate-limits key refreshes triggered by unknown key ids.
const jwksRefetchInterval = 30 * time.Second

// defaultJWKSMaxAge applies when the JWKS response has no usable max-age.
const defaultJWKSMaxAge = time.Hour

// JWKS refresh failure backoff: 5s, 10s, 20s, 40s, then 60s between attempts.
const (
	jwksBackoffMin = 5 * time.Second
	jwksBackoffMax = 60 * time.Second
)

// DefaultJWKSMaxStale is how long past its Cache-Control expiry a cached key
// set may still verify tokens while Google's JWKS endpoint is unreachable.
// After that the verifier fails closed.
const DefaultJWKSMaxStale = 24 * time.Hour

// Claims are the verified claims of a Pub/Sub push ID token.
type Claims struct {
	Issuer  string
	Subject string
	Email   string
}

// OIDCVerifier verifies Google-signed OIDC ID tokens sent by Pub/Sub push.
type OIDCVerifier struct {
	JWKSURL  string
	Audience string
	Email    string
	HTTP     *http.Client
	Now      func() time.Time
	// MaxStale bounds the use of an expired key set when refreshes fail
	// (default DefaultJWKSMaxStale).
	MaxStale time.Duration

	// mu guards the cache below; it is never held during network I/O.
	mu        sync.RWMutex
	keys      map[string]*rsa.PublicKey
	expires   time.Time
	lastFetch time.Time
	fetches   int
	failures  int
	nextTry   time.Time // no refresh before this after a failure (backoff)

	// refresh serialises JWKS downloads, so concurrent requests share one.
	refresh sync.Mutex
}

// NewOIDCVerifier returns a verifier for the expected audience and email.
func NewOIDCVerifier(audience, email string, hc *http.Client) *OIDCVerifier {
	return &OIDCVerifier{JWKSURL: DefaultJWKSURL, Audience: audience, Email: email, HTTP: hc}
}

func (v *OIDCVerifier) now() time.Time {
	if v.Now != nil {
		return v.Now()
	}
	return time.Now()
}

// Verify checks the signature and the claims of token.
func (v *OIDCVerifier) Verify(ctx context.Context, token string) (Claims, error) {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return Claims{}, fmt.Errorf("%w: malformed", ErrInvalidToken)
	}
	hb, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return Claims{}, fmt.Errorf("%w: malformed header", ErrInvalidToken)
	}
	var header struct {
		Alg string `json:"alg"`
		Kid string `json:"kid"`
	}
	if err := json.Unmarshal(hb, &header); err != nil {
		return Claims{}, fmt.Errorf("%w: malformed header", ErrInvalidToken)
	}
	if header.Alg != "RS256" {
		return Claims{}, fmt.Errorf("%w: unsupported alg %q", ErrInvalidToken, header.Alg)
	}
	key, err := v.key(ctx, header.Kid)
	if err != nil {
		return Claims{}, err
	}
	sig, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil {
		return Claims{}, fmt.Errorf("%w: malformed signature", ErrInvalidToken)
	}
	sum := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	if err := rsa.VerifyPKCS1v15(key, crypto.SHA256, sum[:], sig); err != nil {
		return Claims{}, fmt.Errorf("%w: bad signature", ErrInvalidToken)
	}
	cb, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return Claims{}, fmt.Errorf("%w: malformed claims", ErrInvalidToken)
	}
	var raw struct {
		Iss           string          `json:"iss"`
		Sub           string          `json:"sub"`
		Aud           json.RawMessage `json:"aud"`
		Exp           *flexInt        `json:"exp"`
		Nbf           *flexInt        `json:"nbf"`
		Iat           *flexInt        `json:"iat"`
		Email         string          `json:"email"`
		EmailVerified json.RawMessage `json:"email_verified"`
	}
	if err := json.Unmarshal(cb, &raw); err != nil {
		return Claims{}, fmt.Errorf("%w: malformed claims", ErrInvalidToken)
	}
	now := v.now()
	if !googleIssuers[raw.Iss] {
		return Claims{}, fmt.Errorf("%w: unexpected issuer", ErrInvalidToken)
	}
	if raw.Exp == nil || !now.Before(time.Unix(int64(*raw.Exp), 0).Add(clockSkew)) {
		return Claims{}, fmt.Errorf("%w: expired", ErrInvalidToken)
	}
	if raw.Nbf != nil && now.Add(clockSkew).Before(time.Unix(int64(*raw.Nbf), 0)) {
		return Claims{}, fmt.Errorf("%w: not yet valid", ErrInvalidToken)
	}
	if raw.Iat != nil && now.Add(clockSkew).Before(time.Unix(int64(*raw.Iat), 0)) {
		return Claims{}, fmt.Errorf("%w: issued in the future", ErrInvalidToken)
	}
	if v.Audience == "" || !audienceMatches(raw.Aud, v.Audience) {
		return Claims{}, fmt.Errorf("%w: unexpected audience", ErrInvalidToken)
	}
	verified := string(raw.EmailVerified) == "true" || string(raw.EmailVerified) == `"true"`
	if !verified {
		return Claims{}, fmt.Errorf("%w: email not verified", ErrInvalidToken)
	}
	if v.Email == "" || !strings.EqualFold(raw.Email, v.Email) {
		return Claims{}, fmt.Errorf("%w: unexpected email", ErrInvalidToken)
	}
	return Claims{Issuer: raw.Iss, Subject: raw.Sub, Email: raw.Email}, nil
}

func audienceMatches(raw json.RawMessage, want string) bool {
	var one string
	if json.Unmarshal(raw, &one) == nil {
		return one == want
	}
	var many []string
	if json.Unmarshal(raw, &many) == nil {
		for _, a := range many {
			if a == want {
				return true
			}
		}
	}
	return false
}

// jwksState is a snapshot of the cache.
type jwksState struct {
	key       *rsa.PublicKey
	known     bool
	fresh     bool
	usable    bool // known and within MaxStale of expiry
	lastFetch time.Time
	nextTry   time.Time
}

func (v *OIDCVerifier) maxStale() time.Duration {
	if v.MaxStale > 0 {
		return v.MaxStale
	}
	return DefaultJWKSMaxStale
}

func (v *OIDCVerifier) snapshot(kid string, now time.Time) jwksState {
	v.mu.RLock()
	defer v.mu.RUnlock()
	k, known := v.keys[kid]
	return jwksState{key: k, known: known, fresh: v.keys != nil && now.Before(v.expires),
		usable: known && now.Before(v.expires.Add(v.maxStale())), lastFetch: v.lastFetch, nextTry: v.nextTry}
}

// wantsFetch reports whether st calls for a JWKS download: the set expired,
// or kid is unknown and the last download is older than jwksRefetchInterval.
// After a failure no download happens before the backoff ends.
func wantsFetch(st jwksState, now time.Time) bool {
	if now.Before(st.nextTry) {
		return false
	}
	return !st.fresh || (!st.known && (st.lastFetch.IsZero() || now.Sub(st.lastFetch) >= jwksRefetchInterval))
}

// key returns the public key for kid, refreshing the JWKS when the cache has
// expired or the kid is unknown (at most once per jwksRefetchInterval).
//
// The cache lock is never held during the download. Concurrent callers share
// one in-flight refresh; a caller whose key is already cached does not wait
// for it. A failed refresh backs off exponentially. An expired key keeps
// working while refreshes fail, but only for MaxStale past its expiry.
func (v *OIDCVerifier) key(ctx context.Context, kid string) (*rsa.PublicKey, error) {
	now := v.now()
	st := v.snapshot(kid, now)
	if st.known && st.fresh {
		return st.key, nil
	}
	if wantsFetch(st, now) {
		if st.usable {
			// A cached (stale) key exists: refresh if nobody else is, never wait.
			if v.refresh.TryLock() {
				v.refreshLocked(ctx, kid, st)
				v.refresh.Unlock()
			}
		} else {
			v.refresh.Lock()
			v.refreshLocked(ctx, kid, st)
			v.refresh.Unlock()
		}
		st = v.snapshot(kid, v.now())
	}
	switch {
	case st.known && st.fresh, st.usable:
		return st.key, nil
	case st.known:
		return nil, fmt.Errorf("%w: signing keys are stale and cannot be refreshed", ErrInvalidToken)
	}
	return nil, fmt.Errorf("%w: unknown signing key", ErrInvalidToken)
}

// refreshLocked downloads the JWKS unless another caller refreshed it while
// this one waited for the refresh lock. The caller holds v.refresh.
func (v *OIDCVerifier) refreshLocked(ctx context.Context, kid string, before jwksState) {
	now := v.now()
	cur := v.snapshot(kid, now)
	if !cur.lastFetch.Equal(before.lastFetch) || !wantsFetch(cur, now) {
		return // refreshed (or backed off) by someone else in the meantime
	}
	v.mu.Lock()
	v.lastFetch = now
	v.fetches++
	v.mu.Unlock()

	keys, age, err := v.fetch(ctx)
	done := v.now()

	v.mu.Lock()
	defer v.mu.Unlock()
	if err != nil {
		v.failures++
		backoff := jwksBackoffMin << min(v.failures-1, 4)
		if backoff > jwksBackoffMax {
			backoff = jwksBackoffMax
		}
		v.nextTry = done.Add(backoff)
		return
	}
	v.failures, v.nextTry = 0, time.Time{}
	v.keys = keys
	v.expires = done.Add(age)
}

// Fetches reports how many times the JWKS was downloaded (for tests).
func (v *OIDCVerifier) Fetches() int {
	v.mu.RLock()
	defer v.mu.RUnlock()
	return v.fetches
}

// fetch downloads and parses the JWKS. It touches no verifier state. The
// download is detached from the caller's cancellation because other requests
// may be waiting for the same refresh.
func (v *OIDCVerifier) fetch(ctx context.Context) (map[string]*rsa.PublicKey, time.Duration, error) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, v.JWKSURL, nil)
	if err != nil {
		return nil, 0, err
	}
	hc := v.HTTP
	if hc == nil {
		hc = http.DefaultClient
	}
	res, err := hc.Do(req)
	if err != nil {
		return nil, 0, fmt.Errorf("fetch JWKS: %w", err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, 0, fmt.Errorf("fetch JWKS: HTTP %d", res.StatusCode)
	}
	var set struct {
		Keys []struct {
			Kty string `json:"kty"`
			Kid string `json:"kid"`
			N   string `json:"n"`
			E   string `json:"e"`
		} `json:"keys"`
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&set); err != nil {
		return nil, 0, fmt.Errorf("fetch JWKS: %w", err)
	}
	keys := map[string]*rsa.PublicKey{}
	for _, k := range set.Keys {
		if k.Kty != "RSA" {
			continue
		}
		nb, err1 := base64.RawURLEncoding.DecodeString(k.N)
		eb, err2 := base64.RawURLEncoding.DecodeString(k.E)
		if err1 != nil || err2 != nil || len(eb) == 0 || len(eb) > 4 {
			continue
		}
		e := 0
		for _, b := range eb {
			e = e<<8 | int(b)
		}
		keys[k.Kid] = &rsa.PublicKey{N: new(big.Int).SetBytes(nb), E: e}
	}
	if len(keys) == 0 {
		return nil, 0, errors.New("fetch JWKS: no RSA keys")
	}
	return keys, maxAge(res.Header.Get("Cache-Control")), nil
}

func maxAge(cc string) time.Duration {
	for _, part := range strings.Split(cc, ",") {
		part = strings.TrimSpace(part)
		if v, ok := strings.CutPrefix(part, "max-age="); ok {
			if n, err := strconv.Atoi(v); err == nil && n > 0 {
				return time.Duration(n) * time.Second
			}
		}
	}
	return defaultJWKSMaxAge
}

// flexInt decodes a JSON number or a numeric string (Google encodes int64 as strings).
type flexInt int64

func (f *flexInt) UnmarshalJSON(b []byte) error {
	s := strings.Trim(string(b), `"`)
	if s == "" || s == "null" {
		*f = 0
		return nil
	}
	if n, err := strconv.ParseInt(s, 10, 64); err == nil {
		*f = flexInt(n)
		return nil
	}
	fl, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return err
	}
	*f = flexInt(int64(fl))
	return nil
}

func oneLine(b []byte) string {
	s := strings.Join(strings.Fields(string(b)), " ")
	if len(s) > 300 {
		s = s[:300] + "..."
	}
	return s
}
