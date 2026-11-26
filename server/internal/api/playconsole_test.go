package api

import (
	"bytes"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"io"
	"math/big"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/chrisgreg/boop/server/internal/auth"
	"github.com/chrisgreg/boop/server/internal/config"
	"github.com/chrisgreg/boop/server/internal/playconsole"
)

var (
	playKeyOnce sync.Once
	playKey     *rsa.PrivateKey
)

func testRSAKey(t *testing.T) *rsa.PrivateKey {
	t.Helper()
	playKeyOnce.Do(func() {
		k, err := rsa.GenerateKey(rand.Reader, 2048)
		if err != nil {
			panic(err)
		}
		playKey = k
	})
	return playKey
}

// fakePlayGoogle serves the token, JWKS and purchase endpoints.
type fakePlayGoogle struct {
	srv       *httptest.Server
	mu        sync.Mutex
	subStatus int
}

func newFakePlayGoogle(t *testing.T, key *rsa.PrivateKey) *fakePlayGoogle {
	f := &fakePlayGoogle{}
	jwks, _ := json.Marshal(map[string]any{"keys": []any{map[string]any{"kty": "RSA", "kid": "k1", "alg": "RS256",
		"n": base64.RawURLEncoding.EncodeToString(key.PublicKey.N.Bytes()), "e": base64.RawURLEncoding.EncodeToString(big.NewInt(int64(key.PublicKey.E)).Bytes())}}})
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/token":
			_, _ = w.Write([]byte(`{"access_token":"ya29.x","expires_in":3600}`))
		case r.URL.Path == "/certs":
			_, _ = w.Write(jwks)
		case strings.Contains(r.URL.Path, "/purchases/subscriptionsv2/tokens/"):
			if f.subStatus != 0 {
				w.WriteHeader(f.subStatus)
				_, _ = w.Write([]byte(`{"error":"boom"}`))
				return
			}
			_, _ = w.Write([]byte(`{"regionCode":"DE","latestOrderId":"GPA.42","lineItems":[{"productId":"pro_yearly","autoRenewingPlan":{"recurringPrice":{"currencyCode":"EUR","units":"39","nanos":990000000}},"offerDetails":{"basePlanId":"yearly"}}]}`))
		default:
			w.WriteHeader(404)
			_, _ = w.Write([]byte(`{"error":"not found"}`))
		}
	}))
	t.Cleanup(f.srv.Close)
	return f
}

const (
	playAud    = "https://boop.example.com/api/v1/integrations/play/rtdn"
	playEmail  = "pubsub@proj.iam.gserviceaccount.com"
	playSecret = "play-shared-secret-123456"
)

// usePlay replaces the server's Play integration.
func (e *env) usePlay(cfg config.PlayConsole, f *fakePlayGoogle) {
	o := playconsole.Options{Config: cfg, DB: e.server.DB, Log: e.server.Log}
	if f != nil {
		o.HTTP = f.srv.Client()
		o.PublisherBaseURL = f.srv.URL + "/androidpublisher/v3"
		o.StorageBaseURL = f.srv.URL + "/storage/v1"
		o.JWKSURL = f.srv.URL + "/certs"
	}
	e.server.Play = playconsole.New(o)
}

