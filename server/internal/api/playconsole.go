package api

import (
	"context"
	"errors"
	"io"
	"net/http"

	"github.com/chrisgreg/boop/server/internal/events"
	"github.com/chrisgreg/boop/server/internal/playconsole"
)

// Google Play Console integration endpoints. The RTDN webhook authenticates
// Pub/Sub itself (OIDC or shared token); the rest use the normal reader/admin auth.

func (s *Server) playRoutes(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/v1/integrations/play/rtdn", s.playRTDN)
	mux.Handle("GET /api/v1/integrations/play/status", s.readerAuth(s.playStatus))
	mux.Handle("GET /api/v1/integrations/play/apps", s.readerAuth(s.playListApps))
	mux.Handle("POST /api/v1/integrations/play/apps", s.adminAuth(s.playCreateApp))
	mux.Handle("PATCH /api/v1/integrations/play/apps/{id}", s.adminAuth(s.playUpdateApp))
	mux.Handle("DELETE /api/v1/integrations/play/apps/{id}", s.adminAuth(s.playDeleteApp))
	mux.Handle("POST /api/v1/integrations/play/apps/{id}/poll", s.adminAuth(s.playPollApp))
}

// emitPlay sends a Play Console event through the same ingestion path as
// POST /api/v1/events: dedupe, silences, quiet hours, cooldowns, APNs and SSE.
func (s *Server) emitPlay(ctx context.Context, projectID string, in events.Input) (bool, error) {
	p, err := s.Projects.Get(ctx, projectID)
	if err != nil {
		return false, err
	}
	// Every Play Console event carries a stable play:... key: always de-duplicate.
	if in.DedupeKey == "" {
		in.DedupeKey = in.ExternalID
	}
	_, dup, err := s.ingest(ctx, p, in, "play")
	return dup, err
}

// RunPlayPoller runs the Play Console background poller until ctx ends.
func (s *Server) RunPlayPoller(ctx context.Context) {
	if s.Play != nil {
		s.Play.Run(ctx, s.emitPlay)
	}
}

func (s *Server) playFail(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, playconsole.ErrNotFound):
		writeError(w, http.StatusNotFound, "not_found", err.Error())
	case errors.Is(err, playconsole.ErrInvalid):
		writeError(w, http.StatusUnprocessableEntity, "invalid", err.Error())
	case errors.Is(err, playconsole.ErrConflict):
		writeError(w, http.StatusConflict, "conflict", err.Error())
	case errors.Is(err, playconsole.ErrBusy):
		writeError(w, http.StatusConflict, "poll_in_progress", err.Error())
	case errors.Is(err, playconsole.ErrStopped):
		writeError(w, http.StatusServiceUnavailable, "shutting_down", err.Error())
	case errors.Is(err, playconsole.ErrNotConfigured):
		writeError(w, http.StatusServiceUnavailable, "play_not_configured", err.Error())
	default:
		s.fail(w, err)
	}
}

func (s *Server) playRTDN(w http.ResponseWriter, r *http.Request) {
	if err := s.Play.AuthenticateRTDN(r); err != nil {
		if errors.Is(err, playconsole.ErrRTDNUnconfigured) {
			writeError(w, http.StatusServiceUnavailable, "rtdn_not_configured", err.Error())
			return
		}
		writeError(w, http.StatusUnauthorized, "unauthorized", err.Error())
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, playconsole.MaxRTDNBody)
	body, err := io.ReadAll(r.Body)
	if err != nil {
		writeError(w, http.StatusRequestEntityTooLarge, "too_large", "request body must be 256 KB or smaller")
		return
	}
	n, err := playconsole.ParseRTDN(body)
	if err != nil {
		s.Log.Warn("play.rtdn_invalid", "error", err.Error())
		writeError(w, http.StatusBadRequest, "invalid_message", err.Error())
		return
	}
	app, err := s.Play.Store.ByPackage(r.Context(), n.PackageName)
	if errors.Is(err, playconsole.ErrNotFound) || (err == nil && (!app.Enabled || !app.RTDNEnabled)) {
		// Acknowledge so Pub/Sub does not keep retrying a message nobody wants.
		s.Log.Info("play.rtdn_skipped", "package", n.PackageName, "message_id", n.MessageID, "reason", "unknown or disabled package")
		writeJSON(w, http.StatusOK, map[string]any{"status": "skipped"})
		return
	}
	if err != nil {
		s.fail(w, err)
		return
	}
	in := s.Play.BuildRTDNEvent(r.Context(), app, n)
	dup, err := s.emitPlay(r.Context(), app.ProjectID, in)
	if err != nil {
		// A non-2xx response makes Pub/Sub redeliver; the external_id stops duplicates.
		s.Log.Error("play.rtdn_ingest_failed", "package", n.PackageName, "message_id", n.MessageID, "error", err.Error())
		writeError(w, http.StatusInternalServerError, "internal", "could not store the notification")
		return
	}
	status := "accepted"
	if dup {
		status = "duplicate"
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": status})
}

func (s *Server) playStatus(w http.ResponseWriter, r *http.Request) {
	st, err := s.Play.Status(r.Context(), s.baseURL(r))
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, st)
}

func (s *Server) playListApps(w http.ResponseWriter, r *http.Request) {
	apps, err := s.Play.Store.List(r.Context())
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"apps": apps})
}

func (s *Server) playCreateApp(w http.ResponseWriter, r *http.Request) {
	var in playconsole.Input
	if !readJSON(w, r, &in) {
		return
	}
	a, err := s.Play.Store.Create(r.Context(), in)
	if err != nil {
		s.playFail(w, err)
		return
	}
	s.Log.Info("play.app_created", "app_id", a.ID, "package", a.PackageName, "project_id", a.ProjectID)
	writeJSON(w, http.StatusCreated, a)
}

func (s *Server) playUpdateApp(w http.ResponseWriter, r *http.Request) {
	var in playconsole.Input
	if !readJSON(w, r, &in) {
		return
	}
	// Waits for an in-flight poll of this app, so the poll cannot write state
	// for the old package after the change.
	a, err := s.Play.UpdateApp(r.Context(), r.PathValue("id"), in)
	if err != nil {
		s.playFail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, a)
}

func (s *Server) playDeleteApp(w http.ResponseWriter, r *http.Request) {
	if err := s.Play.DeleteApp(r.Context(), r.PathValue("id")); err != nil {
		s.playFail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) playPollApp(w http.ResponseWriter, r *http.Request) {
	res, err := s.Play.PollApp(r.Context(), r.PathValue("id"), s.emitPlay)
	if err != nil {
		s.playFail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}
