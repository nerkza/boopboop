package playconsole

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/chrisgreg/boop/server/internal/config"
	"github.com/chrisgreg/boop/server/internal/database"
)

func pushBody(t *testing.T, messageID string, dn map[string]any) []byte {
	t.Helper()
	data, _ := json.Marshal(dn)
	b, _ := json.Marshal(map[string]any{
		"message":      map[string]any{"data": base64.StdEncoding.EncodeToString(data), "messageId": messageID, "publishTime": "2026-11-26T09:00:00Z"},
		"subscription": "projects/p/subscriptions/play-rtdn",
	})
	return b
}

func TestParseRTDN(t *testing.T) {
	n, err := ParseRTDN(pushBody(t, "m-1", map[string]any{"version": "1.0", "packageName": "com.example.uini", "eventTimeMillis": "1795000000000",
		"subscriptionNotification": map[string]any{"version": "1.0", "notificationType": 2, "purchaseToken": "ptok", "subscriptionId": "pro_monthly"}}))
	if err != nil {
		t.Fatal(err)
	}
	if n.MessageID != "m-1" || n.PackageName != "com.example.uini" || n.EventTimeMillis != 1795000000000 || n.SubscriptionNotification.NotificationType != 2 {
		t.Errorf("n = %+v", n)
	}
	for _, bad := range []string{`nope`, `{}`, `{"message":{"data":"!!!"}}`, `{"message":{"data":"` + base64.StdEncoding.EncodeToString([]byte(`{"x":1}`)) + `"}}`} {
		if _, err := ParseRTDN([]byte(bad)); !errors.Is(err, ErrBadNotification) {
			t.Errorf("%s: err = %v", bad, err)
		}
	}
	// No messageId: a stable id is derived from the payload.
	a, _ := ParseRTDN(pushBody(t, "", map[string]any{"packageName": "com.x.y", "testNotification": map[string]any{"version": "1.0"}}))
	b, _ := ParseRTDN(pushBody(t, "", map[string]any{"packageName": "com.x.y", "testNotification": map[string]any{"version": "1.0"}}))
	if a.MessageID == "" || a.MessageID != b.MessageID {
		t.Errorf("derived ids %q %q", a.MessageID, b.MessageID)
	}
}

func TestSubscriptionTypeLevels(t *testing.T) {
	h := newHarness(t, func(c *config.PlayConsole) { c.ServiceAccountJSON = "" }) // no enrichment
	want := map[int][2]string{
		1: {"recovered", "success"}, 2: {"renewed", "success"}, 3: {"canceled", "warning"}, 4: {"purchased", "success"},
		5: {"on_hold", "warning"}, 6: {"in_grace_period", "warning"}, 7: {"restarted", "success"}, 8: {"price_change_confirmed", "info"},
		9: {"deferred", "info"}, 10: {"paused", "warning"}, 11: {"pause_schedule_changed", "info"}, 12: {"revoked", "warning"},
		13: {"expired", "info"}, 20: {"pending_purchase_canceled", "info"},
	}
	for code, w := range want {
		n, err := ParseRTDN(pushBody(t, "m", map[string]any{"packageName": h.app.PackageName,
			"subscriptionNotification": map[string]any{"notificationType": code, "purchaseToken": "ptok", "subscriptionId": "pro"}}))
		if err != nil {
			t.Fatal(err)
		}
		in := h.svc.BuildRTDNEvent(context.Background(), h.app, n)
		if in.Type != "play.subscription."+w[0] || in.Level != w[1] || in.Tags["category"] != "subscription" || in.Tags["sku"] != "pro" {
			t.Errorf("code %d: type=%s level=%s tags=%v", code, in.Type, in.Level, in.Tags)
		}
	}
	n, _ := ParseRTDN(pushBody(t, "m", map[string]any{"packageName": h.app.PackageName, "subscriptionNotification": map[string]any{"notificationType": 99}}))
	if in := h.svc.BuildRTDNEvent(context.Background(), h.app, n); in.Level != "info" || in.Title == "" {
		t.Errorf("unknown type: %+v", in)
	}
}

