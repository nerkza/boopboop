package apns

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"unicode/utf8"

	"github.com/chrisgreg/boop/server/internal/config"
)

func testKey(t *testing.T) (*ecdsa.PrivateKey, []byte) {
	t.Helper()
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	der, _ := x509.MarshalPKCS8PrivateKey(k)
	return k, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})
}

func TestParseKey(t *testing.T) {
	_, pemBytes := testKey(t)
	if _, err := ParseKey(pemBytes); err != nil {
		t.Fatalf("ParseKey: %v", err)
	}
	if _, err := ParseKey([]byte("not a key")); err == nil {
		t.Fatal("expected error for garbage")
	}
}

func TestProviderTokenIsValidES256JWT(t *testing.T) {
	key, _ := testKey(t)
	c := NewWithKey("TEAM123", "KEY456", "com.example.Boop", key, "http://unused")
	tok, err := c.providerToken()
	if err != nil {
		t.Fatal(err)
	}
	parts := strings.Split(tok, ".")
	if len(parts) != 3 {
		t.Fatalf("jwt has %d parts", len(parts))
	}
	hdr, _ := base64.RawURLEncoding.DecodeString(parts[0])
	var h map[string]string
	_ = json.Unmarshal(hdr, &h)
	if h["alg"] != "ES256" || h["kid"] != "KEY456" {
		t.Errorf("header = %v", h)
	}
	cl, _ := base64.RawURLEncoding.DecodeString(parts[1])
	var claims map[string]any
	_ = json.Unmarshal(cl, &claims)
	if claims["iss"] != "TEAM123" || claims["iat"] == nil {
		t.Errorf("claims = %v", claims)
	}
	sig, _ := base64.RawURLEncoding.DecodeString(parts[2])
	if len(sig) != 64 {
		t.Fatalf("signature length %d, want 64 (raw R||S)", len(sig))
	}
	digest := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	r := new(bigInt).SetBytes(sig[:32])
	s := new(bigInt).SetBytes(sig[32:])
	if !ecdsa.Verify(&key.PublicKey, digest[:], r, s) {
		t.Fatal("signature does not verify")
	}
	// Cached on second call.
	tok2, _ := c.providerToken()
	if tok2 != tok {
		t.Error("token should be cached")
	}
}

func TestSendSuccessAndHeaders(t *testing.T) {
	key, _ := testKey(t)
	var gotPath, gotTopic, gotAuth string
	var gotBody map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotTopic = r.Header.Get("apns-topic")
		gotAuth = r.Header.Get("authorization")
		b, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(b, &gotBody)
		w.Header().Set("apns-id", "ABC-123")
		w.WriteHeader(200)
	}))
	defer srv.Close()
	c := NewWithKey("T", "K", "com.example.Boop", key, srv.URL)
	id, err := c.Send(context.Background(), "devtoken", Notification{Title: "Uini · KeyError", Body: "boom", EventID: "evt_1", ProjectID: "prj_1", Prominent: true})
	if err != nil {
		t.Fatal(err)
	}
	if id != "ABC-123" {
		t.Errorf("apns id = %q", id)
	}
	if gotPath != "/3/device/devtoken" || gotTopic != "com.example.Boop" || !strings.HasPrefix(gotAuth, "bearer ") {
		t.Errorf("request: path=%s topic=%s auth=%s", gotPath, gotTopic, gotAuth)
	}
	aps := gotBody["aps"].(map[string]any)
	if aps["alert"].(map[string]any)["title"] != "Uini · KeyError" || aps["interruption-level"] != "time-sensitive" {
		t.Errorf("aps = %v", aps)
	}
	if gotBody["event_id"] != "evt_1" || gotBody["project_id"] != "prj_1" {
		t.Errorf("custom keys = %v", gotBody)
	}
	if lp := c.LastPush(); !lp.OK || lp.EventID != "evt_1" {
		t.Errorf("last push = %+v", lp)
	}
}

func TestSendRetriesOn5xxAndReportsUnregistered(t *testing.T) {
	key, _ := testKey(t)
	var calls int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if atomic.AddInt32(&calls, 1) == 1 {
			w.WriteHeader(503)
			_, _ = w.Write([]byte(`{"reason":"ServiceUnavailable"}`))
			return
		}
		w.WriteHeader(410)
		_, _ = w.Write([]byte(`{"reason":"Unregistered"}`))
	}))
	defer srv.Close()
	c := NewWithKey("T", "K", "b", key, srv.URL)
	_, err := c.Send(context.Background(), "tok", Notification{Title: "x"})
	if err == nil {
		t.Fatal("expected error")
	}
	ae, ok := err.(*Error)
	if !ok || !ae.Unregistered() || ae.Status != 410 {
		t.Errorf("err = %v", err)
	}
	if atomic.LoadInt32(&calls) != 2 {
		t.Errorf("calls = %d, want 2 (one retry)", calls)
	}
}

