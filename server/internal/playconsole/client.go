package playconsole

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// Default Google API base URLs.
const (
	DefaultPublisherBaseURL = "https://androidpublisher.googleapis.com/androidpublisher/v3"
	DefaultStorageBaseURL   = "https://storage.googleapis.com/storage/v1"
)

// Limits on Google API responses.
const (
	maxJSONResponse   = 8 << 20
	maxObjectDownload = 32 << 20
	maxReviewPages    = 5
)

// ErrObjectNotFound is returned when a Cloud Storage object does not exist.
var ErrObjectNotFound = errors.New("object not found")

// APIError is a non-2xx response from a Google API.
type APIError struct {
	Status int
	Body   string
}

func (e *APIError) Error() string { return fmt.Sprintf("HTTP %d: %s", e.Status, e.Body) }

// Client calls the Google Play Developer API and Cloud Storage JSON API.
type Client struct {
	Log           *slog.Logger // optional; edit cleanup failures are logged here
	HTTP          *http.Client
	Tokens        TokenSource
	PublisherBase string
	StorageBase   string
}

func (c *Client) do(ctx context.Context, method, rawURL string, limit int64) ([]byte, int, error) {
	tok, err := c.Tokens.Token(ctx)
	if err != nil {
		return nil, 0, err
	}
	req, err := http.NewRequestWithContext(ctx, method, rawURL, nil)
	if err != nil {
		return nil, 0, err
	}
	req.Header.Set("Authorization", "Bearer "+tok)
	req.Header.Set("Accept", "application/json")
	hc := c.HTTP
	if hc == nil {
		hc = http.DefaultClient
	}
	res, err := hc.Do(req)
	if err != nil {
		return nil, 0, err
	}
	defer res.Body.Close()
	body, err := io.ReadAll(io.LimitReader(res.Body, limit+1))
	if err != nil {
		return nil, res.StatusCode, err
	}
	if int64(len(body)) > limit {
		return nil, res.StatusCode, fmt.Errorf("response larger than %d bytes", limit)
	}
	if res.StatusCode < 200 || res.StatusCode > 299 {
		return body, res.StatusCode, &APIError{Status: res.StatusCode, Body: oneLine(body)}
	}
	return body, res.StatusCode, nil
}

func (c *Client) getJSON(ctx context.Context, method, rawURL string, out any) error {
	body, _, err := c.do(ctx, method, rawURL, maxJSONResponse)
	if err != nil {
		return err
	}
	if out == nil || len(body) == 0 {
		return nil
	}
	return json.Unmarshal(body, out)
}

func (c *Client) app(pkg string) string {
	return strings.TrimRight(c.PublisherBase, "/") + "/applications/" + url.PathEscape(pkg)
}

// ---- reviews ----

// Review is one Play Store review, flattened to its latest user comment.
type Review struct {
	ReviewID         string
	AuthorName       string
	Text             string
	StarRating       int
	LastModified     int64 // Unix seconds
	LastModifiedNano int32 // nanoseconds within LastModified
	Language         string
	Device           string
	DeviceName       string
	AndroidOSVersion int
	AppVersionCode   int64
	AppVersionName   string
	DeveloperReplied bool
}

type reviewsResponse struct {
	Reviews []struct {
		ReviewID   string `json:"reviewId"`
		AuthorName string `json:"authorName"`
		Comments   []struct {
			UserComment *struct {
				Text         string `json:"text"`
				LastModified struct {
					Seconds flexInt `json:"seconds"`
					Nanos   flexInt `json:"nanos"`
				} `json:"lastModified"`
				StarRating       int     `json:"starRating"`
				ReviewerLanguage string  `json:"reviewerLanguage"`
				Device           string  `json:"device"`
				AndroidOSVersion int     `json:"androidOsVersion"`
				AppVersionCode   flexInt `json:"appVersionCode"`
				AppVersionName   string  `json:"appVersionName"`
				DeviceMetadata   *struct {
					ProductName  string `json:"productName"`
					Manufacturer string `json:"manufacturer"`
				} `json:"deviceMetadata"`
			} `json:"userComment"`
			DeveloperComment *struct {
				Text string `json:"text"`
			} `json:"developerComment"`
		} `json:"comments"`
	} `json:"reviews"`
	TokenPagination *struct {
		NextPageToken string `json:"nextPageToken"`
	} `json:"tokenPagination"`
}