func TestBuildRTDNEventEnrichment(t *testing.T) {
	h := newHarness(t, nil)
	h.fake.set(func(f *fakeGoogle) {
		f.subscription = map[string]any{"regionCode": "GB", "latestOrderId": "GPA.1234-5678", "subscriptionState": "SUBSCRIPTION_STATE_ACTIVE",
			"lineItems": []any{map[string]any{"productId": "pro_monthly", "expiryTime": "2026-12-26T09:00:00Z",
				"autoRenewingPlan": map[string]any{"autoRenewEnabled": true, "recurringPrice": map[string]any{"currencyCode": "GBP", "units": "4", "nanos": 990000000}},
				"offerDetails":     map[string]any{"basePlanId": "monthly", "offerId": "intro"}}}}
		f.product = map[string]any{"orderId": "GPA.9999", "regionCode": "US", "purchaseState": 0, "purchaseType": 0, "quantity": 2}
	})
	ctx := context.Background()
	n, _ := ParseRTDN(pushBody(t, "m-sub", map[string]any{"packageName": h.app.PackageName, "eventTimeMillis": "1795000000000",
		"subscriptionNotification": map[string]any{"notificationType": 4, "purchaseToken": "secret-purchase-token", "subscriptionId": "pro_monthly"}}))
	in := h.svc.BuildRTDNEvent(ctx, h.app, n)
	if !strings.HasPrefix(in.ExternalID, "play:rtdn:") || len(in.ExternalID) != len("play:rtdn:")+64 || in.Source != "google-play" || in.Level != "success" {
		t.Errorf("in = %+v", in)
	}
	for k, v := range map[string]string{"store": "google-play", "package": "com.example.uini", "category": "subscription", "sku": "pro_monthly", "region": "GB"} {
		if in.Tags[k] != v {
			t.Errorf("tag %s = %q, want %q", k, in.Tags[k], v)
		}
	}
	for _, s := range []string{"GBP 4.99", "Plan: monthly", "Order: GPA.1234-5678", "Region: GB"} {
		if !strings.Contains(in.Body, s) {
			t.Errorf("body %q missing %q", in.Body, s)
		}
	}
	if strings.Contains(string(in.Data), "secret-purchase-token") || strings.Contains(in.Body, "secret-purchase-token") {
		t.Error("raw purchase token must not be stored")
	}
	if len(in.Actions) != 1 || !strings.HasPrefix(in.Actions[0].URL, "https://play.google.com/console") {
		t.Errorf("actions = %v", in.Actions)
	}
	if !strings.HasPrefix(in.OccurredAt, "2026-11-18T") {
		t.Errorf("occurred_at = %s", in.OccurredAt)
	}

	// One-time product.
	n, _ = ParseRTDN(pushBody(t, "m-otp", map[string]any{"packageName": h.app.PackageName,
		"oneTimeProductNotification": map[string]any{"notificationType": 1, "purchaseToken": "pt", "sku": "coins_100"}}))
	in = h.svc.BuildRTDNEvent(ctx, h.app, n)
	if in.Type != "play.purchase.purchased" || in.Level != "success" || in.Tags["category"] != "purchase" || in.Tags["sku"] != "coins_100" || in.Tags["region"] != "US" ||
		!strings.Contains(in.Body, "Order: GPA.9999") || !strings.Contains(in.Body, "Test purchase") || !strings.Contains(in.Body, "Quantity: 2") {
		t.Errorf("one-time: %+v", in)
	}
	n, _ = ParseRTDN(pushBody(t, "m-otp2", map[string]any{"packageName": h.app.PackageName,
		"oneTimeProductNotification": map[string]any{"notificationType": 2, "purchaseToken": "pt", "sku": "coins_100"}}))
	if in = h.svc.BuildRTDNEvent(ctx, h.app, n); in.Type != "play.purchase.canceled" || in.Level != "warning" {
		t.Errorf("one-time canceled: %+v", in)
	}

	// Enrichment failure still produces the event, with a note.
	h.fake.set(func(f *fakeGoogle) { f.subStatus = 500 })
	n, _ = ParseRTDN(pushBody(t, "m-sub2", map[string]any{"packageName": h.app.PackageName,
		"subscriptionNotification": map[string]any{"notificationType": 3, "purchaseToken": "pt", "subscriptionId": "pro_monthly"}}))
	in = h.svc.BuildRTDNEvent(ctx, h.app, n)
	var data map[string]any
	_ = json.Unmarshal(in.Data, &data)
	if in.Level != "warning" || in.Tags["sku"] != "pro_monthly" || data["enrichment_error"] == nil || !strings.Contains(in.Body, "unavailable") {
		t.Errorf("fallback: %+v data=%v", in, data)
	}
}

func TestBuildRTDNEventVoidedAndTest(t *testing.T) {
	h := newHarness(t, nil)
	ctx := context.Background()
	n, _ := ParseRTDN(pushBody(t, "m-v", map[string]any{"packageName": h.app.PackageName,
		"voidedPurchaseNotification": map[string]any{"purchaseToken": "pt", "orderId": "GPA.3333", "productType": 1, "refundType": 1}}))
	in := h.svc.BuildRTDNEvent(ctx, h.app, n)
	if in.Type != "play.refund.voided" || in.Level != "warning" || in.Tags["category"] != "refund" ||
		!strings.Contains(in.Body, "GPA.3333") || !strings.Contains(in.Body, "full refund") || !strings.Contains(in.Body, "subscription") {
		t.Errorf("voided: %+v", in)
	}
	n, _ = ParseRTDN(pushBody(t, "m-t", map[string]any{"packageName": h.app.PackageName, "testNotification": map[string]any{"version": "1.0"}}))
	in = h.svc.BuildRTDNEvent(ctx, h.app, n)
	if in.Type != "play.test" || in.Level != "info" || in.Tags["category"] != "test" || len(in.Actions) != 0 {
		t.Errorf("test: %+v", in)
	}
}

