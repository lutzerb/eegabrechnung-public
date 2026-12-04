package main

import (
	"context"
	"log/slog"
	"net/http"
	"os"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"github.com/lutzerb/eegabrechnung/internal/billing"
	"github.com/lutzerb/eegabrechnung/internal/db"
	"github.com/lutzerb/eegabrechnung/internal/repository"
	"github.com/lutzerb/eegabrechnung/internal/serviceapi"
)

// runServiceOnly startet nur die Service-API (SERVICE_API_ONLY=true). Der Prozess führt keine
// Migrationen aus und startet keine Hintergrundschleifen des Haupt-API-Containers (Scheduler,
// Gap-Checker, Mailqueue, Reminder) — sie laufen genau einmal dort.
func runServiceOnly(log *slog.Logger) {
	dsn := getEnv("DATABASE_URL", "postgres://eegabrechnung:eegabrechnung@localhost:26433/eegabrechnung?sslmode=disable")
	port := getEnv("PORT", "8080")
	encKey := mustDecodeEncKey(log, getEnv("CREDENTIAL_ENCRYPTION_KEY", ""))

	ctx := context.Background()
	pool, err := db.ConnectNoMigrate(ctx, dsn)
	if err != nil {
		log.Error("failed to connect to database", "error", err)
		os.Exit(1)
	}
	defer pool.Close()

	// Das Schema gehört dem Haupt-Container: warten, bis seine Migrationen durch sind.
	for i := 0; ; i++ {
		var reg *string
		if err := pool.QueryRow(ctx, `SELECT to_regclass('public.api_keys')::text`).Scan(&reg); err == nil && reg != nil {
			break
		}
		if i >= 60 {
			log.Error("service API tables missing — is the main API container migrated?")
			os.Exit(1)
		}
		log.Info("waiting for database migrations of the main API")
		time.Sleep(2 * time.Second)
	}

	eegRepo := repository.NewEEGRepository(pool, encKey)
	deps := serviceapi.NewDeps(
		repository.NewAPIKeyRepository(pool),
		repository.NewIdempotencyRepository(pool),
		repository.NewServiceAuditRepository(pool),
		eegRepo,
	)
	deps.Master = &serviceapi.MasterData{
		Members:     repository.NewMemberRepository(pool),
		MeterPoints: repository.NewMeterPointRepository(pool),
		Tariffs:     repository.NewTariffRepository(pool),
		EEGs:        eegRepo,
		Readings:    repository.NewReadingRepository(pool),

		Participations: repository.NewParticipationRepository(pool),
	}

	memberRepo := repository.NewMemberRepository(pool)
	meterPointRepo := repository.NewMeterPointRepository(pool)
	readingRepo := repository.NewReadingRepository(pool)
	invoiceRepo := repository.NewInvoiceRepository(pool)
	runRepo := repository.NewBillingRunRepository(pool)
	emailLogRepo := repository.NewEmailLogRepository(pool)
	billingSvc := billing.NewService(pool, eegRepo, memberRepo, readingRepo, invoiceRepo, runRepo,
		repository.NewTariffRepository(pool), emailLogRepo, meterPointRepo,
		repository.NewExtraMeterRepository(pool), repository.NewReferralBonusRepository(pool),
		billing.Config{InvoiceDir: getEnv("INVOICE_DIR", "/data/invoices")})
	billingSvc.SetOutbox(repository.NewEmailOutboxRepository(pool))
	deps.Billing = &serviceapi.BillingDeps{Svc: billingSvc, Jobs: repository.NewServiceBillingJobRepository(pool), Runs: runRepo, Invoices: invoiceRepo, EmailLog: emailLogRepo}
	deps.Webhooks = serviceapi.NewWebhookDeps(repository.NewServiceWebhookRepository(pool), encKey, os.Getenv("SERVICE_WEBHOOK_ALLOW_PRIVATE") == "true")
	go deps.RunBillingWorker(ctx)
	go deps.RunWebhookDispatcher(ctx)

	r := chi.NewRouter()
	r.Use(middleware.Logger)
	r.Use(middleware.Recoverer)
	r.Use(middleware.RequestID)
	r.Use(securityHeaders)
	r.Get("/health", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"status":"ok"}`))
	})
	serviceapi.Mount(r, deps)

	srv := &http.Server{
		Addr:         ":" + port,
		Handler:      r,
		ReadTimeout:  30 * time.Second,
		WriteTimeout: 120 * time.Second,
		IdleTimeout:  120 * time.Second,
	}
	log.Info("starting service API", "port", port)
	if err := srv.ListenAndServe(); err != nil {
		log.Error("service API failed", "error", err)
		os.Exit(1)
	}
}
