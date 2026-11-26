package playconsole

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"math/big"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf16"

	"github.com/chrisgreg/boop/server/internal/config"
	"github.com/chrisgreg/boop/server/internal/database"
	"github.com/chrisgreg/boop/server/internal/events"
	"github.com/chrisgreg/boop/server/internal/projects"
)

// testKey is shared by tests: RSA key generation is slow under -race.
var (
	testKeyOnce sync.Once
	testKeyVal  *rsa.PrivateKey
)

func testKey(t *testing.T) *rsa.PrivateKey {
	t.Helper()
	testKeyOnce.Do(func() {
		k, err := rsa.GenerateKey(rand.Reader, 2048)
		if err != nil {
			panic(err)
		}
		testKeyVal = k
	})
	return testKeyVal
}

func pkcs8PEM(t *testing.T, k *rsa.PrivateKey) string {
	t.Helper()
	der, err := x509.MarshalPKCS8PrivateKey(k)
	if err != nil {
		t.Fatal(err)
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}))
}

func saJSON(t *testing.T, tokenURI string) string {
	t.Helper()
	b, _ := json.Marshal(map[string]string{
		"type": "service_account", "client_email": "boop@proj.iam.gserviceaccount.com", "private_key_id": "kid-sa",
		"private_key": pkcs8PEM(t, testKey(t)), "token_uri": tokenURI,
	})
	return string(b)
}

// fakeGoogle serves the Google endpoints Boop calls.
type fakeGoogle struct {
	t   *testing.T
	srv *httptest.Server

	mu            sync.Mutex
	tokenCalls    int
	reviewPages   [][]map[string]any // each page's reviews
	reviewsStatus int
	tracks        []map[string]any
	tracksStatus  int
	editCreates   int
	editDeletes   []string
	subscription  map[string]any
	subStatus     int
	product       map[string]any
	objects       map[string][]byte // "bucket/object" -> bytes
	jwks          []byte
	jwksMaxAge    int
	jwksCalls     int
	jwksStatus    int           // non-zero: /certs fails with this status
	jwksGate      chan struct{} // non-nil: /certs waits until it is closed
	gatePath      string        // requests whose path contains it wait for gate
	gate          chan struct{}
	gateHits      int
	editDelStatus int // non-zero: deleting an edit fails with this status
	authHeaders   []string
}

func newFakeGoogle(t *testing.T) *fakeGoogle {
	f := &fakeGoogle{t: t, objects: map[string][]byte{}}
	f.srv = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeGoogle) set(fn func(f *fakeGoogle)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	fn(f)
}

func (f *fakeGoogle) get(fn func(f *fakeGoogle)) { f.set(fn) }