func TestNewAcceptsBase64PrivateKey(t *testing.T) {
	_, pemBytes := testKey(t)
	cfg := config.APNS{TeamID: "T", KeyID: "K", BundleID: "b", Environment: "sandbox", PrivateKey: base64.StdEncoding.EncodeToString(pemBytes)}
	c, err := New(cfg)
	if err != nil {
		t.Fatalf("base64 key: %v", err)
	}
	if c.Host() != HostSandbox {
		t.Errorf("host = %s", c.Host())
	}
	cfg.PrivateKey = string(pemBytes)
	if _, err := New(cfg); err != nil {
		t.Fatalf("pem key: %v", err)
	}
	cfg.PrivateKey = "not a key"
	if _, err := New(cfg); err == nil {
		t.Fatal("garbage should fail")
	}
}

func TestPayloadV2Fields(t *testing.T) {
	badge := 7
	b, err := Payload(Notification{Title: "t", Body: "b", EventID: "evt_1", ProjectID: "prj_1", Sound: "bell", InterruptionLevel: "passive",
		ThreadID: "prj_1", Badge: &badge, Level: "warning", ProjectName: "Uini", ProjectColor: "#112233", Tags: map[string]string{"env": "prod"}, Prominent: true})
	if err != nil {
		t.Fatal(err)
	}
	var p map[string]any
	if err := json.Unmarshal(b, &p); err != nil {
		t.Fatal(err)
	}
	aps := p["aps"].(map[string]any)
	if aps["sound"] != "bell.caf" || aps["interruption-level"] != "passive" || aps["thread-id"] != "prj_1" || aps["badge"] != float64(7) {
		t.Errorf("aps = %v", aps)
	}
	if p["level"] != "warning" || p["project_name"] != "Uini" || p["project_color"] != "#112233" || p["tags"].(map[string]any)["env"] != "prod" {
		t.Errorf("payload = %v", p)
	}
	// "none" omits the sound; zero badge is still sent (clears the badge).
	zero := 0
	b, _ = Payload(Notification{Title: "t", Sound: "none", Badge: &zero})
	_ = json.Unmarshal(b, &p)
	aps = p["aps"].(map[string]any)
	if _, has := aps["sound"]; has || aps["badge"] != float64(0) {
		t.Errorf("none/zero badge aps = %v", aps)
	}
	// v1 defaults are unchanged.
	b, _ = Payload(Notification{Title: "t"})
	p = nil
	_ = json.Unmarshal(b, &p)
	aps = p["aps"].(map[string]any)
	if aps["sound"] != "default" || aps["interruption-level"] != nil || aps["badge"] != nil || p["tags"] != nil {
		t.Errorf("default aps = %v", aps)
	}
	// Oversized tags are dropped rather than exceeding Apple's limit.
	big := map[string]string{}
	for i := 0; i < 40; i++ {
		big[strings.Repeat("k", 3)+string(rune('a'+i%26))+string(rune('a'+i/26))] = strings.Repeat("v", 200)
	}
	b, _ = Payload(Notification{Title: "t", Tags: big})
	if len(b) > MaxPayloadSize || strings.Contains(string(b), `"tags"`) {
		t.Errorf("oversized payload: %d bytes", len(b))
	}
}

