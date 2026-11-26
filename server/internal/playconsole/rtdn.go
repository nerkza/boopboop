package playconsole

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/chrisgreg/boop/server/internal/events"
	"github.com/chrisgreg/boop/server/internal/events/levels"
)

// MaxRTDNBody caps the Pub/Sub push request body.
const MaxRTDNBody = 256 << 10

// Source is the event source of every Play Console event.
const Source = "google-play"

// ConsoleURL opens the Play Console (Boop does not know the developer account
// id that deep links into a specific app need).
const ConsoleURL = "https://play.google.com/console/"

// ErrBadNotification is returned for a push body that cannot be decoded.
var ErrBadNotification = errors.New("invalid Pub/Sub push message")

// PushEnvelope is the Pub/Sub push request body.
type PushEnvelope struct {
	Message struct {
		Data        string `json:"data"`
		MessageID   string `json:"messageId"`
		MessageID2  string `json:"message_id"`
		PublishTime string `json:"publishTime"`
	} `json:"message"`
	Subscription string `json:"subscription"`
}

// DeveloperNotification is the RTDN payload inside the Pub/Sub message.
type DeveloperNotification struct {
	Version                  string  `json:"version"`
	PackageName              string  `json:"packageName"`
	EventTimeMillis          flexInt `json:"eventTimeMillis"`
	SubscriptionNotification *struct {
		NotificationType int    `json:"notificationType"`
		PurchaseToken    string `json:"purchaseToken"`
		SubscriptionID   string `json:"subscriptionId"`
	} `json:"subscriptionNotification"`
	OneTimeProductNotification *struct {
		NotificationType int    `json:"notificationType"`
		PurchaseToken    string `json:"purchaseToken"`
		SKU              string `json:"sku"`
	} `json:"oneTimeProductNotification"`
	VoidedPurchaseNotification *struct {
		PurchaseToken string `json:"purchaseToken"`
		OrderID       string `json:"orderId"`
		ProductType   int    `json:"productType"`
		RefundType    int    `json:"refundType"`
	} `json:"voidedPurchaseNotification"`
	TestNotification *struct {
		Version string `json:"version"`
	} `json:"testNotification"`
}

// Notification is a decoded push message.
type Notification struct {
	MessageID    string
	PublishTime  string
	Subscription string
	DeveloperNotification
}

// ParseRTDN decodes a Pub/Sub push body.
func ParseRTDN(body []byte) (Notification, error) {
	var env PushEnvelope
	if err := json.Unmarshal(body, &env); err != nil {
		return Notification{}, fmt.Errorf("%w: body is not JSON", ErrBadNotification)
	}
	if env.Message.Data == "" {
		return Notification{}, fmt.Errorf("%w: message.data is empty", ErrBadNotification)
	}
	data, err := decodeBase64(env.Message.Data)
	if err != nil {
		return Notification{}, fmt.Errorf("%w: message.data is not base64", ErrBadNotification)
	}
	n := Notification{MessageID: or(env.Message.MessageID, env.Message.MessageID2), PublishTime: env.Message.PublishTime, Subscription: env.Subscription}
	if err := json.Unmarshal(data, &n.DeveloperNotification); err != nil {
		return Notification{}, fmt.Errorf("%w: message.data is not a developer notification", ErrBadNotification)
	}
	if n.PackageName == "" {
		return Notification{}, fmt.Errorf("%w: packageName is missing", ErrBadNotification)
	}
	if n.MessageID == "" {
		sum := sha256.Sum256(data)
		n.MessageID = "sha256-" + hex.EncodeToString(sum[:12])
	}
	return n, nil
}

type notifKind struct {
	name  string
	label string
	level string
}

// SubscriptionTypes maps subscriptionNotification.notificationType.
var SubscriptionTypes = map[int]notifKind{
	1:  {"SUBSCRIPTION_RECOVERED", "Subscription recovered", levels.Success},
	2:  {"SUBSCRIPTION_RENEWED", "Subscription renewed", levels.Success},
	3:  {"SUBSCRIPTION_CANCELED", "Subscription canceled", levels.Warning},
	4:  {"SUBSCRIPTION_PURCHASED", "New subscription", levels.Success},
	5:  {"SUBSCRIPTION_ON_HOLD", "Subscription on hold", levels.Warning},
	6:  {"SUBSCRIPTION_IN_GRACE_PERIOD", "Subscription in grace period", levels.Warning},
	7:  {"SUBSCRIPTION_RESTARTED", "Subscription restarted", levels.Success},
	8:  {"SUBSCRIPTION_PRICE_CHANGE_CONFIRMED", "Subscription price change confirmed", levels.Info},
	9:  {"SUBSCRIPTION_DEFERRED", "Subscription deferred", levels.Info},
	10: {"SUBSCRIPTION_PAUSED", "Subscription paused", levels.Warning},
	11: {"SUBSCRIPTION_PAUSE_SCHEDULE_CHANGED", "Subscription pause schedule changed", levels.Info},
	12: {"SUBSCRIPTION_REVOKED", "Subscription revoked", levels.Warning},
	13: {"SUBSCRIPTION_EXPIRED", "Subscription expired", levels.Info},
	20: {"SUBSCRIPTION_PENDING_PURCHASE_CANCELED", "Pending subscription purchase canceled", levels.Info},
}

