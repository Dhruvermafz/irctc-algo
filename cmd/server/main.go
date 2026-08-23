// Command server wires every package built in this project into a single
// runnable binary: the modular monolith described in ADR-008. It starts
// the HTTP API and the background workers (hold expiration, outbox
// publishing, waitlist/RAC promotion, quota release, idempotency
// janitor) as goroutines on tickers.
package main

import (
	"context"
	"database/sql"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/google/uuid"

	"github.com/example/railway-reservation/internal/allocation"
	"github.com/example/railway-reservation/internal/api"
	"github.com/example/railway-reservation/internal/auth"
	"github.com/example/railway-reservation/internal/idempotency"
	"github.com/example/railway-reservation/internal/inventory"
	"github.com/example/railway-reservation/internal/outbox"
	"github.com/example/railway-reservation/internal/payment"
	dbpkg "github.com/example/railway-reservation/internal/platform/db"
	"github.com/example/railway-reservation/internal/quota"
	"github.com/example/railway-reservation/internal/rac"
	"github.com/example/railway-reservation/internal/rbac"
	"github.com/example/railway-reservation/internal/reservation"
	"github.com/example/railway-reservation/internal/waitlist"
)

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	slog.SetDefault(logger)

	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		dsn = "postgres://postgres:postgres@localhost:5432/railway_reservation?sslmode=disable"
	}
	db, err := dbpkg.Open(dbpkg.Config{DSN: dsn, MaxOpenConns: 50, MaxIdleConns: 25, ConnMaxLifetime: time.Hour})
	if err != nil {
		logger.Error("failed to connect to database", "error", err)
		os.Exit(1)
	}
	defer db.Close()

	// --- wire the domain layer -------------------------------------------
	invRepo := inventory.NewRepo()
	allocEngine := allocation.NewEngine(db, invRepo, nil, allocation.DefaultRetryPolicy())
	resRepo := reservation.NewRepo()
	idemRepo := idempotency.NewRepo()
	coordinator := reservation.NewCoordinator(db, allocEngine, resRepo, idemRepo)
	authRepo := auth.NewRepo()
	rbacRepo := rbac.NewRepo()
	authorizer := rbac.NewAuthorizer(db, rbacRepo)
	rbacPolicy := rbac.NewPolicyEngine(db, rbacRepo, authorizer)
	rbacSvc := rbac.NewService(db, rbacRepo, rbacPolicy)
	paymentHandler := payment.NewHandler(db, coordinator)

	// --- background workers ------------------------------------------------
	expireWorker := reservation.NewExpireWorker(db, resRepo, coordinator)
	outboxWorker := outbox.NewWorker(db, outbox.LogPublisher{
		OnPublish: func(ev outbox.Event) {
			logger.Info("outbox_event_published", "event_type", ev.EventType, "aggregate_id", ev.AggregateID)
		},
	})
	quotaWorker := quota.NewReleaseWorker(db)
	janitor := idempotency.NewJanitor(db)
	waitlistWorker := waitlist.NewPromotionWorker(db, allocEngine, resRepo)
	racWorker := rac.NewPromotionWorker(db, allocEngine, resRepo)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	runTicker(ctx, logger, "expire_worker", 5*time.Second, func(ctx context.Context) error {
		n, err := expireWorker.SweepOnce(ctx)
		if err == nil && n > 0 {
			logger.Info("holds_expired", "count", n)
		}
		return err
	})
	runTicker(ctx, logger, "outbox_worker", 2*time.Second, func(ctx context.Context) error {
		_, _, err := outboxWorker.PollOnce(ctx)
		return err
	})
	runTicker(ctx, logger, "quota_release_worker", 30*time.Second, func(ctx context.Context) error {
		_, err := quotaWorker.SweepOnce(ctx)
		return err
	})
	runTicker(ctx, logger, "idempotency_janitor", 5*time.Minute, func(ctx context.Context) error {
		_, err := janitor.SweepOnce(ctx)
		return err
	})
	runTicker(ctx, logger, "waitlist_promotion_worker", 5*time.Second, func(ctx context.Context) error {
		return sweepAllTrainRuns(ctx, db, "waitlist_entries", "WAITING", func(trainRunID uuid.UUID) error {
			n, err := waitlistWorker.SweepOnce(ctx, trainRunID, 15*time.Minute)
			if err == nil && n > 0 {
				logger.Info("waitlist_promoted", "train_run_id", trainRunID, "count", n)
			}
			return err
		})
	})
	runTicker(ctx, logger, "rac_promotion_worker", 5*time.Second, func(ctx context.Context) error {
		return sweepAllTrainRuns(ctx, db, "rac_entries", "ACTIVE", func(trainRunID uuid.UUID) error {
			n, err := racWorker.SweepOnce(ctx, trainRunID, 15*time.Minute)
			if err == nil && n > 0 {
				logger.Info("rac_promoted", "train_run_id", trainRunID, "count", n)
			}
			return err
		})
	})

	// --- HTTP server ---------------------------------------------------
	srv := api.NewServer(db, coordinator, resRepo, invRepo, authRepo, paymentHandler)
	adminSrv := api.NewAdminServer(db, rbacSvc, rbacRepo, authorizer)
	router := api.NewRouter(logger, db, authRepo, srv, adminSrv)

	addr := os.Getenv("HTTP_ADDR")
	if addr == "" {
		addr = ":8080"
	}
	httpServer := &http.Server{
		Addr:              addr,
		Handler:           router,
		ReadHeaderTimeout: 5 * time.Second,
	}

	go func() {
		logger.Info("http_server_starting", "addr", addr)
		if err := httpServer.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			logger.Error("http_server_failed", "error", err)
			stop()
		}
	}()

	<-ctx.Done()
	logger.Info("shutting_down")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := httpServer.Shutdown(shutdownCtx); err != nil {
		logger.Error("shutdown_error", "error", err)
	}
}

// runTicker runs fn on every tick until ctx is cancelled, in its own
// goroutine, logging (not panicking on) errors -- a transient failure in
// one background sweep must never take down the process or block other
// workers.
func runTicker(ctx context.Context, logger *slog.Logger, name string, interval time.Duration, fn func(context.Context) error) {
	go func() {
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if err := fn(ctx); err != nil {
					logger.Error("worker_sweep_failed", "worker", name, "error", err)
				}
			}
		}
	}()
}

// sweepAllTrainRuns discovers distinct train_run_id values that currently
// have entries in the given status on the given table, and calls fn for
// each. This is how waitlist/RAC promotion, which now operate per-train-run
// (see the segment/class fix in internal/waitlist and internal/rac), get
// scheduled across every train run that actually needs sweeping, rather
// than requiring an operator to know train run IDs in advance. A future
// phase could replace this with an index-driven "next due" queue if the
// distinct-scan becomes a bottleneck at scale; not a concern at this
// project's current size.
func sweepAllTrainRuns(ctx context.Context, db *sql.DB, table, status string, fn func(trainRunID uuid.UUID) error) error {
	// table is always one of the two hardcoded string literals passed by
	// the two call sites above ("waitlist_entries", "rac_entries"), never
	// derived from external input -- string-concatenated here only
	// because Postgres doesn't allow parameterizing an identifier.
	rows, err := db.QueryContext(ctx, `SELECT DISTINCT train_run_id FROM `+table+` WHERE status = $1`, status)
	if err != nil {
		return err
	}
	var trainRunIDs []uuid.UUID
	for rows.Next() {
		var id uuid.UUID
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		trainRunIDs = append(trainRunIDs, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, id := range trainRunIDs {
		if err := fn(id); err != nil {
			return err
		}
	}
	return nil
}
