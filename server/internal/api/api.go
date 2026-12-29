// Package api exposes the Boop HTTP API and wires it to the domain packages.
package api

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/chrisgreg/boop/server/internal/apns"
	"github.com/chrisgreg/boop/server/internal/auth"
	"github.com/chrisgreg/boop/server/internal/broker"
	"github.com/chrisgreg/boop/server/internal/config"
	"github.com/chrisgreg/boop/server/internal/delivery"
	"github.com/chrisgreg/boop/server/internal/devices"
	"github.com/chrisgreg/boop/server/internal/events"
	"github.com/chrisgreg/boop/server/internal/events/levels"
	"github.com/chrisgreg/boop/server/internal/events/redact"
	"github.com/chrisgreg/boop/server/internal/mcp"
	"github.com/chrisgreg/boop/server/internal/pairing"
	"github.com/chrisgreg/boop/server/internal/playconsole"
	"github.com/chrisgreg/boop/server/internal/projects"
	"github.com/chrisgreg/boop/server/internal/settings"
	"github.com/chrisgreg/boop/server/internal/silences"
	"github.com/chrisgreg/boop/server/internal/tagstyles"
)

// Version is the server version, overridden at build time via -ldflags.
var Version = "2.1.0"

// Server holds every dependency the handlers need.
type Server struct {
	Config     config.Config
	DB         *sql.DB
	Log        *slog.Logger
	Settings   *settings.Store
	Projects   *projects.Store
	Devices    *devices.Store
	Pairing    *pairing.Store
	Events     *events.Store
	Silences   *silences.Store
	Dispatcher *delivery.Dispatcher
	APNS       *apns.Client // nil when not configured
	APNSError  string       // why APNS is nil
	Admin      *auth.Admin  // web UI / admin API login; open when not enabled
	StartedAt  time.Time
	Web        http.Handler

	TagStyles *tagstyles.Store // defaults to tagstyles.New(DB)
	Broker    *broker.Broker   // live SSE fan-out; defaults to broker.New(64)
	// Play is the Google Play Console integration; defaults to a dormant one
	// built from Config.PlayConsole.
	Play *playconsole.Service
	// Clock returns the current time; nil means time.Now (tests override it).
	Clock func() time.Time
	// SSEKeepalive is the comment interval on /events/stream (default 25s).
	SSEKeepalive time.Duration
	// SSEWriteTimeout bounds each frame write + flush on /events/stream
	// (default 10s). A client that stops reading is dropped after it.
	SSEWriteTimeout time.Duration
}

func (s *Server) now() time.Time {
	if s.Clock != nil {
		return s.Clock()
	}
	return time.Now()
}

// Handler builds the router.
func (s *Server) Handler() http.Handler {
	if s.TagStyles == nil {
		s.TagStyles = tagstyles.New(s.DB)
	}
	if s.Broker == nil {
		s.Broker = broker.New(broker.DefaultMaxSubscribers)
	}
	if s.Play == nil {
		s.Play = playconsole.New(playconsole.Options{Config: s.Config.PlayConsole, DB: s.DB, Log: s.Log})
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", s.health)

	// Admin session.
	mux.HandleFunc("GET /api/v1/auth/me", s.authMe)
	mux.HandleFunc("POST /api/v1/auth/login", s.authLogin)
	mux.HandleFunc("POST /api/v1/auth/logout", s.authLogout)

	// Event ingestion: project API key.
	mux.Handle("POST /api/v1/events", s.projectAuth(s.createEvent))

	// Sentry SDK compatibility: point a Sentry DSN at Boop and existing Sentry
	// clients report here. The DSN public key is a Boop project API key; the
	// numeric project id in the path is ignored.
	mux.HandleFunc("POST /api/{project_id}/envelope/{$}", s.sentryEnvelope)

	// Reading events: device credential or the (unauthenticated) web UI.
	mux.Handle("GET /api/v1/events", s.readerAuth(s.listEvents))
	mux.Handle("GET /api/v1/events/{id}", s.readerAuth(s.getEvent))
	mux.Handle("GET /api/v1/events/{id}/deliveries", s.readerAuth(s.eventDeliveries))
	mux.Handle("GET /api/v1/events/stream", s.readerAuth(s.eventStream))
	mux.Handle("GET /api/v1/events/unread-count", s.readerAuth(s.unreadCount))
	mux.Handle("POST /api/v1/events/read-all", s.readerAuth(s.readAll))
	mux.Handle("POST /api/v1/events/{id}/read", s.readerAuth(s.markRead))
	mux.Handle("POST /api/v1/events/{id}/unread", s.readerAuth(s.markUnread))

	// User-level management shared by the web UI and a paired phone.
	mux.Handle("GET /api/v1/projects", s.readerAuth(s.listProjects))
	mux.Handle("GET /api/v1/projects/{id}", s.readerAuth(s.getProject))
	mux.Handle("PATCH /api/v1/projects/{id}", s.readerAuth(s.updateProject))
	mux.Handle("GET /api/v1/projects/{id}/logo", s.readerAuth(s.getProjectLogo))
	mux.Handle("PUT /api/v1/projects/{id}/logo", s.readerAuth(s.putProjectLogo))
	mux.Handle("DELETE /api/v1/projects/{id}/logo", s.readerAuth(s.deleteProjectLogo))
	mux.Handle("POST /api/v1/events/{id}/unsilence", s.readerAuth(s.unsilenceEvent))
	mux.Handle("GET /api/v1/silences/{id}", s.readerAuth(s.getSilence))
	mux.Handle("GET /api/v1/silences", s.readerAuth(s.listSilences))
	mux.Handle("POST /api/v1/silences", s.readerAuth(s.createSilence))
	mux.Handle("DELETE /api/v1/silences/{id}", s.readerAuth(s.deleteSilence))
	mux.Handle("GET /api/v1/preferences", s.readerAuth(s.getPreferences))
	mux.Handle("PATCH /api/v1/preferences", s.readerAuth(s.updatePreferences))
	mux.Handle("GET /api/v1/tag-styles", s.readerAuth(s.listTagStyles))
	mux.Handle("PUT /api/v1/tag-styles", s.readerAuth(s.upsertTagStyle))
	mux.Handle("DELETE /api/v1/tag-styles/{id}", s.readerAuth(s.deleteTagStyle))
	mux.Handle("GET /api/v1/tags", s.readerAuth(s.listTags))

	// Devices: the paired phone manages itself; the web UI lists/removes.
	mux.Handle("POST /api/v1/devices", s.deviceAuth(s.registerDevice))
	mux.Handle("PATCH /api/v1/devices/{id}", s.deviceOrAdmin(s.updateDevice))
	mux.Handle("DELETE /api/v1/devices/{id}", s.deviceOrAdmin(s.deleteDevice))
	mux.Handle("GET /api/v1/devices", s.adminAuth(s.listDevices))

	// Pairing.
	mux.Handle("POST /api/v1/pairing", s.adminAuth(s.createPairing))
	mux.Handle("GET /api/v1/pairing", s.adminAuth(s.listPairing))
	mux.Handle("DELETE /api/v1/pairing/{id}", s.adminAuth(s.revokePairing))
	mux.HandleFunc("POST /api/v1/pairing/exchange", s.exchangePairing)

	// Admin.
	mux.HandleFunc("GET /api/v1/projects/icons", s.projectIcons)
	mux.Handle("POST /api/v1/projects", s.adminAuth(s.createProject))
	mux.Handle("DELETE /api/v1/projects/{id}", s.adminAuth(s.deleteProject))
	mux.Handle("POST /api/v1/projects/{id}/rotate-key", s.adminAuth(s.rotateProjectKey))
	mux.Handle("GET /api/v1/status", s.adminAuth(s.status))
	mux.Handle("GET /api/v1/settings", s.adminAuth(s.getSettings))
	mux.Handle("PATCH /api/v1/settings", s.adminAuth(s.updateSettings))
	mux.Handle("POST /api/v1/test", s.adminAuth(s.testNotification))

	// Google Play Console integration.
	s.playRoutes(mux)

	// MCP (read-only) for AI agents: Streamable HTTP at /mcp.
	mux.Handle("/mcp", s.mcpAuth(mcp.Handler(mcp.NewServer(mcp.Stores{Projects: s.Projects, Events: s.Events}, Version), s.Log)))

	mux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) {
		writeError(w, http.StatusNotFound, "not_found", "no such endpoint")
	})
	if s.Web != nil {
		mux.Handle("/", s.Web)
	}
	return s.logging(mux)
}

