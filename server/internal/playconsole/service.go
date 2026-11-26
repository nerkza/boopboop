// Package playconsole integrates Google Play Console: real-time developer
// notifications (Pub/Sub push), and a poller for reviews, release tracks and
// daily install / sales reports. It turns each into a Boop event through an
// Emitter, which the API server binds to its normal ingestion pipeline.
package playconsole

import (
	"context"
	"crypto/subtle"
	"database/sql"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/chrisgreg/boop/server/internal/auth"
	"github.com/chrisgreg/boop/server/internal/config"
	"github.com/chrisgreg/boop/server/internal/events"
)

// Emitter stores (and pushes) one event in a project. dup reports that the
// external_id had already been ingested.
type Emitter func(ctx context.Context, projectID string, in events.Input) (dup bool, err error)

// Options configure a Service. Zero values take production defaults.
type Options struct {
	Config config.PlayConsole
	DB     *sql.DB
	Log    *slog.Logger
	HTTP   *http.Client

	PublisherBaseURL string
	StorageBaseURL   string
	JWKSURL          string
	// Tokens overrides the service-account token source (tests).
	Tokens TokenSource
	Now    func() time.Time
	// PollTimeout bounds one app's poll (default 30s).
	PollTimeout time.Duration
	// EnrichTimeout bounds RTDN purchase lookups (default 5s).
	EnrichTimeout time.Duration
}

// Service is the Play Console integration.
type Service struct {
	Store    *Store
	Client   *Client       // nil without a service account
	Verifier *OIDCVerifier // nil unless OIDC is configured

	cfg           config.PlayConsole
	log           *slog.Logger
	now           func() time.Time
	pollTimeout   time.Duration
	enrichTimeout time.Duration
	saEmail       string
	saError       string

	mu    sync.Mutex
	locks map[string]chan struct{} // per-app poll / mutation lock

	pollMu  sync.Mutex
	closing bool
	polls   sync.WaitGroup // in-flight PollApp calls, edit cleanup included
}

// New builds the service. A bad service account key does not fail start-up:
// the integration stays dormant and Status reports the error.
func New(o Options) *Service {
	s := &Service{Store: NewStore(o.DB), cfg: o.Config, log: o.Log, now: o.Now, pollTimeout: o.PollTimeout,
		enrichTimeout: o.EnrichTimeout, locks: map[string]chan struct{}{}}
	if s.log == nil {
		s.log = slog.New(slog.DiscardHandler)
	}
	if s.now == nil {
		s.now = time.Now
	}
	if s.pollTimeout <= 0 {
		s.pollTimeout = 30 * time.Second
	}
	if s.enrichTimeout <= 0 {
		s.enrichTimeout = 5 * time.Second
	}
	hc := o.HTTP
	if hc == nil {
		hc = &http.Client{Timeout: 60 * time.Second}
	}
	tokens := o.Tokens
	if tokens == nil && o.Config.ServiceAccountConfigured() {
		sa, err := LoadServiceAccount(o.Config.ServiceAccountJSON, o.Config.ServiceAccountPath)
		if err != nil {
			s.saError = err.Error()
			s.log.Warn("play.service_account_invalid", "error", s.saError)
		} else {
			s.saEmail = sa.ClientEmail
			tokens = NewServiceAccountTokens(sa, hc)
		}
	}
	if tokens != nil {
		s.Client = &Client{HTTP: hc, Tokens: tokens, Log: s.log, PublisherBase: or(o.PublisherBaseURL, DefaultPublisherBaseURL), StorageBase: or(o.StorageBaseURL, DefaultStorageBaseURL)}
	}
	if o.Config.OIDCConfigured() {
		s.Verifier = NewOIDCVerifier(o.Config.RTDNAudience, o.Config.RTDNServiceAccount, hc)
		s.Verifier.JWKSURL = or(o.JWKSURL, DefaultJWKSURL)
		s.Verifier.Now = s.now
	}
	return s
}