func writeJSONT(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func (f *fakeGoogle) serve(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	var gate chan struct{}
	switch {
	case r.URL.Path == "/certs":
		gate = f.jwksGate
	case f.gatePath != "" && strings.Contains(r.URL.Path, f.gatePath):
		gate = f.gate
		f.gateHits++
	}
	f.mu.Unlock()
	if gate != nil {
		<-gate
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	p := r.URL.EscapedPath()
	if r.URL.Path != "/token" && r.URL.Path != "/certs" {
		f.authHeaders = append(f.authHeaders, r.Header.Get("Authorization"))
	}
	const app = "/androidpublisher/v3/applications/"
	switch {
	case r.URL.Path == "/token":
		f.tokenCalls++
		_ = r.ParseForm()
		if r.PostForm.Get("grant_type") != "urn:ietf:params:oauth:grant-type:jwt-bearer" || strings.Count(r.PostForm.Get("assertion"), ".") != 2 {
			writeJSONT(w, 400, map[string]string{"error": "invalid_grant"})
			return
		}
		writeJSONT(w, 200, map[string]any{"access_token": fmt.Sprintf("ya29.tok-%d", f.tokenCalls), "expires_in": 3600, "token_type": "Bearer"})
	case r.URL.Path == "/certs":
		f.jwksCalls++
		if f.jwksStatus != 0 {
			writeJSONT(w, f.jwksStatus, map[string]string{"error": "down"})
			return
		}
		if f.jwksMaxAge > 0 {
			w.Header().Set("Cache-Control", fmt.Sprintf("public, max-age=%d, must-revalidate", f.jwksMaxAge))
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(f.jwks)
	case strings.HasPrefix(p, app) && strings.HasSuffix(p, "/reviews"):
		if f.reviewsStatus != 0 {
			writeJSONT(w, f.reviewsStatus, map[string]string{"error": "boom"})
			return
		}
		page := 0
		if tok := r.URL.Query().Get("token"); tok != "" {
			fmt.Sscanf(tok, "page-%d", &page)
		}
		out := map[string]any{"reviews": []map[string]any{}}
		if page < len(f.reviewPages) {
			out["reviews"] = f.reviewPages[page]
		}
		if page+1 < len(f.reviewPages) {
			out["tokenPagination"] = map[string]string{"nextPageToken": fmt.Sprintf("page-%d", page+1)}
		}
		writeJSONT(w, 200, out)
	case strings.HasPrefix(p, app) && strings.HasSuffix(p, "/edits") && r.Method == http.MethodPost:
		f.editCreates++
		writeJSONT(w, 200, map[string]any{"id": fmt.Sprintf("edit-%d", f.editCreates), "expiryTimeSeconds": "9999999999"})
	case strings.HasPrefix(p, app) && strings.Contains(p, "/edits/") && strings.HasSuffix(p, "/tracks"):
		if f.tracksStatus != 0 {
			writeJSONT(w, f.tracksStatus, map[string]string{"error": "boom"})
			return
		}
		writeJSONT(w, 200, map[string]any{"kind": "androidpublisher#tracksListResponse", "tracks": f.tracks})
	case strings.HasPrefix(p, app) && strings.Contains(p, "/edits/") && r.Method == http.MethodDelete:
		f.editDeletes = append(f.editDeletes, p[strings.LastIndex(p, "/")+1:])
		if f.editDelStatus != 0 {
			writeJSONT(w, f.editDelStatus, map[string]string{"error": "boom"})
			return
		}
		w.WriteHeader(204)
	case strings.HasPrefix(p, app) && strings.Contains(p, "/purchases/subscriptionsv2/tokens/"):
		if f.subStatus != 0 {
			writeJSONT(w, f.subStatus, map[string]string{"error": "boom"})
			return
		}
		writeJSONT(w, 200, f.subscription)
	case strings.HasPrefix(p, app) && strings.Contains(p, "/purchases/products/"):
		writeJSONT(w, 200, f.product)
	case strings.HasPrefix(p, "/storage/v1/b/"):
		rest := strings.TrimPrefix(r.URL.Path, "/storage/v1/b/")
		bucket, obj, _ := strings.Cut(rest, "/o/")
		if r.URL.Query().Get("alt") != "media" {
			writeJSONT(w, 400, map[string]string{"error": "alt=media expected"})
			return
		}
		b, ok := f.objects[bucket+"/"+obj]
		if !ok {
			writeJSONT(w, 404, map[string]string{"error": "not found"})
			return
		}
		_, _ = w.Write(b)
	default:
		writeJSONT(w, 404, map[string]string{"error": "no route " + r.Method + " " + p})
	}
}

// recorder is an Emitter that dedupes by external_id like the real pipeline.
type recorder struct {
	mu   sync.Mutex
	seen map[string]bool
	got  []events.Input
	err  error
}

func (r *recorder) emit(_ context.Context, _ string, in events.Input) (bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.err != nil {
		return false, r.err
	}
	if r.seen == nil {
		r.seen = map[string]bool{}
	}
	if r.seen[in.ExternalID] {
		return true, nil
	}
	r.seen[in.ExternalID] = true
	r.got = append(r.got, in)
	return false, nil
}

func (r *recorder) take() []events.Input {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := r.got
	r.got = nil
	return out
}

type clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clock) Now() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.t }
func (c *clock) Add(d time.Duration) {
	c.mu.Lock()
	c.t = c.t.Add(d)
	c.mu.Unlock()
}

type harness struct {
	svc   *Service
	fake  *fakeGoogle
	clk   *clock
	rec   *recorder
	app   App
	cfg   config.PlayConsole
	projs *projects.Store
}

// newHarness builds a service with a real service account flow against the fake.
func newHarness(t *testing.T, mutate func(*config.PlayConsole)) *harness {
	t.Helper()
	db, err := database.Open(filepath.Join(t.TempDir(), "boop.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	fake := newFakeGoogle(t)
	cfg := config.PlayConsole{ServiceAccountJSON: saJSON(t, fake.srv.URL+"/token"), GCSBucket: "pubsite_prod_rev_123"}
	if mutate != nil {
		mutate(&cfg)
	}
	clk := &clock{t: time.Date(2026, 11, 26, 9, 0, 0, 0, time.UTC)}
	svc := New(Options{Config: cfg, DB: db, HTTP: fake.srv.Client(), PublisherBaseURL: fake.srv.URL + "/androidpublisher/v3",
		StorageBaseURL: fake.srv.URL + "/storage/v1", JWKSURL: fake.srv.URL + "/certs", Now: clk.Now})
	ps := projects.New(db)
	name := "Uini"
	p, _, err := ps.Create(context.Background(), projects.Input{Name: &name})
	if err != nil {
		t.Fatal(err)
	}
	pid, pkg := p.ID, "com.example.uini"
	app, err := svc.Store.Create(context.Background(), Input{ProjectID: &pid, PackageName: &pkg})
	if err != nil {
		t.Fatal(err)
	}
	return &harness{svc: svc, fake: fake, clk: clk, rec: &recorder{}, app: app, cfg: cfg, projs: ps}
}

func (h *harness) poll(t *testing.T) PollResult {
	t.Helper()
	res, err := h.svc.PollApp(context.Background(), h.app.ID, h.rec.emit)
	if err != nil {
		t.Fatal(err)
	}
	return res
}

// only enables exactly one collector on the harness app.
func (h *harness) only(t *testing.T, reviews, tracks, reports bool) {
	t.Helper()
	if _, err := h.svc.Store.Update(context.Background(), h.app.ID, Input{ReviewsEnabled: &reviews, TracksEnabled: &tracks, ReportsEnabled: &reports}); err != nil {
		t.Fatal(err)
	}
}

// waitGate blocks until a request reached the gate (or 2s pass).
func (f *fakeGoogle) waitGate(t *testing.T) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for {
		f.mu.Lock()
		hits := f.gateHits
		f.mu.Unlock()
		if hits > 0 {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("no request reached the gate")
		}
		time.Sleep(2 * time.Millisecond)
	}
}

func review(id string, rating int, modified int64, text string) map[string]any {
	return map[string]any{
		"reviewId": id, "authorName": "Ada",
		"comments": []any{map[string]any{"userComment": map[string]any{
			"text": text, "lastModified": map[string]any{"seconds": fmt.Sprint(modified), "nanos": 0}, "starRating": rating,
			"reviewerLanguage": "en", "device": "oriole", "androidOsVersion": 34, "appVersionCode": 142, "appVersionName": "1.4.0",
			"deviceMetadata": map[string]any{"productName": "Pixel 6", "manufacturer": "Google"},
		}}},
	}
}

// utf16LE encodes s as UTF-16LE with a byte-order mark, like Play exports.
func utf16LE(s string) []byte {
	u := utf16.Encode([]rune(s))
	b := []byte{0xFF, 0xFE}
	for _, c := range u {
		b = append(b, byte(c), byte(c>>8))
	}
	return b
}

func zipOf(t *testing.T, name, content string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, err := zw.Create(name)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = w.Write([]byte(content))
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// jwksFor serves pub under kid.
func jwksFor(kid string, pub *rsa.PublicKey) []byte {
	b, _ := json.Marshal(map[string]any{"keys": []any{map[string]any{
		"kty": "RSA", "alg": "RS256", "use": "sig", "kid": kid,
		"n": b64(pub.N.Bytes()), "e": b64(big.NewInt(int64(pub.E)).Bytes()),
	}}})
	return b
}