// ---- middleware ----

type ctxKey int

const (
	ctxProject ctxKey = iota
	ctxDevice
)

func (s *Server) logging(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rw := &statusWriter{ResponseWriter: w, status: 200}
		next.ServeHTTP(rw, r)
		if strings.HasPrefix(r.URL.Path, "/api/") || r.URL.Path == "/health" {
			s.Log.Debug("http.request", "method", r.Method, "path", r.URL.Path, "status", rw.status, "ms", time.Since(start).Milliseconds())
		}
	})
}

type statusWriter struct {
	http.ResponseWriter
	status int
}

func (w *statusWriter) WriteHeader(code int) {
	w.status = code
	w.ResponseWriter.WriteHeader(code)
}

// Unwrap lets http.ResponseController reach the real writer (Flush, deadlines).
func (w *statusWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

// projectAuth requires a project API key.
func (s *Server) projectAuth(next http.HandlerFunc) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key := auth.Bearer(r)
		if key == "" {
			writeError(w, http.StatusUnauthorized, "unauthorized", "a project API key is required: Authorization: Bearer boop_proj_...")
			return
		}
		p, err := s.Projects.Authenticate(r.Context(), key)
		if err != nil {
			writeError(w, http.StatusUnauthorized, "unauthorized", "invalid project API key")
			return
		}
		next(w, r.WithContext(context.WithValue(r.Context(), ctxProject, p)))
	})
}

// deviceAuth requires a device credential.
func (s *Server) deviceAuth(next http.HandlerFunc) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cred := auth.Bearer(r)
		if cred == "" {
			writeError(w, http.StatusUnauthorized, "unauthorized", "a device credential is required")
			return
		}
		d, err := s.Devices.Authenticate(r.Context(), cred)
		if err != nil {
			writeError(w, http.StatusUnauthorized, "unauthorized", "invalid device credential")
			return
		}
		next(w, r.WithContext(context.WithValue(r.Context(), ctxDevice, d)))
	})
}

// readerAuth accepts either a valid device credential or no credential at all
// (the embedded web UI). Any other bearer token is rejected.
func (s *Server) readerAuth(next http.HandlerFunc) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cred := auth.Bearer(r)
		if cred == "" {
			if !s.Admin.Authorized(r) {
				writeError(w, http.StatusUnauthorized, "login_required", "sign in to the Boop web UI")
				return
			}
			next(w, r)
			return
		}
		d, err := s.Devices.Authenticate(r.Context(), cred)
		if err != nil {
			writeError(w, http.StatusUnauthorized, "unauthorized", "invalid device credential")
			return
		}
		next(w, r.WithContext(context.WithValue(r.Context(), ctxDevice, d)))
	})
}

// mcpAuth guards the MCP endpoint. It accepts the configured BOOP_MCP_TOKEN,
// a device credential, or an admin session/HTTP Basic login (or nothing when
// admin auth is off, like the rest of the read API). Project API keys are
// refused: they are write-only ingestion credentials.
func (s *Server) mcpAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if on, err := s.mcpEnabled(r.Context()); err != nil {
			s.fail(w, err)
			return
		} else if !on {
			writeError(w, http.StatusNotFound, "mcp_disabled", "the MCP endpoint is turned off in Settings")
			return
		}
		cred := auth.Bearer(r)
		switch {
		case cred == "":
			if !s.Admin.Authorized(r) {
				writeError(w, http.StatusUnauthorized, "unauthorized", "an MCP token (BOOP_MCP_TOKEN) or device credential is required: Authorization: Bearer ...")
				return
			}
		case s.Config.MCPToken != "" && auth.Equal(auth.Hash(cred), auth.Hash(s.Config.MCPToken)):
		case auth.HasPrefix(cred, auth.PrefixDevice):
			if _, err := s.Devices.Authenticate(r.Context(), cred); err != nil {
				writeError(w, http.StatusUnauthorized, "unauthorized", "invalid device credential")
				return
			}
		default:
			writeError(w, http.StatusUnauthorized, "unauthorized", "invalid MCP credential")
			return
		}
		next.ServeHTTP(w, r)
	})
}