// ListReviews returns the reviews the API exposes (those changed in the last
// week), reading at most maxReviewPages pages. truncated is true when more
// pages were left unread.
func (c *Client) ListReviews(ctx context.Context, pkg string) (out []Review, truncated bool, err error) {
	next := ""
	for page := 0; page < maxReviewPages; page++ {
		q := url.Values{"maxResults": {"100"}}
		if next != "" {
			q.Set("token", next)
		}
		var res reviewsResponse
		if err := c.getJSON(ctx, http.MethodGet, c.app(pkg)+"/reviews?"+q.Encode(), &res); err != nil {
			return nil, false, fmt.Errorf("list reviews: %w", err)
		}
		for _, r := range res.Reviews {
			rv := Review{ReviewID: r.ReviewID, AuthorName: r.AuthorName}
			found := false
			for _, cm := range r.Comments {
				if cm.UserComment != nil && !found {
					u := cm.UserComment
					found = true
					rv.Text = strings.TrimSpace(u.Text)
					rv.StarRating = u.StarRating
					rv.LastModified = int64(u.LastModified.Seconds)
					rv.LastModifiedNano = int32(u.LastModified.Nanos)
					rv.Language = u.ReviewerLanguage
					rv.Device = u.Device
					rv.AndroidOSVersion = u.AndroidOSVersion
					rv.AppVersionCode = int64(u.AppVersionCode)
					rv.AppVersionName = u.AppVersionName
					if u.DeviceMetadata != nil {
						rv.DeviceName = strings.TrimSpace(u.DeviceMetadata.Manufacturer + " " + u.DeviceMetadata.ProductName)
					}
				}
				if cm.DeveloperComment != nil {
					rv.DeveloperReplied = true
				}
			}
			if found && rv.ReviewID != "" {
				out = append(out, rv)
			}
		}
		if res.TokenPagination == nil || res.TokenPagination.NextPageToken == "" {
			return out, false, nil
		}
		next = res.TokenPagination.NextPageToken
	}
	return out, true, nil
}

// ---- tracks ----

// Release is one release on a track.
type Release struct {
	Name         string   `json:"name"`
	Status       string   `json:"status"`
	VersionCodes []string `json:"versionCodes"`
	UserFraction float64  `json:"userFraction,omitempty"`
}

// Track is a release track and its releases.
type Track struct {
	Track    string    `json:"track"`
	Releases []Release `json:"releases"`
}

// ListTracks opens a temporary edit, reads every track and always deletes the
// edit again, so no edit is left open in the Play Console.
func (c *Client) ListTracks(ctx context.Context, pkg string) (tracks []Track, err error) {
	var edit struct {
		ID string `json:"id"`
	}
	if err := c.getJSON(ctx, http.MethodPost, c.app(pkg)+"/edits", &edit); err != nil {
		return nil, fmt.Errorf("open edit: %w", err)
	}
	if edit.ID == "" {
		return nil, errors.New("open edit: response has no id")
	}
	defer func() {
		// The poll context may already be done; deleting the edit must still happen.
		dctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer cancel()
		if _, _, derr := c.do(dctx, http.MethodDelete, c.app(pkg)+"/edits/"+url.PathEscape(edit.ID), maxJSONResponse); derr != nil {
			if c.Log != nil {
				c.Log.Error("play.edit_delete_failed", "package", pkg, "edit_id", edit.ID, "error", derr.Error())
			}
			if err == nil {
				err = fmt.Errorf("delete edit: %w", derr)
			}
		}
	}()
	var res struct {
		Tracks []Track `json:"tracks"`
	}
	if err := c.getJSON(ctx, http.MethodGet, c.app(pkg)+"/edits/"+url.PathEscape(edit.ID)+"/tracks", &res); err != nil {
		return nil, fmt.Errorf("list tracks: %w", err)
	}
	return res.Tracks, nil
}

// ---- purchases ----

// Money is a Google Money value.
type Money struct {
	CurrencyCode string  `json:"currencyCode"`
	Units        flexInt `json:"units"`
	Nanos        int64   `json:"nanos"`
}

// String renders the amount with two or more decimals, e.g. "4.99".
func (m Money) String() string {
	units := int64(m.Units)
	nanos := m.Nanos
	neg := units < 0 || nanos < 0
	if units < 0 {
		units = -units
	}
	if nanos < 0 {
		nanos = -nanos
	}
	frac := strings.TrimRight(fmt.Sprintf("%09d", nanos), "0")
	for len(frac) < 2 {
		frac += "0"
	}
	s := fmt.Sprintf("%d.%s", units, frac)
	if neg {
		s = "-" + s
	}
	return s
}