func (e *env) rawPost(path string, headers map[string]string, body []byte) resp {
	e.t.Helper()
	req, _ := http.NewRequest("POST", e.srv.URL+path, bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(res.Body)
	out := resp{status: res.StatusCode, raw: raw}
	_ = json.Unmarshal(raw, &out.body)
	return out
}

func rtdnBody(messageID string, dn map[string]any) []byte {
	data, _ := json.Marshal(dn)
	b, _ := json.Marshal(map[string]any{"message": map[string]any{"data": base64.StdEncoding.EncodeToString(data), "messageId": messageID,
		"publishTime": "2026-11-26T09:00:00Z"}, "subscription": "projects/p/subscriptions/s"})
	return b
}

func (e *env) createPlayApp(projectID, pkg string) string {
	e.t.Helper()
	r := e.do("POST", "/api/v1/integrations/play/apps", "", map[string]any{"project_id": projectID, "package_name": pkg, "app_name": "Uini"})
	if r.status != 201 {
		e.t.Fatalf("create play app: %d %s", r.status, r.raw)
	}
	return r.body["id"].(string)
}

func (e *env) eventCount(project string) int {
	e.t.Helper()
	r := e.do("GET", "/api/v1/events?project="+project, "", nil)
	return len(r.body["events"].([]any))
}

func TestPlayRTDNFailsClosedWhenUnconfigured(t *testing.T) {
	e := newEnv(t)
	pid, _ := e.createProject("Uini")
	e.createPlayApp(pid, "com.example.uini")
	body := rtdnBody("m1", map[string]any{"packageName": "com.example.uini", "testNotification": map[string]any{"version": "1.0"}})
	for _, h := range []map[string]string{nil, {"X-Boop-Play-Token": "anything-at-all-123"}, {"Authorization": "Bearer a.b.c"}} {
		if r := e.rawPost("/api/v1/integrations/play/rtdn", h, body); r.status != 503 || r.body["error"] != "rtdn_not_configured" {
			t.Errorf("unconfigured %v: %d %s", h, r.status, r.raw)
		}
	}
	if n := e.eventCount(pid); n != 0 {
		t.Errorf("events stored: %d", n)
	}
	r := e.do("GET", "/api/v1/integrations/play/status", "", nil)
	if r.status != 200 || r.body["rtdn_auth_mode"] != "unconfigured" || r.body["service_account_configured"] != false || r.body["apps_count"] != float64(1) ||
		!strings.HasSuffix(r.body["webhook_url"].(string), "/api/v1/integrations/play/rtdn") {
		t.Errorf("status: %d %s", r.status, r.raw)
	}
	// Polling needs the service account.
	apps := e.do("GET", "/api/v1/integrations/play/apps", "", nil).body["apps"].([]any)
	id := apps[0].(map[string]any)["id"].(string)
	if r := e.do("POST", "/api/v1/integrations/play/apps/"+id+"/poll", "", nil); r.status != 503 || r.body["error"] != "play_not_configured" {
		t.Errorf("poll: %d %s", r.status, r.raw)
	}
}

func TestPlayRTDNTokenIngestion(t *testing.T) {
	e := newEnv(t)
	e.startDispatcher()
	e.phone()
	e.usePlay(config.PlayConsole{RTDNToken: playSecret}, nil)
	pid, _ := e.createProject("Uini")
	appID := e.createPlayApp(pid, "com.example.uini")
	path := "/api/v1/integrations/play/rtdn"
	body := rtdnBody("msg-1", map[string]any{"packageName": "com.example.uini", "eventTimeMillis": "1795000000000",
		"subscriptionNotification": map[string]any{"notificationType": 2, "purchaseToken": "ptok", "subscriptionId": "pro_monthly"}})

	if r := e.rawPost(path, nil, body); r.status != 401 {
		t.Errorf("no token: %d", r.status)
	}
	if r := e.rawPost(path, map[string]string{"X-Boop-Play-Token": "wrong-secret-000000000"}, body); r.status != 401 {
		t.Errorf("wrong token: %d", r.status)
	}
	// The secret is accepted in the header only, never as ?token= (proxy logs).
	if r := e.rawPost(path+"?token="+playSecret, nil, body); r.status != 401 {
		t.Errorf("query token must be refused: %d", r.status)
	}
	if r := e.rawPost(path, map[string]string{"X-Boop-Play-Token": playSecret}, body); r.status != 200 || r.body["status"] != "accepted" {
		t.Fatalf("accepted: %d %s", r.status, r.raw)
	}
	// Pub/Sub redelivers the same message: deduplicated.
	if r := e.rawPost(path, map[string]string{"X-Boop-Play-Token": playSecret}, body); r.status != 200 || r.body["status"] != "duplicate" {
		t.Errorf("redelivery: %d %s", r.status, r.raw)
	}
	r := e.do("GET", "/api/v1/events?project="+pid, "", nil)
	evs := r.body["events"].([]any)
	if len(evs) != 1 {
		t.Fatalf("events = %d", len(evs))
	}
	ev := evs[0].(map[string]any)
	tags := ev["tags"].(map[string]any)
	if ext := ev["external_id"].(string); !strings.HasPrefix(ext, "play:rtdn:") || len(ext) != len("play:rtdn:")+64 || ev["level"] != "success" || ev["type"] != "play.subscription.renewed" || ev["source"] != "google-play" ||
		tags["store"] != "google-play" || tags["category"] != "subscription" || tags["sku"] != "pro_monthly" || tags["package"] != "com.example.uini" {
		t.Errorf("event = %v", ev)
	}
	// It went through the normal push pipeline.
	if p := e.pushes(1); len(p) != 1 || !strings.Contains(p[0].n.Title, "Subscription renewed") {
		t.Errorf("pushes = %+v", p)
	}

	hdr := map[string]string{"X-Boop-Play-Token": playSecret}
	// Unknown package and RTDN-disabled apps are acknowledged and skipped.
	if r := e.rawPost(path, hdr, rtdnBody("m2", map[string]any{"packageName": "com.unknown.app", "testNotification": map[string]any{}})); r.status != 200 || r.body["status"] != "skipped" {
		t.Errorf("unknown package: %d %s", r.status, r.raw)
	}
	if r := e.do("PATCH", "/api/v1/integrations/play/apps/"+appID, "", map[string]any{"rtdn_enabled": false}); r.status != 200 || r.body["rtdn_enabled"] != false {
		t.Fatalf("patch: %d %s", r.status, r.raw)
	}
	if r := e.rawPost(path, hdr, rtdnBody("m3", map[string]any{"packageName": "com.example.uini", "testNotification": map[string]any{}})); r.body["status"] != "skipped" {
		t.Errorf("disabled rtdn: %d %s", r.status, r.raw)
	}
	if n := e.eventCount(pid); n != 1 {
		t.Errorf("events after skips = %d", n)
	}
	// Bad bodies.
	if r := e.rawPost(path, hdr, []byte(`{"message":{}}`)); r.status != 400 {
		t.Errorf("empty data: %d", r.status)
	}
	big := bytes.Repeat([]byte("a"), playconsole.MaxRTDNBody+10)
	if r := e.rawPost(path, hdr, big); r.status != 413 {
		t.Errorf("oversized: %d", r.status)
	}
}

func TestPlayRTDNOIDCWithEnrichment(t *testing.T) {
	key := testRSAKey(t)
	f := newFakePlayGoogle(t, key)
	der, _ := x509.MarshalPKCS8PrivateKey(key)
	sa, _ := json.Marshal(map[string]string{"client_email": "boop@proj.iam.gserviceaccount.com", "private_key": string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})),
		"token_uri": f.srv.URL + "/token"})
	e := newEnv(t)
	e.usePlay(config.PlayConsole{ServiceAccountJSON: base64.StdEncoding.EncodeToString(sa), RTDNServiceAccount: playEmail, RTDNAudience: playAud}, f)
	pid, _ := e.createProject("Uini")
	e.createPlayApp(pid, "com.example.uini")

	mint := func(aud string) string {
		now := time.Now().Unix()
		tok, err := playconsole.SignRS256(key, map[string]string{"alg": "RS256", "kid": "k1"}, map[string]any{"iss": "https://accounts.google.com", "aud": aud,
			"email": playEmail, "email_verified": true, "iat": now, "exp": now + 600})
		if err != nil {
			t.Fatal(err)
		}
		return tok
	}
	path := "/api/v1/integrations/play/rtdn"
	sub := func(id string) []byte {
		return rtdnBody(id, map[string]any{"packageName": "com.example.uini",
			"subscriptionNotification": map[string]any{"notificationType": 4, "purchaseToken": "ptok", "subscriptionId": "pro"}})
	}
	if r := e.rawPost(path, map[string]string{"Authorization": "Bearer " + mint("https://evil.example.com")}, sub("x")); r.status != 401 {
		t.Errorf("wrong audience: %d", r.status)
	}
	if r := e.rawPost(path, map[string]string{"Authorization": "Bearer " + mint(playAud)}, sub("s1")); r.status != 200 || r.body["status"] != "accepted" {
		t.Fatalf("oidc: %d %s", r.status, r.raw)
	}
	f.mu.Lock()
	f.subStatus = 500
	f.mu.Unlock()
	if r := e.rawPost(path, map[string]string{"Authorization": "Bearer " + mint(playAud)}, sub("s2")); r.status != 200 {
		t.Fatalf("fallback: %d %s", r.status, r.raw)
	}
	evs := e.do("GET", "/api/v1/events?project="+pid, "", nil).body["events"].([]any)
	if len(evs) != 2 {
		t.Fatalf("events = %d", len(evs))
	}
	byID := map[string]map[string]any{}
	for _, v := range evs {
		m := v.(map[string]any)
		d := m["data"].(map[string]any)
		byID[d["message_id"].(string)] = m
	}
	enriched := byID["s1"]
	if body := enriched["body"].(string); !strings.Contains(body, "EUR 39.99") || !strings.Contains(body, "GPA.42") || enriched["tags"].(map[string]any)["region"] != "DE" ||
		enriched["tags"].(map[string]any)["sku"] != "pro_yearly" {
		t.Errorf("enriched = %v", enriched)
	}
	fallback := byID["s2"]
	if !strings.Contains(fallback["body"].(string), "unavailable") || fallback["tags"].(map[string]any)["sku"] != "pro" {
		t.Errorf("fallback = %v", fallback)
	}
	st := e.do("GET", "/api/v1/integrations/play/status", "", nil)
	if st.body["rtdn_auth_mode"] != "oidc" || st.body["service_account_configured"] != true || st.body["service_account_email"] != "boop@proj.iam.gserviceaccount.com" {
		t.Errorf("status = %s", st.raw)
	}
	if strings.Contains(string(st.raw), "PRIVATE KEY") {
		t.Error("status leaked the key")
	}
}