// adminAuth serves the web UI and admin API. When BOOP_ADMIN_USER/PASSWORD are
// set, a session cookie (from /auth/login) or HTTP Basic credentials are
// required; otherwise it is open and expected to sit behind the operator's own
// proxy. Project and device credentials are explicitly refused so that a
// leaked client secret grants no admin rights.
func (s *Server) adminAuth(next http.HandlerFunc) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if cred := auth.Bearer(r); cred != "" {
			writeError(w, http.StatusForbidden, "forbidden", "project and device credentials cannot perform administrative actions")
			return
		}
		if !s.Admin.Authorized(r) {
			writeError(w, http.StatusUnauthorized, "login_required", "sign in to the Boop web UI")
			return
		}
		next(w, r)
	})
}

// ---- admin session ----

func (s *Server) authMe(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"auth_required": s.Admin.Enabled(), "authenticated": s.Admin.Authorized(r)})
}

func (s *Server) authLogin(w http.ResponseWriter, r *http.Request) {
	if !s.Admin.Enabled() {
		writeJSON(w, http.StatusOK, map[string]any{"auth_required": false, "authenticated": true})
		return
	}
	var in struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	tok, ok := s.Admin.Login(in.Username, in.Password)
	if !ok {
		// Slow down guessing a little; there is one account and no lockout.
		time.Sleep(400 * time.Millisecond)
		s.Log.Warn("auth.login_failed", "remote", r.RemoteAddr)
		writeError(w, http.StatusUnauthorized, "bad_credentials", "wrong username or password")
		return
	}
	s.Admin.SetCookie(w, r, tok)
	s.Log.Info("auth.login", "remote", r.RemoteAddr)
	writeJSON(w, http.StatusOK, map[string]any{"auth_required": true, "authenticated": true})
}

func (s *Server) authLogout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(auth.SessionCookie); err == nil {
		s.Admin.Logout(c.Value)
	}
	s.Admin.ClearCookie(w, r)
	w.WriteHeader(http.StatusNoContent)
}

// deviceOrAdmin allows a device to act on itself, or the web UI on anything.
func (s *Server) deviceOrAdmin(next http.HandlerFunc) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cred := auth.Bearer(r)
		if cred == "" {
			if !s.Admin.Authorized(r) {
				writeError(w, http.StatusUnauthorized, "login_required", "sign in to the Boop web UI")
				return
			}
			next(w, r)
			return
		}
		d, err := s.Devices.Authenticate(r.Context(), cred)
		if err != nil {
			writeError(w, http.StatusUnauthorized, "unauthorized", "invalid device credential")
			return
		}
		if d.ID != r.PathValue("id") {
			writeError(w, http.StatusForbidden, "forbidden", "a device may only modify itself")
			return
		}
		next(w, r.WithContext(context.WithValue(r.Context(), ctxDevice, d)))
	})
}

// ---- helpers ----

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

type apiError struct {
	Error   string `json:"error"`
	Message string `json:"message"`
}

func writeError(w http.ResponseWriter, status int, code, msg string) {
	writeJSON(w, status, apiError{Error: code, Message: msg})
}

func readJSON(w http.ResponseWriter, r *http.Request, v any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	b, err := io.ReadAll(r.Body)
	if err != nil {
		writeError(w, http.StatusRequestEntityTooLarge, "too_large", "request body must be 1 MB or smaller")
		return false
	}
	if len(strings.TrimSpace(string(b))) == 0 {
		if optionalBody(r) {
			return true
		}
		writeError(w, http.StatusBadRequest, "invalid_json", "request body must be a JSON object")
		return false
	}
	if err := json.Unmarshal(b, v); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", "request body is not valid JSON: "+err.Error())
		return false
	}
	return true
}

type optionalBodyKey struct{}

// withOptionalBody marks r so readJSON accepts an empty body (leaving v zero).
func withOptionalBody(r *http.Request) *http.Request {
	return r.WithContext(context.WithValue(r.Context(), optionalBodyKey{}, true))
}

func optionalBody(r *http.Request) bool {
	v, _ := r.Context().Value(optionalBodyKey{}).(bool)
	return v
}

// fail maps domain errors to HTTP responses.
func (s *Server) fail(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, projects.ErrLogoTooLarge):
		writeError(w, http.StatusRequestEntityTooLarge, "too_large", err.Error())
	case errors.Is(err, projects.ErrNoLogo):
		writeError(w, http.StatusNotFound, "not_found", err.Error())
	case errors.Is(err, projects.ErrNotFound), errors.Is(err, events.ErrNotFound), errors.Is(err, devices.ErrNotFound), errors.Is(err, pairing.ErrNotFound), errors.Is(err, silences.ErrNotFound):
		writeError(w, http.StatusNotFound, "not_found", err.Error())
	case errors.Is(err, tagstyles.ErrNotFound):
		writeError(w, http.StatusNotFound, "not_found", err.Error())
	case errors.Is(err, projects.ErrInvalid), errors.Is(err, events.ErrInvalid), errors.Is(err, devices.ErrInvalid), errors.Is(err, silences.ErrInvalid),
		errors.Is(err, settings.ErrInvalid), errors.Is(err, tagstyles.ErrInvalid):
		writeError(w, http.StatusUnprocessableEntity, "invalid", err.Error())
	case errors.Is(err, pairing.ErrInvalidToken):
		writeError(w, http.StatusUnauthorized, "invalid_pairing_token", err.Error())
	default:
		s.Log.Error("http.error", "error", err.Error())
		writeError(w, http.StatusInternalServerError, "internal", "something went wrong")
	}
}

func (s *Server) redactor(ctx context.Context) *redact.Redactor {
	extra, err := s.Settings.GetList(ctx, settings.KeyRedactKeys)
	if err != nil {
		s.Log.Error("settings.read_failed", "error", err.Error())
	}
	return redact.New(extra...)
}

// ---- health & status ----

