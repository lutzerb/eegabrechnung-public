// @title           eegabrechnung API
// @version         1.0
// @description     Österreichische EEG (Energiegemeinschaft) Abrechnungsplattform — REST API
// @termsOfService  http://swagger.io/terms/

// @contact.name   eegabrechnung Support
// @contact.email  support@eeg.at

// @license.name  AGPL-3.0-only with Commons Clause

// @host      localhost:8101
// @BasePath  /api/v1

// @securityDefinitions.apikey BearerAuth
// @in header
// @name Authorization
// @description Enter: Bearer {token}

// @security BearerAuth

package main

import (
	"context"
	"encoding/base64"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	_ "github.com/lutzerb/eegabrechnung/docs"
	"github.com/lutzerb/eegabrechnung/internal/auth"
	"github.com/lutzerb/eegabrechnung/internal/billing"
	"github.com/lutzerb/eegabrechnung/internal/db"
	"github.com/lutzerb/eegabrechnung/internal/handler"
	"github.com/lutzerb/eegabrechnung/internal/mailqueue"
	apimiddleware "github.com/lutzerb/eegabrechnung/internal/middleware"
	"github.com/lutzerb/eegabrechnung/internal/repository"
	httpSwagger "github.com/swaggo/http-swagger/v2"
)

func main() {
	log := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	slog.SetDefault(log)

	// Eigener Container desselben Images: nur Service-API, keine UI-Routen, keine Hintergrundjobs.
	if os.Getenv("SERVICE_API_ONLY") == "true" {
		runServiceOnly(log)
		return
	}

	dsn := getEnv("DATABASE_URL", "postgres://eegabrechnung:eegabrechnung@localhost:26433/eegabrechnung?sslmode=disable")
	port := getEnv("PORT", "8080")
	jwtSecret := getEnv("JWT_SECRET", "")
	if jwtSecret == "" {
		log.Error("JWT_SECRET environment variable is not set — refusing to start")
		os.Exit(1)
	}

	// Invoice / PDF configuration
	invoiceDir := getEnv("INVOICE_DIR", "/data/invoices")
	billingCfg := billing.Config{
		InvoiceDir: invoiceDir,
	}

	// Credential encryption key (AES-256, base64-encoded 32 bytes).
	encKey := mustDecodeEncKey(log, getEnv("CREDENTIAL_ENCRYPTION_KEY", ""))

	ctx := context.Background()
	pool, err := db.Connect(ctx, dsn)
	if err != nil {
		log.Error("failed to connect to database", "error", err)
		os.Exit(1)
	}
	defer pool.Close()

	// Phase 3 backfill: fix prosumer invoices where split amounts don't match net_amount.
	// This is idempotent — exits immediately when no affected rows remain.
	if err := billing.BackfillSplitAmounts(ctx, pool); err != nil {
		log.Error("split amount backfill failed", "error", err)
		// Non-fatal: continue startup; EA import degrades gracefully for un-fixed rows.
	}

	// Repositories
	eegRepo := repository.NewEEGRepository(pool, encKey)
	memberRepo := repository.NewMemberRepository(pool)
	meterPointRepo := repository.NewMeterPointRepository(pool)
	readingRepo := repository.NewReadingRepository(pool)
	invoiceRepo := repository.NewInvoiceRepository(pool)
	billingRunRepo := repository.NewBillingRunRepository(pool)
	edaMessageRepo := repository.NewEDAMessageRepository(pool)
	edaProcessRepo := repository.NewEDAProcessRepository(pool)
	edaErrorRepo := repository.NewEDAErrorRepository(pool)
	workerStatusRepo := repository.NewEDAWorkerStatusRepository(pool)
	jobRepo := repository.NewJobRepository(pool)
	userRepo := repository.NewUserRepository(pool)
	reportRepo := repository.NewReportRepository(pool)
	tariffRepo := repository.NewTariffRepository(pool)
	participationRepo := repository.NewParticipationRepository(pool)
	emailLogRepo := repository.NewEmailLogRepository(pool)
	emailOutboxRepo := repository.NewEmailOutboxRepository(pool)
	orgRepo := repository.NewOrganizationRepository(pool)
	extraMeterRepo := repository.NewExtraMeterRepository(pool)
	referralBonusRepo := repository.NewReferralBonusRepository(pool)

	// Services
	billingSvc := billing.NewService(pool, eegRepo, memberRepo, readingRepo, invoiceRepo, billingRunRepo, tariffRepo, emailLogRepo, meterPointRepo, extraMeterRepo, referralBonusRepo, billingCfg)

	// Handlers
	eegHandler := handler.NewEEGHandler(eegRepo, memberRepo, meterPointRepo, participationRepo, extraMeterRepo)
	importHandler := handler.NewImportHandler(eegRepo, memberRepo, meterPointRepo, readingRepo, repository.NewParticipationRepository(pool))
	billingSvc.SetOutbox(emailOutboxRepo)
	billingHandler := handler.NewBillingHandler(billingSvc, invoiceRepo, billingRunRepo, memberRepo, eegRepo, emailLogRepo, referralBonusRepo)
	memberHandler := handler.NewMemberHandler(memberRepo, meterPointRepo, eegRepo, edaProcessRepo, jobRepo, participationRepo)
	meterPointHandler := handler.NewMeterPointHandler(meterPointRepo, memberRepo, eegRepo, edaProcessRepo, readingRepo, edaMessageRepo)
	statsHandler := handler.NewStatsHandler(eegRepo, edaMessageRepo)
	authHandler := handler.NewAuthHandler(userRepo, jwtSecret)
	oemagHandler := handler.NewOemagHandler(eegRepo)
	sepaHandler := handler.NewSEPAHandler(eegRepo, memberRepo, invoiceRepo, billingSvc)
	reportHandler := handler.NewReportHandler(reportRepo, eegRepo)
	userHandler := handler.NewUserHandler(userRepo, eegRepo)
	tariffHandler := handler.NewTariffHandler(tariffRepo, eegRepo, memberRepo)
	extraMeterHandler := handler.NewExtraMeterHandler(extraMeterRepo, memberRepo, eegRepo)
	edaWorkerURL := getEnv("EDA_WORKER_URL", "http://eda-worker:8081")
	edaHandler := handler.NewEDAHandler(eegRepo, meterPointRepo, edaProcessRepo, jobRepo, edaErrorRepo, workerStatusRepo, readingRepo, edaMessageRepo, participationRepo, memberRepo, edaWorkerURL)
	forecastURL := getEnv("FORECAST_SERVICE_URL", "http://forecast-service:8200")
	forecastHandler := handler.NewForecastHandler(eegRepo, forecastURL)
	participationHandler := handler.NewParticipationHandler(participationRepo, eegRepo)
	accountingHandler := handler.NewAccountingHandler(eegRepo, invoiceRepo, memberRepo)
	backupHandler := handler.NewBackupHandler(pool, eegRepo, memberRepo, meterPointRepo, readingRepo, invoiceRepo, billingRunRepo, tariffRepo, participationRepo)
	searchHandler := handler.NewSearchHandler(memberRepo, meterPointRepo, invoiceRepo, eegRepo)

	onboardingRepo := repository.NewOnboardingRepository(pool)
	meterPointHandler.SetOnboardingRepo(onboardingRepo)
	memberEmailRepo := repository.NewMemberEmailRepository(pool)
	eegDocumentRepo := repository.NewEEGDocumentRepository(pool)

	onboardingHandler := handler.NewOnboardingHandler(onboardingRepo, eegRepo, memberRepo, meterPointRepo, eegDocumentRepo, emailLogRepo, pool)

	// Background: send 72-hour reminder emails for unconverted eda_sent requests.
	go func() {
		ticker := time.NewTicker(time.Hour)
		defer ticker.Stop()
		for {
			onboardingHandler.RunReminderCheck(ctx)
			<-ticker.C
		}
	}()

	portalRepo := repository.NewMemberPortalRepository(pool)
	portalHandler := handler.NewMemberPortalHandler(portalRepo, memberRepo, meterPointRepo, participationRepo, readingRepo, invoiceRepo, eegRepo, orgRepo, edaProcessRepo, jobRepo, emailLogRepo, reportRepo)
	portalHandler.SetBillingService(billingSvc)
	// App-Schnittstelle Stufe 1, Tab „App verbinden“ (Standard: aus).
	appConnectCfg, appConnectErr := handler.LoadAppConnectConfig(os.Getenv)
	if appConnectErr != nil {
		log.Error("app interface disabled", "error", appConnectErr)
	} else if appConnectCfg.Enabled {
		log.Info("app interface enabled", "qr_ttl_seconds", int(appConnectCfg.TTL.Seconds()))
	}
	portalHandler.SetAppConnect(appConnectCfg)
	appBackendRepo := repository.NewAppBackendRepository(pool, encKey)
	portalHandler.SetAppBackends(appBackendRepo, handler.AppBackendLimits{
		EmailPerAddress:    apimiddleware.NewIPRateLimiter(10, time.Hour),
		PasswordPerAddress: apimiddleware.NewIPRateLimiter(5, 15*time.Minute),
		CodePerBackend:     apimiddleware.NewIPRateLimiter(100, time.Hour),
		DataPerBackend:     apimiddleware.NewIPRateLimiter(300, time.Minute),
	})
	// Rückruf-Adressen: nur https auf öffentliche Adressen, außer für die Hosts in
	// APP_CALLBACK_ALLOWED_HOSTS (z. B. der Cluster-Dienst des App-Backends).
	appCallbackPolicy, policyErr := handler.ParseAppCallbackPolicy(os.Getenv("APP_CALLBACK_ALLOWED_HOSTS"))
	if policyErr != nil {
		log.Error("APP_CALLBACK_ALLOWED_HOSTS ignored", "error", policyErr)
	}
	appBackendAdminHandler := handler.NewAppBackendAdminHandler(appBackendRepo, appCallbackPolicy)
	portalHandler.SetAppCallbackPolicy(appCallbackPolicy)
	// Öffentlicher PDF-Link: je Rechnung 30 Abrufe pro Minute (eine IP-Grenze träfe hinter
	// dem Next-Proxy alle Mitglieder gemeinsam).
	portalHandler.SetAppInvoicePDFLimit(apimiddleware.NewIPRateLimiter(30, time.Minute))
	if appConnectCfg.Enabled {
		go func() {
			ticker := time.NewTicker(time.Hour)
			defer ticker.Stop()
			for {
				if n, err := portalRepo.DeleteExpiredAppLoginTokens(ctx); err != nil {
					log.Warn("app login token cleanup failed", "error", err)
				} else if n > 0 {
					log.Info("app login tokens removed", "count", n)
				}
				select {
				case <-ctx.Done():
					return
				case <-ticker.C:
				}
			}
		}()
	}

	memberEmailHandler := handler.NewMemberEmailHandler(memberEmailRepo, memberRepo, eegRepo, emailLogRepo)
	memberEmailHandler.SetOutbox(emailOutboxRepo)
	eegDocumentHandler := handler.NewEEGDocumentHandler(eegDocumentRepo, portalRepo, eegRepo)
	referralHandler := handler.NewReferralHandler(referralBonusRepo, memberRepo, eegRepo)

	eaRepo := repository.NewEARepository(pool)
	eaHandler := handler.NewEAHandler(eaRepo, eegRepo, invoiceDir)

	// Router
	r := chi.NewRouter()
	r.Use(middleware.Logger)
	r.Use(middleware.Recoverer)
	r.Use(middleware.RequestID)
	r.Use(securityHeaders)
	r.Use(apimiddleware.LimitBody(5 << 20)) // JSON etc.; Uploads werden je Handler begrenzt

	r.Get("/health", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"status":"ok"}`))
	})

	// Swagger UI
	r.Get("/swagger/*", httpSwagger.Handler(
		httpSwagger.URL("/swagger/doc.json"),
	))

	// Rate limiters for public endpoints. Behind a proxy that overwrites X-Real-IP (e.g.
	// ingress-nginx) set TRUST_PROXY_IP_HEADERS=true, else all callers share one bucket.
	apimiddleware.SetTrustProxyIPHeaders(os.Getenv("TRUST_PROXY_IP_HEADERS") == "true")
	loginLimiter := apimiddleware.NewIPRateLimiter(10, time.Minute)     // 10 login attempts/min/IP
	onboardingLimiter := apimiddleware.NewIPRateLimiter(5, time.Minute) // 5 submissions/min/IP
	referralCheckLimiter := apimiddleware.NewIPRateLimiter(20, time.Minute)
	portalLimiter := apimiddleware.NewIPRateLimiter(10, time.Minute)    // 10 portal requests/min/IP

	// Public auth endpoint
	authHandler.SetFailureLimit(apimiddleware.NewIPRateLimiter(10, 15*time.Minute)) // 10 Fehlversuche/15 min je E-Mail
	r.With(loginLimiter.Middleware).Post("/api/v1/auth/login", authHandler.Login)

	// Public onboarding (no auth required)
	r.Get("/api/v1/public/netzbetreiber-prefixes", handler.ListNetzbetreiberPrefixes)
	r.Get("/api/v1/public/eegs/{eegID}/info", onboardingHandler.GetPublicEEGInfo)
	r.With(onboardingLimiter.Middleware).Post("/api/v1/public/eegs/{eegID}/onboarding", onboardingHandler.SubmitOnboarding)
	r.With(referralCheckLimiter.Middleware).Post("/api/v1/public/eegs/{eegID}/onboarding/check-referral-code", onboardingHandler.CheckReferralCode)
	r.Get("/api/v1/public/onboarding/status/{token}", onboardingHandler.GetOnboardingStatus)
	r.With(onboardingLimiter.Middleware).Post("/api/v1/public/onboarding/resend-token", onboardingHandler.ResendToken)
	r.With(onboardingLimiter.Middleware).Post("/api/v1/public/eegs/{eegID}/onboarding/verify-email", onboardingHandler.VerifyEmail)
	r.Post("/api/v1/public/eegs/{eegID}/onboarding/verify/{token}", onboardingHandler.ConfirmEmailVerification)
	r.With(onboardingLimiter.Middleware).Post("/api/v1/public/onboarding/confirm/{token}", onboardingHandler.ConfirmManualOnboarding)

	// Public document download (no auth — for onboarding page AGB links)
	r.Get("/api/v1/public/eegs/{eegID}/documents/{docID}", eegDocumentHandler.PublicDownloadDocument)

	// Member portal (public, uses its own session token mechanism)
	r.With(portalLimiter.Middleware).Post("/api/v1/public/portal/request-link", portalHandler.RequestLink)
	r.With(portalLimiter.Middleware).Post("/api/v1/public/portal/exchange", portalHandler.ExchangeToken)
	r.With(portalLimiter.Middleware).Post("/api/v1/public/portal/login-password", portalHandler.LoginPassword)
	r.With(portalLimiter.Middleware).Post("/api/v1/public/portal/set-password", portalHandler.SetPassword)
	r.Post("/api/v1/public/portal/logout", portalHandler.Logout)
	r.Get("/api/v1/public/portal/me", portalHandler.GetMe)
	r.Get("/api/v1/public/portal/eegs", portalHandler.ListMyEEGs)
	r.With(portalLimiter.Middleware).Post("/api/v1/public/portal/switch-eeg", portalHandler.SwitchEEG)
	r.Get("/api/v1/public/portal/energy", portalHandler.GetEnergy)
	// Lastspitze je Kalendermonat (404, wenn die EEG den Tab nicht zeigt).
	r.Get("/api/v1/public/portal/load-peaks/settings", portalHandler.GetLoadPeakSettings)
	r.Get("/api/v1/public/portal/load-peaks", portalHandler.GetLoadPeaks)
	r.Get("/api/v1/public/portal/load-peaks/detail", portalHandler.GetLoadPeakDetail)
	r.Get("/api/v1/public/portal/community-energy", portalHandler.GetCommunityEnergy)
	r.Get("/api/v1/public/portal/invoices", portalHandler.GetInvoices)
	r.Get("/api/v1/public/portal/invoices/{invoiceID}/pdf", portalHandler.GetInvoicePDF)
	r.Get("/api/v1/public/portal/documents", eegDocumentHandler.PortalListDocuments)
	r.Get("/api/v1/public/portal/documents/{docID}", eegDocumentHandler.PortalDownloadDocument)
	r.Get("/api/v1/public/portal/meter-points", portalHandler.GetMeterPoints)
	r.Post("/api/v1/public/portal/change-factor", portalHandler.ChangeParticipationFactor)
	r.Post("/api/v1/public/portal/meter-point-name", portalHandler.ChangeMeterPointName)
	r.Post("/api/v1/public/portal/sepa-mandate", portalHandler.ChangeSepaMandate)
	r.With(portalLimiter.Middleware).Post("/api/v1/public/portal/email-change", portalHandler.RequestEmailChange)
	r.Post("/api/v1/public/portal/email-change/confirm/{token}", portalHandler.ConfirmEmailChange)
	r.With(portalLimiter.Middleware).Get("/api/v1/public/portal/reregistration/{token}", portalHandler.GetReregistration)
	r.With(portalLimiter.Middleware).Post("/api/v1/public/portal/reregistration/{token}", portalHandler.PostReregistration)
	r.Get("/api/v1/public/portal/referral", portalHandler.GetReferral)
	// Open balance since the member's last invoice (Mindestbetrag je Rechnung).
	r.Get("/api/v1/public/portal/open-balance", portalHandler.GetOpenBalance)
	// Portal-Erweiterungen: freigegebene Tabs und kurzlebiges Mitglieds-Token für die eingebettete Seite.
	r.Get("/api/v1/public/portal/extensions", portalHandler.GetPortalExtensions)
	r.Post("/api/v1/public/portal/extensions/{extensionID}/token", portalHandler.PostPortalExtensionToken)
	portalHandler.SetPortalExtensionTokenLimit(apimiddleware.NewIPRateLimiter(30, time.Minute)) // 30 Tokens/min je Mitglied
	// App-Schnittstelle Stufe 1: Tab „App verbinden“ (QR und Kurzcode für die Mitglieder-App).
	r.Get("/api/v1/public/portal/app", portalHandler.GetAppStatus)
	// Grenze je Mitglied statt je IP: über den Next-Proxy hätten alle Aufrufe dieselbe IP.
	portalHandler.SetAppConnectLimit(apimiddleware.NewIPRateLimiter(20, time.Minute)) // 20 neue QR-Codes/min je Mitglied
	r.Post("/api/v1/public/portal/app/connect", portalHandler.GetAppConnect)
	// App-Schnittstelle Stufe 1: Zugang für App-Backends (API-Schlüssel je Organisation).
	if appConnectCfg.Enabled {
		r.With(portalHandler.AppBackendAuth).Post("/api/v1/app-backend/login-tokens/resolve", portalHandler.ResolveAppLoginToken)
		r.With(portalHandler.AppBackendAuth).Post("/api/v1/app-backend/login/email", portalHandler.AppLoginEmail)
		r.With(portalHandler.AppBackendAuth).Post("/api/v1/app-backend/login/password", portalHandler.AppLoginPassword)
		r.With(portalHandler.AppBackendAuth).Get("/api/v1/app-backend/members/{ref}/open-balance", portalHandler.AppBackendOpenBalance)
		r.With(portalHandler.AppBackendAuth).Get("/api/v1/app-backend/members/{ref}/load-peaks", portalHandler.AppBackendLoadPeaks)
		r.With(portalHandler.AppBackendAuth).Get("/api/v1/app-backend/members/{ref}/load-peaks/detail", portalHandler.AppBackendLoadPeakDetail)
		r.With(portalHandler.AppBackendAuth).Get("/api/v1/app-backend/members/{ref}/invoices/{invoiceID}/pdf-url", portalHandler.AppBackendInvoicePDFURL)
		// Stammdaten, Energie und Rechnungen je Mitglied (wie im Portal).
		r.With(portalHandler.AppBackendAuth).Get("/api/v1/app-backend/eegs", portalHandler.AppBackendEEGs)
		r.With(portalHandler.AppBackendAuth).Get("/api/v1/app-backend/members/{ref}", portalHandler.AppBackendMemberProfile)
		r.With(portalHandler.AppBackendAuth).Get("/api/v1/app-backend/members/{ref}/energy", portalHandler.AppBackendMemberEnergy)
		r.With(portalHandler.AppBackendAuth).Get("/api/v1/app-backend/members/{ref}/community-energy", portalHandler.AppBackendCommunityEnergy)
		r.With(portalHandler.AppBackendAuth).Get("/api/v1/app-backend/members/{ref}/invoices", portalHandler.AppBackendMemberInvoices)

		// Rückrufe: Verbindungswünsche und Geräte des Mitglieds beim App-Backend.
		r.Get("/api/v1/public/portal/app/pairings", portalHandler.GetAppPairings)
		r.Post("/api/v1/public/portal/app/pairings/{pairingID}/confirm", portalHandler.ConfirmAppPairing)
		r.Post("/api/v1/public/portal/app/pairings/{pairingID}/reject", portalHandler.RejectAppPairing)
		r.Get("/api/v1/public/portal/app/devices", portalHandler.GetAppDevices)
		r.Delete("/api/v1/public/portal/app/devices/{deviceID}", portalHandler.RevokeAppDevice)

		// Öffentlich (ohne Login), vom Web unter dem Portal-Host weitergereicht.
		// Die Abfrage prüft die Domain in der Datenbank; ohne Proxy-Header-Vertrauen teilen sich
		// alle Aufrufe über das Web einen Eimer, deshalb großzügig.
		appInfoLimiter := apimiddleware.NewIPRateLimiter(120, time.Minute)
		r.With(appInfoLimiter.Middleware).Get("/api/v1/public/app/info", portalHandler.GetAppInfo)
		r.Get("/api/v1/public/app/apple-app-site-association", portalHandler.GetAppleAppSiteAssociation)
		r.Get("/api/v1/public/app/assetlinks.json", portalHandler.GetAssetLinks)
		r.Get("/api/v1/public/app/invoices/{id}/pdf", portalHandler.GetAppInvoicePDF)
	}

	// A signed token alone is not enough: the user must still exist with the same role and
	// organization (checked at most every 30 s per user), so deleting a user takes effect quickly.
	authMiddleware := auth.MiddlewareWithCheck(jwtSecret, auth.NewLivenessCheck(
		func(ctx context.Context, userID uuid.UUID) (uuid.UUID, string, bool, error) {
			u, err := userRepo.GetByID(ctx, userID)
			if errors.Is(err, pgx.ErrNoRows) {
				return uuid.Nil, "", false, nil
			}
			if err != nil {
				return uuid.Nil, "", false, err
			}
			return u.OrganizationID, u.Role, true, nil
		}, 30*time.Second))

	r.Route("/api/v1", func(r chi.Router) {
		r.Use(authMiddleware)
		// Demo-Organisation (bekanntes Passwort): nur freigegebene Schreibzugriffe.
		r.Use(auth.DemoGuard)
		// EEG-Zugriff (Organisation + Zuweisung) zentral für alle /eegs/{eegID}/…-Routen.
		r.Use(handler.EEGAccessGuard(eegRepo))

		// EEG endpoints
		r.Get("/eegs", eegHandler.ListEEGs)
		r.Post("/eegs", eegHandler.CreateEEG)
		r.Get("/eegs/{eegID}", eegHandler.GetEEG)
		r.Put("/eegs/{eegID}", eegHandler.UpdateEEG)
		// Grußformel der Portal-Mails (eegs.mail_signature, leer = „Ihr EEG-Team").
		r.Get("/eegs/{eegID}/eda-share-type", eegHandler.GetEdaShareType)
		r.Put("/eegs/{eegID}/eda-share-type", eegHandler.PutEdaShareType)
		r.Get("/eegs/{eegID}/eda-transport", eegHandler.GetEdaTransport)
		r.Put("/eegs/{eegID}/eda-transport", eegHandler.PutEdaTransport)
		// Now-Cast: standardmäßig aus. Ohne NOWCAST_ENABLED=true gibt es diese
		// Routen nicht (404), und die Web-Oberfläche blendet Tab und Felder aus.
		if os.Getenv("NOWCAST_ENABLED") == "true" {
			r.Get("/eegs/{eegID}/nowcast/stammdaten", eegHandler.GetNowcastStammdaten)
			r.Put("/eegs/{eegID}/nowcast/standort", eegHandler.PutNowcastStandort)
			r.Get("/eegs/{eegID}/nowcast/kapazitaet", eegHandler.GetNowcastKapazitaet)
			r.Get("/eegs/{eegID}/nowcast/freigabe", eegHandler.GetNowcastFreigabe)
			r.Post("/eegs/{eegID}/nowcast/freigabe", eegHandler.PostNowcastFreigabe)
			r.Delete("/eegs/{eegID}/nowcast/freigabe", eegHandler.DeleteNowcastFreigabe)
			r.Get("/eegs/{eegID}/meter-points/{meterPointID}/anlage", eegHandler.GetMeterPointAnlage)
			r.Put("/eegs/{eegID}/meter-points/{meterPointID}/anlage", eegHandler.PutMeterPointAnlage)
		}
		r.Get("/eegs/{eegID}/mail-settings", eegHandler.GetMailSettings)
		r.Put("/eegs/{eegID}/mail-settings", eegHandler.PutMailSettings)
		r.Get("/eegs/{eegID}/smtp-auth", eegHandler.GetSMTPAuth)
		r.Put("/eegs/{eegID}/smtp-auth", eegHandler.PutSMTPAuth)
		r.Post("/eegs/{eegID}/smtp-auth/test", eegHandler.TestSMTPAuth)
		r.Delete("/eegs/{eegID}", eegHandler.DeleteEEG)
		r.Get("/eegs/{eegID}/members", eegHandler.ListMembers)

		// Gap alert
		r.Get("/eegs/{eegID}/gap-alerts", eegHandler.ListGapAlerts)

		// Import / Export endpoints
		r.Post("/eegs/{eegID}/import/stammdaten", importHandler.ImportStammdaten)
		r.Get("/eegs/{eegID}/import/stammdaten/template", importHandler.StammdatenTemplate)
		r.Post("/eegs/{eegID}/import/energiedaten", importHandler.ImportEnergieDaten)
		r.Post("/eegs/{eegID}/import/energiedaten/preview", importHandler.PreviewEnergieDaten)
		r.Get("/eegs/{eegID}/readings/coverage", importHandler.GetCoverage)
		r.Get("/eegs/{eegID}/export/stammdaten", eegHandler.ExportStammdaten)
		r.Get("/eegs/{eegID}/logo", eegHandler.GetLogo)
		r.Post("/eegs/{eegID}/logo", eegHandler.UploadLogo)
		r.Post("/eegs/{eegID}/invoice-design/preview", eegHandler.PreviewInvoiceDesign)

		// Billing endpoints
		r.Post("/eegs/{eegID}/billing/run", billingHandler.RunBilling)
		r.Get("/eegs/{eegID}/billing/runs", billingHandler.ListBillingRuns)
		r.Get("/eegs/{eegID}/billing/runs/{runID}/invoices", billingHandler.ListInvoicesByRun)
		r.Get("/eegs/{eegID}/billing/runs/{runID}/zip", billingHandler.ZipBillingRun)
		r.Get("/eegs/{eegID}/billing/runs/{runID}/export", billingHandler.ExportBillingRun)
		r.Post("/eegs/{eegID}/billing/runs/{runID}/send-all", billingHandler.SendAllInvoices)
		r.Post("/eegs/{eegID}/billing/runs/{runID}/send-preview", billingHandler.SendPreview)
		r.Post("/eegs/{eegID}/billing/runs/{runID}/finalize", billingHandler.FinalizeBillingRun)
		r.Delete("/eegs/{eegID}/billing/runs/{runID}", billingHandler.DeleteBillingRun)
		r.Post("/eegs/{eegID}/billing/runs/{runID}/cancel", billingHandler.CancelBillingRun)
		r.Get("/eegs/{eegID}/invoices", billingHandler.ListInvoices)
		r.Post("/eegs/{eegID}/invoices/send-all", billingHandler.SendAllInvoices)
		r.Get("/eegs/{eegID}/invoices/{invoiceID}/pdf", billingHandler.GetInvoicePDF)
		r.Patch("/eegs/{eegID}/invoices/{invoiceID}/status", billingHandler.UpdateInvoiceStatus)
		r.Patch("/eegs/{eegID}/invoices/{invoiceID}/sepa-return", billingHandler.SetSepaReturn)
		r.Post("/eegs/{eegID}/invoices/{invoiceID}/resend", billingHandler.ResendInvoice)

		// Member CRUD
		r.Post("/eegs/{eegID}/members", memberHandler.CreateMember)
		r.Get("/eegs/{eegID}/members/{memberID}", memberHandler.GetMember)
		r.Put("/eegs/{eegID}/members/{memberID}", memberHandler.UpdateMember)
		r.Delete("/eegs/{eegID}/members/{memberID}", memberHandler.DeleteMember)
		r.Post("/eegs/{eegID}/members/{memberID}/austritt", memberHandler.Austritt)
		r.Get("/eegs/{eegID}/members/{memberID}/sepa-mandat", memberHandler.DownloadSepaMandat)
		r.Get("/eegs/{eegID}/members/{memberID}/sepa-mandat/history", memberHandler.GetSepaMandatHistory)
		r.Get("/eegs/{eegID}/members/next-kundenkonto", memberHandler.NextKundenkontoSuggestion)
		r.Post("/eegs/{eegID}/members/bulk-kundenkonto", memberHandler.BulkAssignKundenkonto)
		r.Post("/eegs/{eegID}/members/bulk-tariff-plan", memberHandler.BulkAssignTariffPlan)

		// Meter point CRUD
		r.Post("/eegs/{eegID}/members/{memberID}/meter-points", meterPointHandler.CreateMeterPoint)
		r.Get("/eegs/{eegID}/meter-points/{meterPointID}", meterPointHandler.GetMeterPoint)
		r.Put("/eegs/{eegID}/meter-points/{meterPointID}", meterPointHandler.UpdateMeterPoint)
		r.Delete("/eegs/{eegID}/meter-points/{meterPointID}", meterPointHandler.DeleteMeterPoint)
		r.Get("/eegs/{eegID}/meter-points/{meterPointID}/history", meterPointHandler.GetMeterPointHistory)
		r.Get("/eegs/{eegID}/meter-points/{meterPointID}/readings", meterPointHandler.GetMeterPointReadings)

		// Stats + EDA messages
		r.Get("/eegs/{eegID}/stats", statsHandler.GetStats)
		r.Get("/eegs/{eegID}/eda/messages", statsHandler.GetEDAMessages)
		r.Get("/eegs/{eegID}/eda/messages/{msgID}/xml", statsHandler.GetEDAMessageXML)
		r.Get("/eegs/{eegID}/eda/processes/{processID}/messages", statsHandler.GetEDAProcessMessages)

		// EDA process management
		r.Get("/eegs/{eegID}/eda/processes", edaHandler.ListProcesses)
		r.Get("/eegs/{eegID}/eda/netzbetreiber", edaHandler.ListActiveNetzbetreiber)
		r.Post("/eegs/{eegID}/eda/anmeldung", edaHandler.Anmeldung)
		r.Post("/eegs/{eegID}/eda/teilnahmefaktor", edaHandler.TeilnahmefaktorAendern)
		r.Post("/eegs/{eegID}/eda/zaehlerstandsgang", edaHandler.ZaehlerstandsgangAnfordern)
		r.Get("/eegs/{eegID}/eda/zaehlerstandsgang/perioden", edaHandler.ZaehlerstandsgangPerioden)
		r.Get("/eegs/{eegID}/eda/zaehlerstandsgang/fehlende-daten", edaHandler.FehlendeDatenPreview)
		r.Post("/eegs/{eegID}/eda/widerruf", edaHandler.WiderrufEEG)
		r.Post("/eegs/{eegID}/eda/podlist", edaHandler.PODList)
		r.Get("/eegs/{eegID}/eda/podlist/reconcile", edaHandler.PODListReconcile)
		r.Post("/eegs/{eegID}/eda/podlist/apply", edaHandler.PODListApply)
		r.Get("/eegs/{eegID}/eda/errors", edaHandler.ListErrors)
		r.Post("/eegs/{eegID}/eda/poll-now", edaHandler.PollNow)
		r.Get("/eda/worker-status", edaHandler.GetWorkerStatus)

		// SEPA payment files
		r.Get("/eegs/{eegID}/sepa/pain001", sepaHandler.DownloadPain001)
		r.Get("/eegs/{eegID}/sepa/pain008", sepaHandler.DownloadPain008)
		r.Post("/eegs/{eegID}/sepa/camt054", sepaHandler.ImportCAMT054)
		r.Post("/eegs/{eegID}/billing/camt053", sepaHandler.ImportBillingCAMT053)

		// Report endpoints
		r.Get("/eegs/{eegID}/reports/energy", reportHandler.GetMonthlyEnergy)
		r.Get("/eegs/{eegID}/reports/members", reportHandler.GetMemberStats)
		r.Get("/eegs/{eegID}/reports/annual", reportHandler.GetAnnualReport)
		// Schalter für den Portal-Tab „Lastspitze“.
		r.Get("/eegs/{eegID}/load-peaks/settings", eegHandler.GetLoadPeakSettings)
		r.Put("/eegs/{eegID}/load-peaks/settings", eegHandler.PutLoadPeakSettings)
		// Portal-Erweiterungen: zusätzliche Tabs im Mitgliederportal (Liste ohne Schlüssel;
		// Anlegen, Ändern, Schlüssel erneuern und Löschen nur für Admins).
		r.Get("/eegs/{eegID}/portal-extensions", eegHandler.ListPortalExtensions)
		r.Post("/eegs/{eegID}/portal-extensions", eegHandler.CreatePortalExtension)
		r.Put("/eegs/{eegID}/portal-extensions/{extensionID}", eegHandler.UpdatePortalExtension)
		r.Post("/eegs/{eegID}/portal-extensions/{extensionID}/rotate-secret", eegHandler.RotatePortalExtensionSecret)
		r.Delete("/eegs/{eegID}/portal-extensions/{extensionID}", eegHandler.DeletePortalExtension)
		r.Get("/eegs/{eegID}/energy/summary", reportHandler.GetEnergySummary)
		r.Get("/eegs/{eegID}/energy/members", reportHandler.GetRawMemberEnergy)

		// Search
		r.Get("/eegs/{eegID}/search", searchHandler.Search)

		// Backup / Restore
		r.Get("/eegs/{eegID}/backup", backupHandler.Export)
		r.Post("/eegs/{eegID}/restore", backupHandler.Restore)

		// Accounting / DATEV export
		r.Get("/eegs/{eegID}/accounting/export", accountingHandler.Export)

		// Tariff schedules (EEG-wide default)
		r.Get("/eegs/{eegID}/tariffs", tariffHandler.ListSchedules)
		r.Post("/eegs/{eegID}/tariffs", tariffHandler.CreateSchedule)
		r.Get("/eegs/{eegID}/tariffs/{scheduleID}", tariffHandler.GetSchedule)
		r.Put("/eegs/{eegID}/tariffs/{scheduleID}", tariffHandler.UpdateSchedule)
		r.Delete("/eegs/{eegID}/tariffs/{scheduleID}", tariffHandler.DeleteSchedule)
		r.Put("/eegs/{eegID}/tariffs/{scheduleID}/entries", tariffHandler.SetEntries)
		r.Post("/eegs/{eegID}/tariffs/{scheduleID}/activate", tariffHandler.ActivateSchedule)
		r.Delete("/eegs/{eegID}/tariffs/{scheduleID}/activate", tariffHandler.DeactivateSchedule)
		r.Post("/eegs/{eegID}/tariffs/{scheduleID}/default", tariffHandler.SetDefaultSchedule)

		// Tariff schedules (member-specific Individualtarife) — same handlers, memberID scopes them
		r.Get("/eegs/{eegID}/members/{memberID}/tariffs", tariffHandler.ListSchedules)
		r.Post("/eegs/{eegID}/members/{memberID}/tariffs", tariffHandler.CreateSchedule)
		r.Get("/eegs/{eegID}/members/{memberID}/tariffs/{scheduleID}", tariffHandler.GetSchedule)
		r.Put("/eegs/{eegID}/members/{memberID}/tariffs/{scheduleID}", tariffHandler.UpdateSchedule)
		r.Delete("/eegs/{eegID}/members/{memberID}/tariffs/{scheduleID}", tariffHandler.DeleteSchedule)
		r.Put("/eegs/{eegID}/members/{memberID}/tariffs/{scheduleID}/entries", tariffHandler.SetEntries)
		r.Post("/eegs/{eegID}/members/{memberID}/tariffs/{scheduleID}/activate", tariffHandler.ActivateSchedule)
		r.Delete("/eegs/{eegID}/members/{memberID}/tariffs/{scheduleID}/activate", tariffHandler.DeactivateSchedule)

		// Zusatzzähler (manually-read submeters, not Netzbetreiber smart meters)
		r.Get("/eegs/{eegID}/members/{memberID}/extra-meters", extraMeterHandler.ListExtraMeters)
		r.Post("/eegs/{eegID}/members/{memberID}/extra-meters", extraMeterHandler.CreateExtraMeter)
		r.Put("/eegs/{eegID}/members/{memberID}/extra-meters/{id}", extraMeterHandler.UpdateExtraMeter)
		r.Delete("/eegs/{eegID}/members/{memberID}/extra-meters/{id}", extraMeterHandler.DeleteExtraMeter)
		r.Get("/eegs/{eegID}/members/{memberID}/extra-meters/{id}/readings", extraMeterHandler.ListReadings)
		r.Post("/eegs/{eegID}/members/{memberID}/extra-meters/{id}/readings", extraMeterHandler.CreateReading)
		r.Put("/eegs/{eegID}/members/{memberID}/extra-meters/{id}/readings/{readingID}", extraMeterHandler.UpdateReading)
		r.Delete("/eegs/{eegID}/members/{memberID}/extra-meters/{id}/readings/{readingID}", extraMeterHandler.DeleteReading)

		// Onboarding (approve triggers full member creation + EDA)
		r.Get("/eegs/{eegID}/onboarding", onboardingHandler.ListOnboarding)
		r.Post("/eegs/{eegID}/onboarding/manual", onboardingHandler.CreateManualOnboarding)
		r.Get("/eegs/{eegID}/onboarding/{id}", onboardingHandler.GetOnboardingByID)
		r.Patch("/eegs/{eegID}/onboarding/{id}", onboardingHandler.UpdateOnboardingStatus)
		r.Delete("/eegs/{eegID}/onboarding/{id}", onboardingHandler.DeleteOnboarding)

		// Bulk email campaigns
		r.Get("/eegs/{eegID}/communications", memberEmailHandler.ListCampaigns)
		r.Get("/eegs/{eegID}/communications/{id}", memberEmailHandler.GetCampaign)
		r.Post("/eegs/{eegID}/communications", memberEmailHandler.SendCampaign)

		// Mitglieder werben Mitglieder (referral bonuses)
		r.Get("/eegs/{eegID}/referrals/eligible", referralHandler.ListEligible)
		r.Get("/eegs/{eegID}/referrals", referralHandler.List)
		r.Put("/eegs/{eegID}/referrals/settings", referralHandler.UpdateSettings)
		r.Post("/eegs/{eegID}/referrals/{referredMemberID}/grant-bonus", referralHandler.Grant)
		r.Delete("/eegs/{eegID}/referrals/{referredMemberID}/grant-bonus", referralHandler.CancelPending)

		// EEG documents
		r.Get("/eegs/{eegID}/documents", eegDocumentHandler.ListDocuments)
		r.Post("/eegs/{eegID}/documents", eegDocumentHandler.UploadDocument)
		r.Delete("/eegs/{eegID}/documents/{docID}", eegDocumentHandler.DeleteDocument)
		r.Patch("/eegs/{eegID}/documents/{docID}", eegDocumentHandler.PatchDocument)
		r.Get("/eegs/{eegID}/documents/{docID}/download", eegDocumentHandler.DownloadDocument)

		// Mehrfachteilnahme — meter point participation records
		r.Get("/eegs/{eegID}/participations", participationHandler.ListByEEG)
		r.Post("/eegs/{eegID}/participations", participationHandler.Create)
		r.Put("/eegs/{eegID}/participations/{id}", participationHandler.Update)
		r.Delete("/eegs/{eegID}/participations/{id}", participationHandler.Delete)

		// App-Schnittstelle Stufe 1: App-Backends der Organisation verwalten (nur Admins).
		if appConnectCfg.Enabled {
			r.Route("/app-backends", func(r chi.Router) {
				r.Use(auth.RequireAdmin)
				r.Get("/", appBackendAdminHandler.List)
				r.Post("/", appBackendAdminHandler.Create)
				r.Put("/{backendID}", appBackendAdminHandler.Update)
				r.Post("/{backendID}/rotate-key", appBackendAdminHandler.RotateKey)
				r.Post("/{backendID}/revoke", appBackendAdminHandler.Revoke)
			})
		}

		// Admin: user management (admin role required)
		r.Route("/admin", func(r chi.Router) {
			r.Use(auth.RequireAdmin)
			r.Get("/users", userHandler.ListUsers)
			r.Post("/users", userHandler.CreateUser)
			r.Get("/users/{userID}", userHandler.GetUser)
			r.Put("/users/{userID}", userHandler.UpdateUser)
			r.Delete("/users/{userID}", userHandler.DeleteUser)
			r.Get("/users/{userID}/eegs", userHandler.GetUserEEGs)
			r.Put("/users/{userID}/eegs", userHandler.SetUserEEGs)
		})

		// E/A-Buchhaltung
		r.Get("/eegs/{eegID}/ea/settings", eaHandler.GetSettings)
		r.Put("/eegs/{eegID}/ea/settings", eaHandler.UpdateSettings)
		r.Get("/eegs/{eegID}/ea/konten", eaHandler.ListKonten)
		r.Post("/eegs/{eegID}/ea/konten", eaHandler.CreateKonto)
		r.Put("/eegs/{eegID}/ea/konten/{kontoID}", eaHandler.UpdateKonto)
		r.Delete("/eegs/{eegID}/ea/konten/{kontoID}", eaHandler.DeleteKonto)
		r.Get("/eegs/{eegID}/ea/buchungen", eaHandler.ListBuchungen)
		r.Post("/eegs/{eegID}/ea/buchungen", eaHandler.CreateBuchung)
		r.Get("/eegs/{eegID}/ea/buchungen/{buchungID}", eaHandler.GetBuchung)
		r.Put("/eegs/{eegID}/ea/buchungen/{buchungID}", eaHandler.UpdateBuchung)
		r.Delete("/eegs/{eegID}/ea/buchungen/{buchungID}", eaHandler.DeleteBuchung)
		r.Get("/eegs/{eegID}/ea/buchungen/{buchungID}/changelog", eaHandler.GetBuchungChangelog)
		r.Get("/eegs/{eegID}/ea/changelog", eaHandler.ListChangelog)
		r.Post("/eegs/{eegID}/ea/belege", eaHandler.UploadBeleg)
		r.Get("/eegs/{eegID}/ea/belege/{belegID}", eaHandler.GetBeleg)
		r.Delete("/eegs/{eegID}/ea/belege/{belegID}", eaHandler.DeleteBeleg)
		r.Get("/eegs/{eegID}/ea/saldenliste", eaHandler.GetSaldenliste)
		r.Get("/eegs/{eegID}/ea/kontenblatt/{kontoID}", eaHandler.GetKontenblatt)
		r.Get("/eegs/{eegID}/ea/jahresabschluss", eaHandler.GetJahresabschluss)
		r.Get("/eegs/{eegID}/ea/buchungen/export", eaHandler.ExportBuchungenXLSX)
		r.Get("/eegs/{eegID}/ea/uva", eaHandler.ListUVA)
		r.Post("/eegs/{eegID}/ea/uva", eaHandler.CreateUVAPeriode)
		r.Delete("/eegs/{eegID}/ea/uva/{uvaID}", eaHandler.DeleteUVA)
		r.Get("/eegs/{eegID}/ea/uva/{uvaID}/kennzahlen", eaHandler.GetUVAKennzahlen)
		r.Patch("/eegs/{eegID}/ea/uva/{uvaID}/eingereicht", eaHandler.SetUVAEingereicht)
		r.Get("/eegs/{eegID}/ea/uva/{uvaID}/export", eaHandler.ExportUVAXML)
		r.Get("/eegs/{eegID}/ea/erklaerungen/u1", eaHandler.GetU1)
		r.Get("/eegs/{eegID}/ea/erklaerungen/k1", eaHandler.GetK1)
		r.Get("/eegs/{eegID}/ea/erklaerungen/k2", eaHandler.GetK2)
		r.Get("/eegs/{eegID}/ea/import/preview", eaHandler.ImportPreview)
		r.Post("/eegs/{eegID}/ea/import/rechnungen", eaHandler.ImportRechnungen)
		r.Post("/eegs/{eegID}/ea/bank/import", eaHandler.ImportBank)
		r.Get("/eegs/{eegID}/ea/bank/transaktionen", eaHandler.ListBankTransaktionen)
		r.Post("/eegs/{eegID}/ea/bank/match", eaHandler.BestaetigeMatch)
		r.Delete("/eegs/{eegID}/ea/bank/transaktionen/{transaktionID}", eaHandler.IgnoriereBankTransaktion)

		// Forecast (ML-based 7-day energy forecast)
		r.Get("/eegs/{eegID}/forecast", forecastHandler.GetForecast)
		r.Post("/eegs/{eegID}/forecast/train", forecastHandler.TriggerTraining)

		// OeMAG market price
		r.Get("/oemag/marktpreis", oemagHandler.GetMarktpreis)
		r.Post("/oemag/refresh", oemagHandler.RefreshMarktpreis)
		r.Post("/eegs/{eegID}/oemag/sync", oemagHandler.SyncEEGPrice)

		// Email log
		emailLogHandler := handler.NewEmailLogHandler(emailLogRepo, eegRepo)
		emailLogHandler.SetOutbox(emailOutboxRepo)
		r.Get("/eegs/{eegID}/email-log", emailLogHandler.List)
		r.Get("/eegs/{eegID}/email-outbox", emailLogHandler.OutboxStatus)
	})

	// Start auto-billing scheduler in background
	billingScheduler := billing.NewScheduler(eegRepo, readingRepo, billingSvc, emailLogRepo)
	go billingScheduler.Run(ctx)

	// Retry bulk mails that failed with a temporary SMTP error (provider limits).
	go mailqueue.NewSender(emailOutboxRepo, eegRepo, invoiceRepo, memberEmailRepo, emailLogRepo).Run(ctx)

	// Start gap-alert checker in background (hourly)
	gapChecker := billing.NewGapChecker(eegRepo, meterPointRepo, emailLogRepo)
	go gapChecker.Run(ctx)

	srv := &http.Server{
		Addr:         ":" + port,
		Handler:      r,
		ReadTimeout:  15 * time.Second,
		WriteTimeout: 60 * time.Second, // generous for PDF generation
		IdleTimeout:  120 * time.Second,
	}
	log.Info("starting server", "port", port)
	if err := srv.ListenAndServe(); err != nil {
		log.Error("server failed", "error", err)
		os.Exit(1)
	}
}

func getEnv(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func mustDecodeEncKey(log *slog.Logger, b64str string) []byte {
	if b64str == "" {
		log.Error("CREDENTIAL_ENCRYPTION_KEY is not set — refusing to start")
		os.Exit(1)
	}
	key, err := base64.StdEncoding.DecodeString(b64str)
	if err != nil || len(key) != 32 {
		log.Error("CREDENTIAL_ENCRYPTION_KEY must be base64-encoded exactly 32 bytes (AES-256)")
		os.Exit(1)
	}
	return key
}

// securityHeaders adds defensive HTTP headers to every response.
func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-XSS-Protection", "1; mode=block")
		w.Header().Set("Referrer-Policy", "strict-origin-when-cross-origin")
		w.Header().Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'")
		// HSTS is set by the TLS terminator (Caddy/Cloudflare); omit here so HTTP dev mode isn't broken.
		next.ServeHTTP(w, r)
	})
}