// OneTimeProductTypes maps oneTimeProductNotification.notificationType.
var OneTimeProductTypes = map[int]notifKind{
	1: {"ONE_TIME_PRODUCT_PURCHASED", "In-app purchase", levels.Success},
	2: {"ONE_TIME_PRODUCT_CANCELED", "In-app purchase canceled", levels.Warning},
}

// eventSuffix turns SUBSCRIPTION_ON_HOLD into on_hold.
func eventSuffix(name, prefix string) string {
	return strings.ToLower(strings.TrimPrefix(name, prefix))
}

// tokenRef is a short, non-reversible reference to a purchase token. The raw
// token is a credential for the purchase API and is never stored.
func tokenRef(tok string) string {
	if tok == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(tok))
	return hex.EncodeToString(sum[:8])
}

// rtdnKey is the event's dedupe key: Pub/Sub message ids are unique per
// topic, so all inputs (package, subscription, message id) are hashed in full
// so long package names can never truncate the message id.
func rtdnKey(pkg string, n Notification) string {
	h := sha256.New()
	_, _ = fmt.Fprintf(h, "rtdn\x00%s\x00%s\x00%s", pkg, n.Subscription, n.MessageID)
	return "play:rtdn:" + hex.EncodeToString(h.Sum(nil))
}