func (s *Server) health(w http.ResponseWriter, r *http.Request) {
	if err := s.DB.PingContext(r.Context()); err != nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"status": "degraded", "database": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

type statusResponse struct {
	Version        string             `json:"version"`
	Server         string             `json:"server"`
	Database       string             `json:"database"`
	DatabasePath   string             `json:"database_path"`
	BaseURL        string             `json:"base_url"`
	UptimeSeconds  int64              `json:"uptime_seconds"`
	APNS           apnsStatus         `json:"apns"`
	Devices        int                `json:"devices"`
	PushableDevice int                `json:"pushable_devices"`
	Projects       int                `json:"projects"`
	Events         int                `json:"events"`
	LastPush       *delivery.Delivery `json:"last_push"`
	RetentionDays  int                `json:"retention_days"`
	SetupCompleted bool               `json:"setup_completed"`
	AdminAuth      bool               `json:"admin_auth"`
}

type apnsStatus struct {
	Configured  bool     `json:"configured"`
	Error       string   `json:"error,omitempty"`
	Missing     []string `json:"missing,omitempty"`
	TeamID      string   `json:"team_id,omitempty"`
	KeyID       string   `json:"key_id,omitempty"`
	BundleID    string   `json:"bundle_id,omitempty"`
	Environment string   `json:"environment"`
}

func (s *Server) status(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	resp := statusResponse{Version: Version, Server: "ok", Database: "ok", DatabasePath: s.Config.DatabasePath, BaseURL: s.baseURL(r), UptimeSeconds: int64(time.Since(s.StartedAt).Seconds()), AdminAuth: s.Admin.Enabled()}
	if err := s.DB.PingContext(ctx); err != nil {
		resp.Database = err.Error()
	}
	resp.APNS = apnsStatus{Configured: s.APNS != nil, Error: s.APNSError, Missing: s.Config.APNS.Missing(),
		TeamID: s.Config.APNS.TeamID, KeyID: s.Config.APNS.KeyID, BundleID: s.Config.APNS.BundleID, Environment: s.Config.APNS.Environment}
	devs, err := s.Devices.List(ctx)
	if err != nil {
		s.fail(w, err)
		return
	}
	resp.Devices = len(devs)
	for _, d := range devs {
		if d.HasToken {
			resp.PushableDevice++
		}
	}
	if resp.Projects, err = s.Projects.Count(ctx); err != nil {
		s.fail(w, err)
		return
	}
	if resp.Events, err = s.Events.Count(ctx); err != nil {
		s.fail(w, err)
		return
	}
	if resp.LastPush, err = s.Dispatcher.Last(ctx); err != nil {
		s.fail(w, err)
		return
	}
	if resp.RetentionDays, err = s.Settings.GetInt(ctx, settings.KeyRetentionDays, s.Config.RetentionDays); err != nil {
		s.fail(w, err)
		return
	}
	if resp.SetupCompleted, err = s.Settings.GetBool(ctx, settings.KeySetupCompleted); err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

// baseURL is the configured public URL, or the request's origin as a fallback.
func (s *Server) baseURL(r *http.Request) string {
	if s.Config.BaseURL != "" {
		return s.Config.BaseURL
	}
	scheme := "http"
	if r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https") {
		scheme = "https"
	}
	host := r.Header.Get("X-Forwarded-Host")
	if host == "" {
		host = r.Host
	}
	return scheme + "://" + host
}

// ---- settings ----

type settingsResponse struct {
	RetentionDays  int      `json:"retention_days"`
	RedactKeys     []string `json:"redact_keys"`
	DefaultRedact  []string `json:"default_redact_keys"`
	SetupCompleted bool     `json:"setup_completed"`
	MCPEnabled     bool     `json:"mcp_enabled"`
	// MCPTokenSet reports whether BOOP_MCP_TOKEN is configured (never the token itself).
	MCPTokenSet bool `json:"mcp_token_set"`
	// The user preferences (also on /api/v1/preferences) are included for the web UI.
	settings.Preferences
}

type settingsInput struct {
	RetentionDays  *int      `json:"retention_days"`
	RedactKeys     *[]string `json:"redact_keys"`
	SetupCompleted *bool     `json:"setup_completed"`
	MCPEnabled     *bool     `json:"mcp_enabled"`
	settings.PreferencesInput
}

// mcpEnabled reads the MCP switch; it defaults to on.
func (s *Server) mcpEnabled(ctx context.Context) (bool, error) {
	v, err := s.Settings.Get(ctx, settings.KeyMCPEnabled, "true")
	return v != "false" && v != "0", err
}

func (s *Server) readSettings(ctx context.Context) (settingsResponse, error) {
	var out settingsResponse
	var err error
	if out.RetentionDays, err = s.Settings.GetInt(ctx, settings.KeyRetentionDays, s.Config.RetentionDays); err != nil {
		return out, err
	}
	if out.RedactKeys, err = s.Settings.GetList(ctx, settings.KeyRedactKeys); err != nil {
		return out, err
	}
	if out.RedactKeys == nil {
		out.RedactKeys = []string{}
	}
	out.DefaultRedact = redact.DefaultKeys
	if out.SetupCompleted, err = s.Settings.GetBool(ctx, settings.KeySetupCompleted); err != nil {
		return out, err
	}
	out.MCPTokenSet = s.Config.MCPToken != ""
	if out.MCPEnabled, err = s.mcpEnabled(ctx); err != nil {
		return out, err
	}
	out.Preferences, err = s.Settings.Preferences(ctx)
	return out, err
}

func (s *Server) getSettings(w http.ResponseWriter, r *http.Request) {
	out, err := s.readSettings(r.Context())
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) updateSettings(w http.ResponseWriter, r *http.Request) {
	var in settingsInput
	if !readJSON(w, r, &in) {
		return
	}
	ctx := r.Context()
	// Validate preferences before writing anything so a bad value is not a partial update.
	if _, err := settings.NormalizePreferences(in.PreferencesInput); err != nil {
		s.fail(w, err)
		return
	}
	if in.RetentionDays != nil {
		if *in.RetentionDays < 0 || *in.RetentionDays > 3650 {
			writeError(w, http.StatusUnprocessableEntity, "invalid", "retention_days must be between 0 (unlimited) and 3650")
			return
		}
		if err := s.Settings.Set(ctx, settings.KeyRetentionDays, strconv.Itoa(*in.RetentionDays)); err != nil {
			s.fail(w, err)
			return
		}
	}
	if in.RedactKeys != nil {
		var clean []string
		for _, k := range *in.RedactKeys {
			if k = strings.TrimSpace(k); k != "" {
				if strings.Contains(k, ",") {
					writeError(w, http.StatusUnprocessableEntity, "invalid", "redact_keys entries may not contain commas")
					return
				}
				clean = append(clean, k)
			}
		}
		if err := s.Settings.Set(ctx, settings.KeyRedactKeys, strings.Join(clean, ",")); err != nil {
			s.fail(w, err)
			return
		}
	}
	if in.SetupCompleted != nil {
		if err := s.Settings.Set(ctx, settings.KeySetupCompleted, strconv.FormatBool(*in.SetupCompleted)); err != nil {
			s.fail(w, err)
			return
		}
	}
	if in.MCPEnabled != nil {
		if err := s.Settings.Set(ctx, settings.KeyMCPEnabled, strconv.FormatBool(*in.MCPEnabled)); err != nil {
			s.fail(w, err)
			return
		}
		s.Log.Info("settings.mcp", "enabled", *in.MCPEnabled)
	}
	if !in.PreferencesInput.Empty() {
		prefs, err := s.Settings.UpdatePreferences(ctx, in.PreferencesInput)
		if err != nil {
			s.fail(w, err)
			return
		}
		s.Broker.Publish(broker.PreferencesChanged, prefs)
	}
	out, err := s.readSettings(ctx)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// ---- events ----

// eventCreated is the ingestion response: the stored event plus whether it
// was a repeat of an earlier de-duplication key.
type eventCreated struct {
	events.Event
	Deduplicated bool `json:"deduplicated"`
}

// IdempotencyKeyHeader opts a native event into de-duplication.
const IdempotencyKeyHeader = "Idempotency-Key"

// createEventRequest is the native ingestion body: the event plus the
// optional "dedupe" switch.
type createEventRequest struct {
	events.Input
	// Dedupe makes a repeated external_id (or Idempotency-Key) return the
	// stored event instead of a new one. Off by default: v1.3 senders may
	// reuse external_id as a reference and expect a new event every time.
	Dedupe bool `json:"dedupe"`
}

// nativeDedupeKey returns the de-duplication key a native request asked for,
// "" when it did not opt in. The Idempotency-Key header wins over external_id.
func nativeDedupeKey(r *http.Request, req createEventRequest) (string, error) {
	if k := strings.TrimSpace(r.Header.Get(IdempotencyKeyHeader)); k != "" {
		if len(k) > 200 {
			return "", fmt.Errorf("%w: %s must be 200 characters or fewer", events.ErrInvalid, IdempotencyKeyHeader)
		}
		return "idem:" + k, nil
	}
	if !req.Dedupe {
		return "", nil
	}
	ext := strings.TrimSpace(req.ExternalID)
	if ext == "" {
		return "", fmt.Errorf("%w: dedupe needs an external_id or an %s header", events.ErrInvalid, IdempotencyKeyHeader)
	}
	return "ext:" + ext, nil
}

func (s *Server) createEvent(w http.ResponseWriter, r *http.Request) {
	p := r.Context().Value(ctxProject).(projects.Project)
	var req createEventRequest
	if !readJSON(w, r, &req) {
		return
	}
	key, err := nativeDedupeKey(r, req)
	if err != nil {
		s.fail(w, err)
		return
	}
	in := req.Input
	in.DedupeKey = key
	e, dup, err := s.ingest(r.Context(), p, in, "api")
	if err != nil {
		s.fail(w, err)
		return
	}
	status := http.StatusCreated
	if dup {
		status = http.StatusOK
	}
	writeJSON(w, status, eventCreated{Event: e, Deduplicated: dup})
}

// ingest stores an event and pushes it unless something suppresses it. A
// repeated de-duplication key returns the stored event with dup set and does
// nothing else.
//
// Suppression order: silence rule, project notify/min_level, quiet hours,
// fingerprint cooldown. The reason is recorded on the event. Everything after
// the insert commits ignores ctx cancellation, and the push itself runs on the
// dispatcher worker: the event is stored with delivery_pending = 1, so even a
// restart before the push resumes it on the next start.
func (s *Server) ingest(ctx context.Context, p projects.Project, in events.Input, via string) (events.Event, bool, error) {
	e, dup, err := s.Events.CreateOrGet(ctx, p.ID, in, s.redactor(ctx))
	if err != nil {
		return e, false, err
	}
	if dup {
		s.Log.Info("event.deduplicated", "event_id", e.ID, "project_id", p.ID, "external_id", e.ExternalID, "via", via)
		if e.DeliveryPending {
			dctx := context.WithoutCancel(ctx)
			e = s.Dispatcher.Dispatch(dctx, e, p, s.now())
		}
		return e, true, nil
	}
	ctx = context.WithoutCancel(ctx)
	s.Log.Info("event.created", "event_id", e.ID, "project_id", p.ID, "event_level", e.Level, "via", via)
	e = s.Dispatcher.Dispatch(ctx, e, p, s.now())
	s.publishEvent(ctx, broker.EventCreated, e)
	return e, false, nil
}

// publishEvent broadcasts an event change with the current unread total.
func (s *Server) publishEvent(ctx context.Context, typ string, e events.Event) {
	n, _, err := s.Events.UnreadCount(ctx)
	if err != nil {
		s.Log.Error("events.unread_count_failed", "error", err.Error())
	}
	s.Broker.Publish(typ, map[string]any{"event": e, "unread_count": n})
}

func (s *Server) listEvents(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	f := events.Filter{ProjectID: q.Get("project"), Level: q.Get("level"), Source: q.Get("source"), Fingerprint: q.Get("fingerprint"), GroupKey: q.Get("group_key"), Before: q.Get("before"),
		Since: q.Get("since"), Until: q.Get("until"), Grouped: q.Get("grouped") == "true" || q.Get("grouped") == "1",
		Query: q.Get("q"), Type: q.Get("type")}
	for _, t := range q["tag"] {
		if k, _, _ := strings.Cut(t, "="); strings.TrimSpace(k) == "" {
			writeError(w, http.StatusUnprocessableEntity, "invalid", "tag must be key or key=value")
			return
		}
		f.Tags = append(f.Tags, t)
	}
	if v := q.Get("unread"); v != "" {
		b := v == "true" || v == "1"
		f.Unread = &b
	}
	var err error
	if f.Level, err = events.ParseLevels(f.Level); err != nil {
		s.fail(w, err)
		return
	}
	if v := q.Get("silenced"); v != "" {
		b := v == "true" || v == "1"
		f.Silenced = &b
	}
	if l := q.Get("limit"); l != "" {
		n, err := strconv.Atoi(l)
		if err != nil || n <= 0 {
			writeError(w, http.StatusUnprocessableEntity, "invalid", "limit must be a positive integer")
			return
		}
		f.Limit = n
	}
	page, err := s.Events.List(r.Context(), f)
	if err != nil {
		s.fail(w, err)
		return
	}
	if page.UnreadCount, _, err = s.Events.UnreadCount(r.Context()); err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, page)
}

func (s *Server) getEvent(w http.ResponseWriter, r *http.Request) {
	e, err := s.Events.Get(r.Context(), r.PathValue("id"))
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, e)
}

