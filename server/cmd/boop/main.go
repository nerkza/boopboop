// Command boop runs the Boop notification server.
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	"github.com/chrisgreg/boop/server/internal/api"
	"github.com/chrisgreg/boop/server/internal/apns"
	"github.com/chrisgreg/boop/server/internal/auth"
	"github.com/chrisgreg/boop/server/internal/broker"
	"github.com/chrisgreg/boop/server/internal/config"
	"github.com/chrisgreg/boop/server/internal/database"
	"github.com/chrisgreg/boop/server/internal/delivery"
	"github.com/chrisgreg/boop/server/internal/devices"
	"github.com/chrisgreg/boop/server/internal/events"
	"github.com/chrisgreg/boop/server/internal/pairing"
	"github.com/chrisgreg/boop/server/internal/playconsole"
	"github.com/chrisgreg/boop/server/internal/projects"
	"github.com/chrisgreg/boop/server/internal/settings"
	"github.com/chrisgreg/boop/server/internal/silences"
	"github.com/chrisgreg/boop/server/internal/tagstyles"
	"github.com/chrisgreg/boop/server/internal/web"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "boop:", err)
		os.Exit(1)
	}
}

func run() error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	log := newLogger(cfg.LogLevel)

	db, err := database.Open(cfg.DatabasePath)
	if err != nil {
		return fmt.Errorf("open database %s: %w", cfg.DatabasePath, err)
	}
	defer db.Close()

	st := settings.New(db)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	// Retention: an explicit BOOP_RETENTION_DAYS wins; otherwise the UI-saved value (default 90) is kept.
	if cfg.RetentionDaysSet {
		err = st.Set(ctx, settings.KeyRetentionDays, strconv.Itoa(cfg.RetentionDays))
	} else {
		err = st.SetDefault(ctx, settings.KeyRetentionDays, strconv.Itoa(cfg.RetentionDays))
	}
	if err != nil {
		return err
	}

	devStore := devices.New(db)
	var sender delivery.Sender
	var client *apns.Client
	apnsErr := ""
	if cfg.APNS.Configured() {
		client, err = apns.New(cfg.APNS)
		if err != nil {
			apnsErr = err.Error()
			log.Warn("apns.invalid", "error", apnsErr)
		} else {
			sender = client
			log.Info("apns.configured", "environment", cfg.APNS.Environment, "bundle_id", cfg.APNS.BundleID)
		}
	} else {
		apnsErr = "missing " + join(cfg.APNS.Missing())
		log.Warn("apns.not_configured", "missing", cfg.APNS.Missing())
	}
	dispatcher := delivery.New(db, devStore, sender, log)
	dispatcher.Start(ctx)

	admin := auth.NewAdmin(cfg.AdminUser, cfg.AdminPassword)
	if admin.Enabled() {
		log.Info("auth.enabled", "user", cfg.AdminUser)
	} else {
		log.Warn("auth.disabled", "hint", "set BOOP_ADMIN_USER and BOOP_ADMIN_PASSWORD to protect the web UI")
	}

	evStore := events.New(db)
	silStore := silences.New(db)
	hub := broker.New(broker.DefaultMaxSubscribers)
	play := playconsole.New(playconsole.Options{Config: cfg.PlayConsole, DB: db, Log: log})
	if st, err := play.Status(ctx, cfg.BaseURL); err == nil {
		log.Info("play.status", "service_account", st.ServiceAccountConfigured, "service_account_error", st.ServiceAccountError,
			"rtdn_auth", st.RTDNAuthMode, "apps", st.AppsCount)
	}
	srv := &api.Server{
		Config: cfg, DB: db, Log: log, Settings: st,
		Projects: projects.New(db), Devices: devStore, Pairing: pairing.New(db, devStore), Events: evStore, Silences: silStore,
		Dispatcher: dispatcher, APNS: client, APNSError: apnsErr, Admin: admin, StartedAt: time.Now(), Web: web.Handler(),
		TagStyles: tagstyles.New(db), Broker: hub, Play: play,
	}

	pollerDone := make(chan struct{})
	go func() {
		defer close(pollerDone)
		srv.RunPlayPoller(ctx)
	}()
	go retentionLoop(ctx, log, st, evStore, srv.Pairing, silStore, dispatcher, cfg.RetentionDays)

	httpServer := &http.Server{
		Addr:              net.JoinHostPort(cfg.Host, strconv.Itoa(cfg.Port)),
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      60 * time.Second,
		IdleTimeout:       120 * time.Second,
	}
	// Live SSE streams never finish on their own; end them so Shutdown can return.
	httpServer.RegisterOnShutdown(hub.Close)
	errCh := make(chan error, 1)
	go func() { errCh <- httpServer.ListenAndServe() }()
	log.Info("server.started", "port", cfg.Port, "database", cfg.DatabasePath, "version", api.Version)

	select {
	case err := <-errCh:
		if !errors.Is(err, http.ErrServerClosed) {
			return err
		}
	case <-ctx.Done():
	}
	log.Info("server.stopping")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_ = httpServer.Shutdown(shutdownCtx)
	stop()
	// Let in-flight Play polls finish, including deleting any Play edit they
	// opened, before the database closes.
	<-pollerDone
	play.Wait()
	dispatcher.Wait()
	return nil
}

// expiredSilenceGrace is how long expired silences stay listable (include_expired=true).
const expiredSilenceGrace = 7 * 24 * time.Hour

// retentionLoop prunes old events, long-expired silences and stale push
// cooldowns once at start and then hourly.
func retentionLoop(ctx context.Context, log *slog.Logger, st *settings.Store, ev *events.Store, pr *pairing.Store, sil *silences.Store, d *delivery.Dispatcher, def int) {
	run := func() {
		days, err := st.GetInt(ctx, settings.KeyRetentionDays, def)
		if err != nil {
			log.Error("retention.failed", "error", err.Error())
			return
		}
		n, err := ev.Prune(ctx, days, time.Now())
		if err != nil {
			log.Error("retention.failed", "error", err.Error())
			return
		}
		_ = pr.Cleanup(ctx)
		if _, err := sil.PruneExpired(ctx, time.Now().Add(-expiredSilenceGrace)); err != nil {
			log.Error("retention.silences_failed", "error", err.Error())
		}
		if err := d.PruneCooldowns(ctx, time.Now()); err != nil {
			log.Error("retention.cooldowns_failed", "error", err.Error())
		}
		if n > 0 {
			log.Info("retention.completed", "deleted", n, "retention_days", days)
		}
	}
	run()
	t := time.NewTicker(time.Hour)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			run()
		}
	}
}

func newLogger(level string) *slog.Logger {
	var l slog.Level
	switch level {
	case "debug":
		l = slog.LevelDebug
	case "warn":
		l = slog.LevelWarn
	case "error":
		l = slog.LevelError
	default:
		l = slog.LevelInfo
	}
	return slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: l}))
}

func join(parts []string) string {
	out := ""
	for i, p := range parts {
		if i > 0 {
			out += ", "
		}
		out += p
	}
	return out
}