func TestPlayAppsAuthBoundaries(t *testing.T) {
	e := newEnv(t)
	pid, projKey := e.createProject("Uini")
	_, dev := e.pairDevice("phone")
	e.server.Admin = auth.NewAdmin("admin", "correct horse battery")
	basic := func(method, path string, body any) resp {
		t.Helper()
		var rdr io.Reader
		if body != nil {
			b, _ := json.Marshal(body)
			rdr = bytes.NewReader(b)
		}
		req, _ := http.NewRequest(method, e.srv.URL+path, rdr)
		req.SetBasicAuth("admin", "correct horse battery")
		req.Header.Set("Content-Type", "application/json")
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		raw, _ := io.ReadAll(res.Body)
		out := resp{status: res.StatusCode, raw: raw}
		_ = json.Unmarshal(raw, &out.body)
		return out
	}

	r := basic("POST", "/api/v1/integrations/play/apps", map[string]any{"project_id": pid, "package_name": "com.example.uini", "poll_interval_minutes": 30, "gcs_bucket": "pubsite_prod_rev_1"})
	if r.status != 201 || r.body["poll_interval_minutes"] != float64(30) || r.body["app_name"] != "com.example.uini" {
		t.Fatalf("admin create: %d %s", r.status, r.raw)
	}
	id := r.body["id"].(string)
	for _, bad := range []map[string]any{
		{"project_id": pid, "package_name": "nodots"},
		{"project_id": pid, "package_name": "com.example.b", "poll_interval_minutes": 2},
		{"project_id": pid, "package_name": "com.example.b", "gcs_bucket": "UPPER CASE"},
		{"project_id": "prj_nope", "package_name": "com.example.b"},
	} {
		if r := basic("POST", "/api/v1/integrations/play/apps", bad); r.status != 422 {
			t.Errorf("%v: %d %s", bad, r.status, r.raw)
		}
	}
	if r := basic("POST", "/api/v1/integrations/play/apps", map[string]any{"project_id": pid, "package_name": "com.example.uini"}); r.status != 409 {
		t.Errorf("duplicate: %d", r.status)
	}

	// Readers (device credential) can see status and apps, but not change anything.
	for _, p := range []string{"/api/v1/integrations/play/status", "/api/v1/integrations/play/apps"} {
		if r := e.do("GET", p, dev, nil); r.status != 200 {
			t.Errorf("device GET %s: %d", p, r.status)
		}
		if r := e.do("GET", p, "", nil); r.status != 401 {
			t.Errorf("anonymous GET %s: %d", p, r.status)
		}
		if r := e.do("GET", p, projKey, nil); r.status != 401 {
			t.Errorf("project key GET %s: %d", p, r.status)
		}
	}
	apps := e.do("GET", "/api/v1/integrations/play/apps", dev, nil)
	if strings.Contains(string(apps.raw), "reviews_state_json") || strings.Contains(string(apps.raw), "tracks_snapshot") {
		t.Errorf("internal state leaked: %s", apps.raw)
	}
	writes := []struct{ method, path string }{
		{"POST", "/api/v1/integrations/play/apps"},
		{"PATCH", "/api/v1/integrations/play/apps/" + id},
		{"DELETE", "/api/v1/integrations/play/apps/" + id},
		{"POST", "/api/v1/integrations/play/apps/" + id + "/poll"},
	}
	for _, w := range writes {
		if r := e.do(w.method, w.path, dev, map[string]any{"project_id": pid, "package_name": "com.x.y"}); r.status != 403 {
			t.Errorf("device %s %s: %d", w.method, w.path, r.status)
		}
		if r := e.do(w.method, w.path, "", map[string]any{"project_id": pid, "package_name": "com.x.y"}); r.status != 401 {
			t.Errorf("anonymous %s %s: %d", w.method, w.path, r.status)
		}
	}
	// The webhook ignores admin and device auth: it has its own.
	if r := e.rawPost("/api/v1/integrations/play/rtdn", map[string]string{"Authorization": "Bearer " + dev}, rtdnBody("m", map[string]any{"packageName": "com.example.uini"})); r.status != 503 {
		t.Errorf("device on webhook: %d", r.status)
	}

	if r := basic("PATCH", "/api/v1/integrations/play/apps/"+id, map[string]any{"enabled": false, "app_name": "Uini"}); r.status != 200 || r.body["enabled"] != false || r.body["app_name"] != "Uini" {
		t.Errorf("patch: %d %s", r.status, r.raw)
	}
	if r := basic("PATCH", "/api/v1/integrations/play/apps/pca_missing", map[string]any{"enabled": false}); r.status != 404 {
		t.Errorf("patch missing: %d", r.status)
	}
	if r := basic("DELETE", "/api/v1/integrations/play/apps/"+id, nil); r.status != 204 {
		t.Errorf("delete: %d", r.status)
	}
	if r := basic("DELETE", "/api/v1/integrations/play/apps/"+id, nil); r.status != 404 {
		t.Errorf("delete again: %d", r.status)
	}
}