func (s *Server) eventDeliveries(w http.ResponseWriter, r *http.Request) {
	if _, err := s.Events.Get(r.Context(), r.PathValue("id")); err != nil {
		s.fail(w, err)
		return
	}
	d, err := s.Dispatcher.ForEvent(r.Context(), r.PathValue("id"))
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"deliveries": d})
}

// applySilence marks e as silenced when an active rule matches and reports whether it did.
func (s *Server) applySilence(ctx context.Context, e *events.Event, now time.Time) bool {
	return s.Dispatcher.ApplySilence(ctx, e, now)
}

// ---- silences ----

// unsilenceEvent clears the flag and pushes the event now.
func (s *Server) unsilenceEvent(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	e, err := s.Events.Get(ctx, r.PathValue("id"))
	if err != nil {
		s.fail(w, err)
		return
	}
	if !e.Silenced {
		writeError(w, http.StatusUnprocessableEntity, "not_silenced", "this event was not silenced")
		return
	}
	p, err := s.Projects.Get(ctx, e.ProjectID)
	if err != nil {
		s.fail(w, err)
		return
	}
	if err := s.Events.ClearSilence(ctx, e.ID); err != nil {
		s.fail(w, err)
		return
	}
	e.SilenceID, e.Silenced = "", false
	if e.SuppressedReason == events.SuppressedSilence {
		e.SuppressedReason = ""
	}
	s.publishEvent(ctx, broker.EventUpdated, e)
	dl := s.Dispatcher.Deliver(ctx, e, p)
	if dl == nil {
		dl = []delivery.Delivery{}
	}
	s.Log.Info("event.unsilenced", "event_id", e.ID)
	writeJSON(w, http.StatusOK, map[string]any{"event": e, "deliveries": dl})
}