// BuildRTDNEvent maps a notification to a Boop event, enriching purchases
// through the Play Developer API when a service account is configured.
func (s *Service) BuildRTDNEvent(ctx context.Context, app App, n Notification) events.Input {
	in := events.Input{
		ExternalID: rtdnKey(app.PackageName, n),
		Source:     Source,
		Tags:       map[string]string{"store": "google-play", "package": app.PackageName},
	}
	if n.EventTimeMillis > 0 {
		in.OccurredAt = time.UnixMilli(int64(n.EventTimeMillis)).UTC().Format(time.RFC3339Nano)
	}
	data := map[string]any{
		"package_name": app.PackageName,
		"message_id":   n.MessageID,
		"publish_time": n.PublishTime,
		"subscription": n.Subscription,
	}
	var lines []string
	var enrichErr error
	sku, region, orderID := "", "", ""

	switch {
	case n.SubscriptionNotification != nil:
		sn := n.SubscriptionNotification
		kind, ok := SubscriptionTypes[sn.NotificationType]
		if !ok {
			kind = notifKind{fmt.Sprintf("SUBSCRIPTION_NOTIFICATION_%d", sn.NotificationType), "Subscription update", levels.Info}
		}
		in.Type = "play.subscription." + eventSuffix(kind.name, "SUBSCRIPTION_")
		in.Level = kind.level
		in.Tags["category"] = "subscription"
		in.Title = kind.label + " — " + app.AppName
		in.Fingerprint = "play:purchase:" + tokenRef(sn.PurchaseToken)
		sku = sn.SubscriptionID
		data["notification_type"] = kind.name
		data["notification_code"] = sn.NotificationType
		data["purchase_token_ref"] = tokenRef(sn.PurchaseToken)
		if s.Client != nil && sn.PurchaseToken != "" {
			ectx, cancel := context.WithTimeout(ctx, s.enrichTimeout)
			sub, err := s.Client.GetSubscription(ectx, app.PackageName, sn.PurchaseToken)
			cancel()
			if err != nil {
				enrichErr = err
			} else {
				enr := map[string]any{"subscription_state": sub.SubscriptionState, "region_code": sub.RegionCode, "latest_order_id": sub.LatestOrderID,
					"start_time": sub.StartTime, "test_purchase": sub.TestPurchase != nil}
				region, orderID = sub.RegionCode, sub.LatestOrderID
				if len(sub.LineItems) > 0 {
					li := sub.LineItems[0]
					if li.ProductID != "" {
						sku = li.ProductID
					}
					enr["product_id"] = li.ProductID
					enr["expiry_time"] = li.ExpiryTime
					if li.OfferDetails != nil {
						enr["base_plan_id"] = li.OfferDetails.BasePlanID
						enr["offer_id"] = li.OfferDetails.OfferID
						if li.OfferDetails.BasePlanID != "" {
							lines = append(lines, "Plan: "+li.OfferDetails.BasePlanID)
						}
					}
					if li.AutoRenewingPlan != nil {
						enr["auto_renew_enabled"] = li.AutoRenewingPlan.AutoRenewEnabled
						if p := li.AutoRenewingPlan.RecurringPrice; p != nil && p.CurrencyCode != "" {
							enr["price"] = p.String()
							enr["currency"] = p.CurrencyCode
							lines = append(lines, "Price: "+p.CurrencyCode+" "+p.String())
						}
					}
				}
				if sub.TestPurchase != nil {
					lines = append(lines, "Test purchase")
				}
				data["enrichment"] = enr
			}
		}
	case n.OneTimeProductNotification != nil:
		on := n.OneTimeProductNotification
		kind, ok := OneTimeProductTypes[on.NotificationType]
		if !ok {
			kind = notifKind{fmt.Sprintf("ONE_TIME_PRODUCT_NOTIFICATION_%d", on.NotificationType), "In-app purchase update", levels.Info}
		}
		in.Type = "play.purchase." + eventSuffix(kind.name, "ONE_TIME_PRODUCT_")
		in.Level = kind.level
		in.Tags["category"] = "purchase"
		in.Title = kind.label + " — " + app.AppName
		in.Fingerprint = "play:purchase:" + tokenRef(on.PurchaseToken)
		sku = on.SKU
		data["notification_type"] = kind.name
		data["notification_code"] = on.NotificationType
		data["purchase_token_ref"] = tokenRef(on.PurchaseToken)
		if s.Client != nil && on.PurchaseToken != "" && on.SKU != "" {
			ectx, cancel := context.WithTimeout(ctx, s.enrichTimeout)
			p, err := s.Client.GetProduct(ectx, app.PackageName, on.SKU, on.PurchaseToken)
			cancel()
			if err != nil {
				enrichErr = err
			} else {
				region, orderID = p.RegionCode, p.OrderID
				enr := map[string]any{"order_id": p.OrderID, "region_code": p.RegionCode, "quantity": p.Quantity}
				if p.PurchaseState != nil {
					enr["purchase_state"] = *p.PurchaseState
				}
				if p.PurchaseType != nil {
					enr["purchase_type"] = *p.PurchaseType
					if *p.PurchaseType == 0 {
						lines = append(lines, "Test purchase")
					}
				}
				if p.Quantity > 1 {
					lines = append(lines, "Quantity: "+strconv.Itoa(p.Quantity))
				}
				data["enrichment"] = enr
			}
		}
	case n.VoidedPurchaseNotification != nil:
		vn := n.VoidedPurchaseNotification
		in.Type = "play.refund.voided"
		in.Level = levels.Warning
		in.Tags["category"] = "refund"
		product := map[int]string{1: "subscription", 2: "in-app product"}[vn.ProductType]
		refund := map[int]string{1: "full refund", 2: "partial refund"}[vn.RefundType]
		in.Title = "Purchase refunded or charged back — " + app.AppName
		in.Fingerprint = "play:purchase:" + tokenRef(vn.PurchaseToken)
		orderID = vn.OrderID
		if product != "" {
			lines = append(lines, "Product type: "+product)
		}
		if refund != "" {
			lines = append(lines, "Refund type: "+refund)
		}
		data["notification_type"] = "VOIDED_PURCHASE"
		data["product_type"] = vn.ProductType
		data["refund_type"] = vn.RefundType
		data["purchase_token_ref"] = tokenRef(vn.PurchaseToken)
	case n.TestNotification != nil:
		in.Type = "play.test"
		in.Level = levels.Info
		in.Tags["category"] = "test"
		in.Title = "Play RTDN test notification — " + app.AppName
		lines = append(lines, "Real-time developer notifications reach Boop.")
		data["notification_type"] = "TEST"
	default:
		in.Type = "play.unknown"
		in.Level = levels.Info
		in.Tags["category"] = "other"
		in.Title = "Play notification — " + app.AppName
		data["notification_type"] = "UNKNOWN"
	}

	if sku != "" {
		in.Tags["sku"] = sku
		data["sku"] = sku
		lines = append([]string{"Product: " + sku}, lines...)
	}
	if region != "" {
		in.Tags["region"] = region
		lines = append(lines, "Region: "+region)
	}
	if orderID != "" {
		data["order_id"] = orderID
		lines = append(lines, "Order: "+orderID)
	}
	if enrichErr != nil {
		// The client returns only a fixed category (see EnrichmentError); keep
		// it that way so no purchase token reaches the event or the logs.
		msg := "enrichment error"
		var ee *EnrichmentError
		if errors.As(enrichErr, &ee) {
			msg = ee.Error()
		}
		data["enrichment_error"] = msg
		lines = append(lines, "(Purchase details unavailable: Play API lookup failed.)")
		s.log.Warn("play.rtdn_enrich_failed", "package", app.PackageName, "error", msg)
	}
	if in.Tags["category"] != "test" {
		in.Actions = []events.Action{{Label: "Open Play Console", URL: ConsoleURL}}
	}
	in.Title = truncate(in.Title, events.MaxTitle)
	in.Body = truncate(strings.Join(lines, "\n"), events.MaxBody)
	in.Data = mustJSON(data)
	return in
}

func mustJSON(v any) json.RawMessage {
	b, err := json.Marshal(v)
	if err != nil {
		return json.RawMessage("{}")
	}
	return b
}

// truncate shortens s to at most n bytes without splitting a character.
func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	cut := n - len("…")
	if cut < 0 {
		cut = 0
	}
	return strings.ToValidUTF8(s[:cut], "") + "…"
}