// SubscriptionPurchase is the subset of purchases.subscriptionsv2 Boop shows.
type SubscriptionPurchase struct {
	RegionCode        string `json:"regionCode"`
	LatestOrderID     string `json:"latestOrderId"`
	SubscriptionState string `json:"subscriptionState"`
	StartTime         string `json:"startTime"`
	TestPurchase      *struct {
	} `json:"testPurchase"`
	LineItems []struct {
		ProductID        string `json:"productId"`
		ExpiryTime       string `json:"expiryTime"`
		LatestOrderID    string `json:"latestSuccessfulOrderId"`
		AutoRenewingPlan *struct {
			AutoRenewEnabled bool   `json:"autoRenewEnabled"`
			RecurringPrice   *Money `json:"recurringPrice"`
		} `json:"autoRenewingPlan"`
		OfferDetails *struct {
			BasePlanID string `json:"basePlanId"`
			OfferID    string `json:"offerId"`
		} `json:"offerDetails"`
	} `json:"lineItems"`
}

// EnrichmentError is the only error the purchase lookups return. The request
// URL carries the raw purchase token (a credential for the purchase API), and
// net/http embeds the full URL in *url.Error, so lookups never pass an
// upstream error on: only a fixed category, with no URL, token or body.
type EnrichmentError struct {
	Category string
}

func (e *EnrichmentError) Error() string { return "enrichment " + e.Category }

// purchaseError maps any purchase lookup failure to a safe category.
func purchaseError(err error) error {
	if err == nil {
		return nil
	}
	var ae *APIError
	var ue *url.Error
	var syn *json.SyntaxError
	var typ *json.UnmarshalTypeError
	switch {
	case errors.As(err, &ae):
		return &EnrichmentError{Category: fmt.Sprintf("http %d", ae.Status)}
	case errors.Is(err, context.DeadlineExceeded), errors.As(err, &ue) && ue.Timeout():
		return &EnrichmentError{Category: "timeout"}
	case errors.Is(err, context.Canceled):
		return &EnrichmentError{Category: "canceled"}
	case errors.As(err, &syn), errors.As(err, &typ):
		return &EnrichmentError{Category: "decode error"}
	case errors.As(err, &ue):
		return &EnrichmentError{Category: "transport error"}
	}
	return &EnrichmentError{Category: "error"}
}

// GetSubscription calls purchases.subscriptionsv2.get. Errors are
// *EnrichmentError and never contain the token.
func (c *Client) GetSubscription(ctx context.Context, pkg, token string) (SubscriptionPurchase, error) {
	var out SubscriptionPurchase
	err := c.getJSON(ctx, http.MethodGet, c.app(pkg)+"/purchases/subscriptionsv2/tokens/"+url.PathEscape(token), &out)
	return out, purchaseError(err)
}

// ProductPurchase is the subset of purchases.products Boop shows.
type ProductPurchase struct {
	OrderID       string  `json:"orderId"`
	RegionCode    string  `json:"regionCode"`
	PurchaseState *int    `json:"purchaseState"`
	PurchaseType  *int    `json:"purchaseType"`
	Quantity      int     `json:"quantity"`
	PurchaseTime  flexInt `json:"purchaseTimeMillis"`
}

// GetProduct calls purchases.products.get. Errors are *EnrichmentError and
// never contain the token.
func (c *Client) GetProduct(ctx context.Context, pkg, productID, token string) (ProductPurchase, error) {
	var out ProductPurchase
	err := c.getJSON(ctx, http.MethodGet, c.app(pkg)+"/purchases/products/"+url.PathEscape(productID)+"/tokens/"+url.PathEscape(token), &out)
	return out, purchaseError(err)
}

// ---- Cloud Storage ----

// Download returns a Cloud Storage object's bytes, or ErrObjectNotFound.
func (c *Client) Download(ctx context.Context, bucket, object string) ([]byte, error) {
	obj := strings.ReplaceAll(url.QueryEscape(object), "+", "%20")
	u := strings.TrimRight(c.StorageBase, "/") + "/b/" + url.PathEscape(bucket) + "/o/" + obj + "?alt=media"
	body, status, err := c.do(ctx, http.MethodGet, u, maxObjectDownload)
	if status == http.StatusNotFound {
		return nil, ErrObjectNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("download gs://%s/%s: %w", bucket, object, err)
	}
	return body, nil
}