func (s *Server) getSilence(w http.ResponseWriter, r *http.Request) {
	sil, err := s.Silences.Get(r.Context(), r.PathValue("id"))
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, sil)
}

func (s *Server) listSilences(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query().Get("include_expired")
	list, err := s.Silences.ListAt(r.Context(), q == "true" || q == "1", s.now())
	if err != nil {
		s.fail(w, err)
		return
	}
	n, err := s.Events.CountSilenced(r.Context())
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"silences": list, "fields": silences.Fields, "match_modes": silences.MatchModes, "silenced_events": n})
}

func (s *Server) createSilence(w http.ResponseWriter, r *http.Request) {
	var in silences.Input
	if !readJSON(w, r, &in) {
		return
	}
	sil, err := s.Silences.CreateAt(r.Context(), in, s.now())
	if err != nil {
		s.fail(w, err)
		return
	}
	s.Log.Info("silence.created", "silence_id", sil.ID, "field", sil.Field, "expires_at", sil.ExpiresAt)
	s.Broker.Publish(broker.SilenceChanged, map[string]any{"action": "created", "silence": sil})
	writeJSON(w, http.StatusCreated, sil)
}

func (s *Server) deleteSilence(w http.ResponseWriter, r *http.Request) {
	if err := s.Silences.Delete(r.Context(), r.PathValue("id")); err != nil {
		s.fail(w, err)
		return
	}
	s.Log.Info("silence.deleted", "silence_id", r.PathValue("id"))
	s.Broker.Publish(broker.SilenceChanged, map[string]any{"action": "deleted", "id": r.PathValue("id")})
	w.WriteHeader(http.StatusNoContent)
}

// ---- projects ----

func (s *Server) projectIcons(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"shapes": projects.IconShapes, "colors": projects.IconColors})
}

func (s *Server) listProjects(w http.ResponseWriter, r *http.Request) {
	ps, err := s.Projects.List(r.Context())
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"projects": ps})
}

type projectCreated struct {
	projects.Project
	APIKey string `json:"api_key"`
}

func (s *Server) createProject(w http.ResponseWriter, r *http.Request) {
	var in projects.Input
	if !readJSON(w, r, &in) {
		return
	}
	p, key, err := s.Projects.Create(r.Context(), in)
	if err != nil {
		s.fail(w, err)
		return
	}
	s.Log.Info("project.created", "project_id", p.ID, "slug", p.Slug)
	s.Broker.Publish(broker.ProjectChanged, map[string]any{"action": "created", "project": p})
	writeJSON(w, http.StatusCreated, projectCreated{Project: p, APIKey: key})
}

func (s *Server) getProject(w http.ResponseWriter, r *http.Request) {
	p, err := s.Projects.Get(r.Context(), r.PathValue("id"))
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, p)
}

func (s *Server) updateProject(w http.ResponseWriter, r *http.Request) {
	var in projects.Input
	if !readJSON(w, r, &in) {
		return
	}
	p, err := s.Projects.Update(r.Context(), r.PathValue("id"), in)
	if err != nil {
		s.fail(w, err)
		return
	}
	s.Broker.Publish(broker.ProjectChanged, map[string]any{"action": "updated", "project": p})
	writeJSON(w, http.StatusOK, p)
}

// putProjectLogo stores the raw request body as the project's logo.
func (s *Server) putProjectLogo(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, projects.MaxLogoBytes))
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			s.fail(w, projects.ErrLogoTooLarge)
			return
		}
		writeError(w, http.StatusBadRequest, "bad_body", "could not read the request body")
		return
	}
	p, err := s.Projects.SetLogo(r.Context(), r.PathValue("id"), body)
	if err != nil {
		s.fail(w, err)
		return
	}
	s.Log.Info("project.logo_set", "project_id", p.ID, "logo_version", p.LogoVersion)
	s.Broker.Publish(broker.ProjectChanged, map[string]any{"action": "updated", "project": p})
	writeJSON(w, http.StatusOK, p)
}