// The same Pub/Sub message id from another package or subscription is a
// different notification, and long package names cannot truncate message ids.
func TestRTDNKeyScope(t *testing.T) {
	a := rtdnKey("com.a", Notification{MessageID: "1", Subscription: "projects/p/subscriptions/s"})
	b := rtdnKey("com.b", Notification{MessageID: "1", Subscription: "projects/p/subscriptions/s"})
	c := rtdnKey("com.a", Notification{MessageID: "1", Subscription: "projects/q/subscriptions/s"})
	if a == b || a == c || !strings.HasPrefix(a, "play:rtdn:") || len(a) != len("play:rtdn:")+64 {
		t.Errorf("keys %q %q %q", a, b, c)
	}
	if d := rtdnKey("com.a", Notification{MessageID: "1"}); d == a || len(d) != len("play:rtdn:")+64 {
		t.Errorf("no subscription: %q", d)
	}
	// A 220-char package name must never truncate the message id.
	longPkg := "com." + strings.Repeat("segment.", 27) + "app"
	k1 := rtdnKey(longPkg, Notification{MessageID: "msg-1"})
	k2 := rtdnKey(longPkg, Notification{MessageID: "msg-2"})
	if k1 == k2 || len(k1) > 200 || len(k2) > 200 {
		t.Errorf("long package collision: %q vs %q", k1, k2)
	}
}

// A transport failure on a purchase lookup embeds the request URL (with the
// raw purchase token) in *url.Error. None of it may reach the returned error,
// the event or the logs.
func TestPurchaseLookupErrorNeverLeaksToken(t *testing.T) {
	const secret = "raw-purchase-token-SECRET-123"
	dead := httptest.NewServer(http.NotFoundHandler())
	deadURL := dead.URL
	dead.Close() // connection refused from now on
	var logs bytes.Buffer
	db, err := database.Open(filepath.Join(t.TempDir(), "boop.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	svc := New(Options{DB: db, Tokens: staticTokens("ya29.x"), PublisherBaseURL: deadURL + "/androidpublisher/v3",
		Log: slog.New(slog.NewTextHandler(&logs, nil))})
	ctx := context.Background()
	_, err = svc.Client.GetSubscription(ctx, "com.example.uini", secret)
	var ee *EnrichmentError
	if err == nil || !errors.As(err, &ee) || ee.Category != "transport error" || strings.Contains(err.Error(), secret) || strings.Contains(err.Error(), deadURL) {
		t.Fatalf("subscription error = %v", err)
	}
	if _, err := svc.Client.GetProduct(ctx, "com.example.uini", "coins", secret); err == nil || strings.Contains(err.Error(), secret) {
		t.Fatalf("product error = %v", err)
	}
	app := App{PackageName: "com.example.uini", AppName: "Uini"}
	for _, dn := range []map[string]any{
		{"packageName": app.PackageName, "subscriptionNotification": map[string]any{"notificationType": 4, "purchaseToken": secret, "subscriptionId": "pro"}},
		{"packageName": app.PackageName, "oneTimeProductNotification": map[string]any{"notificationType": 1, "purchaseToken": secret, "sku": "coins"}},
	} {
		n, err := ParseRTDN(pushBody(t, "m", dn))
		if err != nil {
			t.Fatal(err)
		}
		in := svc.BuildRTDNEvent(ctx, app, n)
		all := string(in.Data) + in.Body + in.Title + in.ExternalID + in.Fingerprint
		if strings.Contains(all, secret) || !strings.Contains(string(in.Data), "enrichment transport error") {
			t.Errorf("event leaks or lacks category: %s", all)
		}
	}
	if strings.Contains(logs.String(), secret) || !strings.Contains(logs.String(), "play.rtdn_enrich_failed") {
		t.Errorf("logs: %s", logs.String())
	}
	// HTTP errors keep only the status, never the upstream body.
	h := newHarness(t, nil)
	h.fake.set(func(f *fakeGoogle) { f.subStatus = 503 })
	_, err = h.svc.Client.GetSubscription(ctx, h.app.PackageName, secret)
	if err == nil || err.Error() != "enrichment http 503" {
		t.Errorf("http error = %v", err)
	}
}

type staticTokens string

func (s staticTokens) Token(context.Context) (string, error) { return string(s), nil }