// The final marshaled payload never exceeds 4096 bytes: tags go first, then
// project colour/name and level, then the body (and title) are cut, while
// event_id, project_id and actions are always kept.
func TestPayloadStrictSizeLimit(t *testing.T) {
	tags := map[string]string{}
	for i := 0; i < 10; i++ {
		tags["tag"+string(rune('a'+i))] = strings.Repeat("v", 100)
	}
	actions := []Action{{Label: "Open run", URL: "https://ci.example.com/run/1"}, {Label: "Logs", URL: "https://ci.example.com/run/1/logs"}}
	body := strings.Repeat("é", 1950) // 3,900 bytes of 2-byte characters
	n := Notification{Title: "Uini · Build failed", Body: body, EventID: "evt_123", ProjectID: "prj_456", Level: "error",
		ProjectName: "Uini", ProjectColor: "#112233", Tags: tags, Actions: actions, Sound: "bell", ThreadID: "prj_456"}
	b, err := Payload(n)
	if err != nil {
		t.Fatal(err)
	}
	if len(b) > MaxPayloadSize || !utf8.Valid(b) {
		t.Fatalf("payload %d bytes, valid utf8=%v", len(b), utf8.Valid(b))
	}
	var p struct {
		APS struct {
			Alert    struct{ Title, Body string } `json:"alert"`
			Mutable  int                          `json:"mutable-content"`
			Category string                       `json:"category"`
		} `json:"aps"`
		EventID   string            `json:"event_id"`
		ProjectID string            `json:"project_id"`
		Actions   []Action          `json:"actions"`
		Tags      map[string]string `json:"tags"`
	}
	if err := json.Unmarshal(b, &p); err != nil {
		t.Fatal(err)
	}
	if p.EventID != "evt_123" || p.ProjectID != "prj_456" || len(p.Actions) != 2 || p.Actions[1].URL != actions[1].URL || p.APS.Category != CategoryWithActions {
		t.Errorf("required keys lost: %+v", p)
	}
	if p.Tags != nil {
		t.Error("tags should be dropped first")
	}
	if !strings.HasSuffix(p.APS.Alert.Body, "…") || !utf8.ValidString(p.APS.Alert.Body) || len(p.APS.Alert.Body) >= len(body) || p.APS.Alert.Title != n.Title {
		t.Errorf("body should be cut rune-safely, title kept: %d bytes, title %q", len(p.APS.Alert.Body), p.APS.Alert.Title)
	}
	if MaxPayloadSize-len(b) > 8 {
		t.Errorf("body cut too short: %d bytes left unused", MaxPayloadSize-len(b))
	}
	// A body that fits after dropping only the tags is not cut.
	small := n
	small.Body = strings.Repeat("a", 3000)
	b, _ = Payload(small)
	_ = json.Unmarshal(b, &p)
	if len(b) > MaxPayloadSize || p.APS.Alert.Body != small.Body {
		t.Errorf("3000-byte body should survive whole: %d bytes", len(b))
	}
	// A title alone over the limit is cut too.
	huge := Notification{Title: strings.Repeat("t", 5000), Body: strings.Repeat("b", 5000), EventID: "evt_1", ProjectID: "prj_1"}
	if b, err := Payload(huge); err != nil || len(b) > MaxPayloadSize {
		t.Errorf("huge title: %d bytes %v", len(b), err)
	}
}

// Level or tags alone turn on mutable-content so the service extension can
// format the subtitle; a bare alert does not.
func TestPayloadMutableContent(t *testing.T) {
	for _, c := range []struct {
		n    Notification
		want bool
	}{
		{Notification{Title: "t", Level: "error"}, true},
		{Notification{Title: "t", Tags: map[string]string{"env": "prod"}}, true},
		{Notification{Title: "t", Actions: []Action{{Label: "a", URL: "https://x"}}}, true},
		{Notification{Title: "t"}, false},
	} {
		b, _ := Payload(c.n)
		var p struct {
			APS map[string]any `json:"aps"`
		}
		_ = json.Unmarshal(b, &p)
		if got := p.APS["mutable-content"] == float64(1); got != c.want {
			t.Errorf("%+v: mutable-content=%v want %v", c.n, got, c.want)
		}
		if c.n.Actions == nil && p.APS["category"] != nil {
			t.Errorf("category set without actions: %v", p.APS)
		}
	}
}

// When action URLs alone exceed 4096 bytes, actions are dropped from the push
// payload so the alert still delivers (full actions stay in event detail).
func TestPayloadDropsOversizedActionsToPreserveAlert(t *testing.T) {
	longURL := "https://example.com/" + strings.Repeat("a", 1800)
	n := Notification{
		Title:     "Deploy failed",
		Body:      "Production build broke",
		EventID:   "evt_big_actions",
		ProjectID: "prj_1",
		Level:     "error",
		Actions: []Action{
			{Label: "Action 1", URL: longURL},
			{Label: "Action 2", URL: longURL},
			{Label: "Action 3", URL: longURL},
		},
	}
	b, err := Payload(n)
	if err != nil {
		t.Fatalf("expected fallback push without actions, got err: %v", err)
	}
	if len(b) > MaxPayloadSize {
		t.Fatalf("payload %d > %d", len(b), MaxPayloadSize)
	}
	var p struct {
		APS struct {
			Alert struct{ Title, Body string } `json:"alert"`
		} `json:"aps"`
		EventID   string   `json:"event_id"`
		ProjectID string   `json:"project_id"`
		Actions   []Action `json:"actions"`
	}
	if err := json.Unmarshal(b, &p); err != nil {
		t.Fatal(err)
	}
	if p.EventID != "evt_big_actions" || p.ProjectID != "prj_1" || p.APS.Alert.Title != "Deploy failed" || p.APS.Alert.Body != "Production build broke" || len(p.Actions) != 0 {
		t.Errorf("unexpected fallback payload: %+v", p)
	}
}