func (s *Server) deleteProjectLogo(w http.ResponseWriter, r *http.Request) {
	p, err := s.Projects.DeleteLogo(r.Context(), r.PathValue("id"))
	if err != nil {
		s.fail(w, err)
		return
	}
	s.Log.Info("project.logo_removed", "project_id", p.ID)
	s.Broker.Publish(broker.ProjectChanged, map[string]any{"action": "updated", "project": p})
	writeJSON(w, http.StatusOK, p)
}

// getProjectLogo serves the logo bytes. A request with ?v=<version> names
// one immutable version and may be cached for good.
func (s *Server) getProjectLogo(w http.ResponseWriter, r *http.Request) {
	l, err := s.Projects.GetLogo(r.Context(), r.PathValue("id"))
	if err != nil {
		s.fail(w, err)
		return
	}
	h := w.Header()
	etag := `"` + l.Version + `"`
	h.Set("ETag", etag)
	h.Set("X-Content-Type-Options", "nosniff")
	if v := r.URL.Query().Get("v"); v != "" && v == l.Version {
		h.Set("Cache-Control", "private, max-age=31536000, immutable")
	} else {
		h.Set("Cache-Control", "private, no-cache")
	}
	if match := r.Header.Get("If-None-Match"); match == etag {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	h.Set("Content-Type", l.ContentType)
	h.Set("Content-Length", strconv.Itoa(len(l.Data)))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(l.Data)
}

func (s *Server) deleteProject(w http.ResponseWriter, r *http.Request) {
	if err := s.Projects.Delete(r.Context(), r.PathValue("id")); err != nil {
		s.fail(w, err)
		return
	}
	s.Log.Info("project.deleted", "project_id", r.PathValue("id"))
	s.Broker.Publish(broker.ProjectChanged, map[string]any{"action": "deleted", "id": r.PathValue("id")})
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) rotateProjectKey(w http.ResponseWriter, r *http.Request) {
	key, err := s.Projects.RotateKey(r.Context(), r.PathValue("id"))
	if err != nil {
		s.fail(w, err)
		return
	}
	p, err := s.Projects.Get(r.Context(), r.PathValue("id"))
	if err != nil {
		s.fail(w, err)
		return
	}
	s.Log.Info("project.key_rotated", "project_id", p.ID)
	writeJSON(w, http.StatusOK, projectCreated{Project: p, APIKey: key})
}

// ---- devices ----

func (s *Server) registerDevice(w http.ResponseWriter, r *http.Request) {
	d := r.Context().Value(ctxDevice).(devices.Device)
	var in devices.Registration
	if !readJSON(w, r, &in) {
		return
	}
	d, err := s.Devices.Register(r.Context(), d.ID, in)
	if err != nil {
		s.fail(w, err)
		return
	}
	s.Log.Info("device.registered", "device_id", d.ID, "push_registered", d.HasToken)
	writeJSON(w, http.StatusOK, d)
}

func (s *Server) updateDevice(w http.ResponseWriter, r *http.Request) {
	var in devices.Registration
	if !readJSON(w, r, &in) {
		return
	}
	d, err := s.Devices.Register(r.Context(), r.PathValue("id"), in)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, d)
}

func (s *Server) deleteDevice(w http.ResponseWriter, r *http.Request) {
	if err := s.Devices.Delete(r.Context(), r.PathValue("id")); err != nil {
		s.fail(w, err)
		return
	}
	s.Log.Info("device.removed", "device_id", r.PathValue("id"))
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) listDevices(w http.ResponseWriter, r *http.Request) {
	ds, err := s.Devices.List(r.Context())
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"devices": ds})
}

// ---- pairing ----

type pairingCreated struct {
	pairing.Token
	QR pairing.QRPayload `json:"qr"`
}

func (s *Server) createPairing(w http.ResponseWriter, r *http.Request) {
	t, err := s.Pairing.Create(r.Context())
	if err != nil {
		s.fail(w, err)
		return
	}
	s.Log.Info("pairing.created", "pairing_id", t.ID)
	writeJSON(w, http.StatusCreated, pairingCreated{Token: t, QR: pairing.QRPayload{Version: 1, Server: s.baseURL(r), Token: t.Raw}})
}

func (s *Server) listPairing(w http.ResponseWriter, r *http.Request) {
	ts, err := s.Pairing.Pending(r.Context())
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"pairing_tokens": ts})
}