func or(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// Status describes the integration without exposing any credential.
type Status struct {
	ServiceAccountConfigured bool   `json:"service_account_configured"`
	ServiceAccountEmail      string `json:"service_account_email,omitempty"`
	ServiceAccountError      string `json:"service_account_error,omitempty"`
	RTDNAuthMode             string `json:"rtdn_auth_mode"`
	RTDNTokenFallback        bool   `json:"rtdn_token_fallback"`
	RTDNAudience             string `json:"rtdn_audience,omitempty"`
	RTDNServiceAccount       string `json:"rtdn_service_account,omitempty"`
	WebhookURL               string `json:"webhook_url"`
	DefaultGCSBucket         string `json:"default_gcs_bucket"`
	AppsCount                int    `json:"apps_count"`
	EnabledAppsCount         int    `json:"enabled_apps_count"`
}

// Status reports configuration and app counts. baseURL is the server's public origin.
func (s *Service) Status(ctx context.Context, baseURL string) (Status, error) {
	st := Status{ServiceAccountConfigured: s.Client != nil, ServiceAccountEmail: s.saEmail, ServiceAccountError: s.saError,
		RTDNAuthMode: s.cfg.RTDNAuthMode(), RTDNTokenFallback: s.cfg.RTDNToken != "", DefaultGCSBucket: s.cfg.GCSBucket,
		WebhookURL: strings.TrimRight(baseURL, "/") + "/api/v1/integrations/play/rtdn"}
	if s.cfg.OIDCConfigured() {
		st.RTDNAudience, st.RTDNServiceAccount = s.cfg.RTDNAudience, s.cfg.RTDNServiceAccount
	}
	apps, err := s.Store.List(ctx)
	if err != nil {
		return st, err
	}
	st.AppsCount = len(apps)
	for _, a := range apps {
		if a.Enabled {
			st.EnabledAppsCount++
		}
	}
	return st, nil
}

// Errors from AuthenticateRTDN.
var (
	ErrRTDNUnconfigured = errors.New("the Play RTDN webhook is not configured: set BOOP_PLAY_RTDN_SERVICE_ACCOUNT (OIDC) or BOOP_PLAY_RTDN_TOKEN")
	ErrRTDNUnauthorized = errors.New("invalid or missing Play RTDN credentials")
)

// TokenHeader carries the shared-secret fallback token.
const TokenHeader = "X-Boop-Play-Token"

// AuthenticateRTDN accepts a Pub/Sub push request carrying a valid Google OIDC
// bearer token, or the shared secret token in the X-Boop-Play-Token header.
// It fails closed when neither method is configured. A ?token= query
// parameter is never accepted: secrets in URLs end up in proxy access logs.
func (s *Service) AuthenticateRTDN(r *http.Request) error {
	if s.Verifier == nil && s.cfg.RTDNToken == "" {
		return ErrRTDNUnconfigured
	}
	if supplied := r.Header.Get(TokenHeader); supplied != "" {
		if s.cfg.RTDNToken != "" && subtle.ConstantTimeCompare([]byte(auth.Hash(supplied)), []byte(auth.Hash(s.cfg.RTDNToken))) == 1 {
			return nil
		}
		return ErrRTDNUnauthorized
	}
	if bearer := auth.Bearer(r); bearer != "" && s.Verifier != nil {
		if _, err := s.Verifier.Verify(r.Context(), bearer); err != nil {
			s.log.Warn("play.rtdn_oidc_rejected", "error", err.Error())
			return ErrRTDNUnauthorized
		}
		return nil
	}
	return ErrRTDNUnauthorized
}

func (s *Service) appLock(id string) chan struct{} {
	s.mu.Lock()
	defer s.mu.Unlock()
	c := s.locks[id]
	if c == nil {
		c = make(chan struct{}, 1)
		s.locks[id] = c
	}
	return c
}

// tryLock takes the app's lock without waiting; false when a poll or a
// change already holds it.
func (s *Service) tryLock(id string) bool {
	select {
	case s.appLock(id) <- struct{}{}:
		return true
	default:
		return false
	}
}

// lock waits for the app's lock (an in-flight poll finishes first).
func (s *Service) lock(ctx context.Context, id string) error {
	select {
	case s.appLock(id) <- struct{}{}:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (s *Service) unlock(id string) { <-s.appLock(id) }

// UpdateApp changes an app while no poll runs for it, so a poll that loaded
// the old row cannot write state for the old package afterwards.
func (s *Service) UpdateApp(ctx context.Context, id string, in Input) (App, error) {
	if err := s.lock(ctx, id); err != nil {
		return App{}, err
	}
	defer s.unlock(id)
	return s.Store.Update(ctx, id, in)
}

// DeleteApp removes an app once no poll runs for it.
func (s *Service) DeleteApp(ctx context.Context, id string) error {
	if err := s.lock(ctx, id); err != nil {
		return err
	}
	defer s.unlock(id)
	return s.Store.Delete(ctx, id)
}

// beginPoll registers an in-flight poll; false once Wait has started.
func (s *Service) beginPoll() bool {
	s.pollMu.Lock()
	defer s.pollMu.Unlock()
	if s.closing {
		return false
	}
	s.polls.Add(1)
	return true
}

// Wait refuses new polls and blocks until every in-flight poll, including the
// deletion of any Play edit it opened, has finished (server shutdown).
func (s *Service) Wait() {
	s.pollMu.Lock()
	s.closing = true
	s.pollMu.Unlock()
	s.polls.Wait()
}