func (s *Server) revokePairing(w http.ResponseWriter, r *http.Request) {
	if err := s.Pairing.Revoke(r.Context(), r.PathValue("id")); err != nil {
		s.fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) exchangePairing(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Token    string `json:"token"`
		Name     string `json:"name"`
		Platform string `json:"platform"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	res, err := s.Pairing.Exchange(r.Context(), in.Token, in.Name, in.Platform)
	if err != nil {
		s.fail(w, err)
		return
	}
	s.Log.Info("pairing.completed", "device_id", res.Device.ID)
	writeJSON(w, http.StatusCreated, res)
}

// ---- test notification ----

func (s *Server) testNotification(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	var in struct {
		ProjectID string `json:"project_id"`
	}
	if r.ContentLength != 0 {
		if !readJSON(w, r, &in) {
			return
		}
	}
	var p projects.Project
	var err error
	if in.ProjectID != "" {
		p, err = s.Projects.Get(ctx, in.ProjectID)
	} else {
		p, err = s.Projects.First(ctx)
		if errors.Is(err, projects.ErrNotFound) {
			writeError(w, http.StatusUnprocessableEntity, "no_project", "create a project before sending a test notification")
			return
		}
	}
	if err != nil {
		s.fail(w, err)
		return
	}
	e, err := s.Events.Create(ctx, p.ID, events.Input{
		Title: "Test boop", Body: "If you can read this on your phone, Boop is working.", Level: levels.Success, Source: "boop",
		Data: json.RawMessage(`{"test":true}`),
	}, s.redactor(ctx))
	if err != nil {
		s.fail(w, err)
		return
	}
	// Stored with delivery_pending = 1: finish the push even if the client goes away.
	ctx = context.WithoutCancel(ctx)
	s.Log.Info("event.created", "event_id", e.ID, "project_id", p.ID, "event_level", e.Level, "test", true)
	var dl []delivery.Delivery
	if !s.applySilence(ctx, &e, s.now()) {
		dl = s.Dispatcher.Deliver(ctx, e, p)
	}
	s.publishEvent(ctx, broker.EventCreated, e)
	if dl == nil {
		dl = []delivery.Delivery{}
	}
	writeJSON(w, http.StatusCreated, map[string]any{"event": e, "deliveries": dl, "apns_configured": s.APNS != nil})
}

// ---- read state ----

func (s *Server) markRead(w http.ResponseWriter, r *http.Request) {
	e, err := s.Events.MarkRead(r.Context(), r.PathValue("id"), s.now())
	s.readStateResponse(w, r, e, err)
}

func (s *Server) markUnread(w http.ResponseWriter, r *http.Request) {
	e, err := s.Events.MarkUnread(r.Context(), r.PathValue("id"))
	s.readStateResponse(w, r, e, err)
}

func (s *Server) readStateResponse(w http.ResponseWriter, r *http.Request, e events.Event, err error) {
	if err != nil {
		s.fail(w, err)
		return
	}
	n, _, err := s.Events.UnreadCount(r.Context())
	if err != nil {
		s.fail(w, err)
		return
	}
	s.Broker.Publish(broker.EventUpdated, map[string]any{"event": e, "unread_count": n})
	writeJSON(w, http.StatusOK, map[string]any{"event": e, "unread_count": n})
}

func (s *Server) readAll(w http.ResponseWriter, r *http.Request) {
	var f events.ReadAllFilter
	if !readJSON(w, withOptionalBody(r), &f) {
		return
	}
	updated, err := s.Events.ReadAll(r.Context(), f, s.now())
	if err != nil {
		s.fail(w, err)
		return
	}
	n, _, err := s.Events.UnreadCount(r.Context())
	if err != nil {
		s.fail(w, err)
		return
	}
	out := map[string]any{"updated": updated, "unread_count": n}
	s.Broker.Publish(broker.EventsReadAll, out)
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) unreadCount(w http.ResponseWriter, r *http.Request) {
	n, by, err := s.Events.UnreadCount(r.Context())
	if err != nil {
		s.fail(w, err)
		return
	}
	byLevel, err := s.Events.UnreadByLevel(r.Context())
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"unread_count": n, "by_project": by, "by_level": byLevel})
}

// ---- preferences ----

func (s *Server) getPreferences(w http.ResponseWriter, r *http.Request) {
	p, err := s.Settings.Preferences(r.Context())
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, p)
}

func (s *Server) updatePreferences(w http.ResponseWriter, r *http.Request) {
	var in settings.PreferencesInput
	if !readJSON(w, r, &in) {
		return
	}
	p, err := s.Settings.UpdatePreferences(r.Context(), in)
	if err != nil {
		s.fail(w, err)
		return
	}
	s.Log.Info("preferences.updated", "quiet_hours", p.QuietHours.Enabled, "default_cooldown_seconds", p.DefaultCooldownSeconds)
	s.Broker.Publish(broker.PreferencesChanged, p)
	writeJSON(w, http.StatusOK, p)
}

// ---- tags & tag styles ----

// Bounds for GET /api/v1/tags.
const (
	tagScanEvents = 500
	tagMaxPairs   = 200
)

func (s *Server) listTags(w http.ResponseWriter, r *http.Request) {
	tags, err := s.Events.RecentTags(r.Context(), tagScanEvents, tagMaxPairs)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"tags": tags})
}

func (s *Server) listTagStyles(w http.ResponseWriter, r *http.Request) {
	list, err := s.TagStyles.List(r.Context())
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"tag_styles": list})
}

func (s *Server) upsertTagStyle(w http.ResponseWriter, r *http.Request) {
	var in tagstyles.Input
	if !readJSON(w, r, &in) {
		return
	}
	st, created, err := s.TagStyles.Upsert(r.Context(), in)
	if err != nil {
		s.fail(w, err)
		return
	}
	status := http.StatusOK
	if created {
		status = http.StatusCreated
	}
	writeJSON(w, status, st)
}

func (s *Server) deleteTagStyle(w http.ResponseWriter, r *http.Request) {
	if err := s.TagStyles.Delete(r.Context(), r.PathValue("id")); err != nil {
		s.fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// ---- live stream ----

// eventStream is a Server-Sent Events feed of changes (see package broker for
// the message types). Each message is "id: n / event: <type> / data: <json>".
func (s *Server) eventStream(w http.ResponseWriter, r *http.Request) {
	ch, cancel, ok := s.Broker.Subscribe()
	if !ok {
		writeError(w, http.StatusServiceUnavailable, "too_many_streams", "too many live streams are open; try again later")
		return
	}
	defer cancel()
	rc := http.NewResponseController(w)
	// The server's ReadTimeout would otherwise cut a long-lived stream. The
	// write deadline is not cleared for good: every frame gets its own, so a
	// stalled client cannot hold a goroutine and a broker slot forever.
	_ = rc.SetReadDeadline(time.Time{})
	writeTimeout := s.SSEWriteTimeout
	if writeTimeout <= 0 {
		writeTimeout = 10 * time.Second
	}
	frame := func(write func() error) bool {
		if err := rc.SetWriteDeadline(time.Now().Add(writeTimeout)); err != nil {
			return false
		}
		if err := write(); err != nil {
			return false
		}
		if err := rc.Flush(); err != nil {
			return false
		}
		// Clear the deadline while idle between frames; otherwise an expired
		// deadline from the previous frame kills the next keepalive write.
		return rc.SetWriteDeadline(time.Time{}) == nil
	}
	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-cache")
	h.Set("Connection", "keep-alive")
	h.Set("X-Accel-Buffering", "no")
	if !frame(func() error {
		w.WriteHeader(http.StatusOK)
		_, err := io.WriteString(w, "retry: 5000\n: connected\n\n")
		return err
	}) {
		return
	}
	interval := s.SSEKeepalive
	if interval <= 0 {
		interval = 25 * time.Second
	}
	keepalive := time.NewTicker(interval)
	defer keepalive.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case m, open := <-ch:
			if !open {
				return // broker closed (shutdown)
			}
			if !frame(func() error {
				_, err := fmt.Fprintf(w, "id: %d\nevent: %s\ndata: %s\n\n", m.ID, m.Type, m.Data)
				return err
			}) {
				return
			}
		case <-keepalive.C:
			if !frame(func() error {
				_, err := io.WriteString(w, ": keepalive\n\n")
				return err
			}) {
				return
			}
		}
	}
}
