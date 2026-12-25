package main

import (
	"context"
	"errors"
	"github.com/omniflow/omniflow/internal/analytics"
	"github.com/omniflow/omniflow/internal/telegramavatar"
	"log/slog"
	"net/http"
	"net/netip"
	"os"
	"os/signal"
	"syscall"
	"time"

	telegram "github.com/go-telegram/bot"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/omniflow/omniflow/internal/accountcheckout"
	"github.com/omniflow/omniflow/internal/accountpg"
	"github.com/omniflow/omniflow/internal/accountreferral"
	"github.com/omniflow/omniflow/internal/accountshop"
	"github.com/omniflow/omniflow/internal/accountsupport"
	"github.com/omniflow/omniflow/internal/adminauthpg"
	"github.com/omniflow/omniflow/internal/app"
	"github.com/omniflow/omniflow/internal/backup"
	"github.com/omniflow/omniflow/internal/catalogpg"
	"github.com/omniflow/omniflow/internal/commerce"
	"github.com/omniflow/omniflow/internal/commercepg"
	"github.com/omniflow/omniflow/internal/config"
	"github.com/omniflow/omniflow/internal/connectpg"
	"github.com/omniflow/omniflow/internal/customerauthpg"
	"github.com/omniflow/omniflow/internal/customerpg"
	"github.com/omniflow/omniflow/internal/database/dbgen"
	"github.com/omniflow/omniflow/internal/errorlog"
	"github.com/omniflow/omniflow/internal/fulfillment"
	"github.com/omniflow/omniflow/internal/fxrate"
	"github.com/omniflow/omniflow/internal/goodsdelivery"
	apihttp "github.com/omniflow/omniflow/internal/httpapi"
	"github.com/omniflow/omniflow/internal/importservice"
	"github.com/omniflow/omniflow/internal/installsettings"
	"github.com/omniflow/omniflow/internal/jobs"
	"github.com/omniflow/omniflow/internal/mailer"
	"github.com/omniflow/omniflow/internal/maintenance"
	"github.com/omniflow/omniflow/internal/objectstore"
	"github.com/omniflow/omniflow/internal/operator"
	"github.com/omniflow/omniflow/internal/panelpg"
	"github.com/omniflow/omniflow/internal/panelsearchpg"
	"github.com/omniflow/omniflow/internal/payments"
	"github.com/omniflow/omniflow/internal/paymentservice"
	"github.com/omniflow/omniflow/internal/platform"
	"github.com/omniflow/omniflow/internal/remnawave"
	"github.com/omniflow/omniflow/internal/remnawavesync"
	"github.com/omniflow/omniflow/internal/smartsubpg"
	"github.com/omniflow/omniflow/internal/telemetry"
	"github.com/omniflow/omniflow/internal/termsgate"
)

var version = "dev"

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	if len(os.Args) > 1 {
		code := runCommand(ctx, os.Args[1:], os.Stdout, os.Stderr)
		stop()
		os.Exit(code)
	}

	errorLog := errorlog.New(slog.NewJSONHandler(os.Stdout, nil), "api")
	logger := slog.New(errorLog)
	shutdownTracing := platform.SetupTracing(ctx, logger, os.Getenv, "api", version)
	defer func() { _ = shutdownTracing(context.Background()) }()
	cfg, err := config.Load()
	if err != nil {
		logger.Error("invalid configuration", "error", err)
		os.Exit(1)
	}

	telemetryClient := telemetry.NewClient(logger, telemetry.Config{
		Enabled:          cfg.TelemetryEnabled,
		Endpoint:         cfg.TelemetryEndpoint,
		Version:          version,
		Service:          "api",
		InstallationID:   telemetry.ResolveInstallationID(ctx, cfg.DatabaseURL, logger),
		CollectorEnabled: cfg.TelemetryCollectorEnabled,
		DatabaseURL:      cfg.DatabaseURL,
	})
	defer telemetryClient.Close()
	telemetryClient.Start(ctx)

	var metrics *platform.Metrics
	if cfg.MetricsEnabled {
		metrics = platform.NewMetrics("api")
		metrics.SetBuild(version)
		if cfg.MetricsToken == "" {
			logger.Warn("GET /metrics on the API listener is unauthenticated; " +
				"set APP_METRICS_TOKEN or block the route at the reverse proxy")
		}
	}
	health := platform.NewHealth(2*time.Second, 3*time.Second)

	runtime, closeCommerce, err := buildCommerce(ctx, logger, cfg, health, metrics)
	if err != nil {
		logger.Error("initialize commerce", "error", err)
		os.Exit(1)
	}
	defer closeCommerce()
	errorLog.Attach(ctx, runtime.pool)
	// The telemetry section can switch the heartbeat off from the panel. It
	// can never switch it on: APP_TELEMETRY_ENABLED=false means the loop above
	// never started.
	telemetryClient.SetConsent(func(ctx context.Context) bool {
		return runtime.installation.Section(ctx, "telemetry").Bool("enabled", true)
	})

	server := &http.Server{
		Addr: cfg.HTTPAddr,
		Handler: apihttp.NewRouter(logger, apihttp.RouterOptions{
			Health: health, Metrics: metrics, MetricsToken: cfg.MetricsToken,
			Commerce: runtime.handlers, Admin: runtime.admin,
			Account:           runtime.account,
			RemnawaveWebhook:  runtime.remnawaveWebhook,
			ServerStatus:      runtime.serverStatus,
			SmartSubscription: runtime.smartSubscription,
			ClientDownloads:   runtime.clientDownloads,
			CollectorEnabled:  cfg.TelemetryCollectorEnabled, Telemetry: telemetryClient, Version: version,
		}),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       90 * time.Second,
	}

	go func() {
		logger.Info("api listening", "address", cfg.HTTPAddr, "telemetry_enabled", cfg.TelemetryEnabled, "metrics_enabled", cfg.MetricsEnabled)
		if err := server.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			logger.Error("api stopped unexpectedly", "error", err)
			stop()
		}
	}()

	<-ctx.Done()
	// Stop accepting new work first, then let in-flight requests and the
	// background loops finish before the pools close.
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := server.Shutdown(shutdownCtx); err != nil {
		logger.Error("api shutdown failed", "error", err)
	}
	logger.Info("api stopped")
}

// runtimeServices is what main needs back from the commerce wiring.
type runtimeServices struct {
	handlers *apihttp.CommerceHandlers
	admin    *apihttp.AdminHandlers
	account  *apihttp.AccountHandlers
	// remnawaveWebhook is nil without APP_REMNAWAVE_WEBHOOK_SECRET.
	remnawaveWebhook *apihttp.RemnawaveWebhookHandler
	// serverStatus is nil unless APP_SERVER_STATUS_ENABLED is true.
	serverStatus *apihttp.ServerStatusHandler
	// smartSubscription serves /v1/sub/{shortUUID}, on or off.
	smartSubscription *apihttp.SmartSubscriptionHandler
	// clientDownloads serves mirrored client installers; nil without an
	// object store.
	clientDownloads *apihttp.ClientDownloadHandler
	// pool and installation are shared with main for the error log and the
	// telemetry switch.
	pool         *pgxpool.Pool
	installation *installsettings.Reader
}

func buildCommerce(ctx context.Context, logger *slog.Logger, cfg config.Config, health *platform.Health, metrics *platform.Metrics) (runtimeServices, func(), error) {
	if cfg.DatabaseURL == "" {
		return runtimeServices{}, func() {}, nil
	}
	if cfg.OperatorToken == "" || len(cfg.DataEncryptionKey) != 32 || cfg.RemnawaveURL == "" || cfg.RemnawaveToken == "" || cfg.ValkeyURL == "" {
		return runtimeServices{}, nil, errors.New("commerce requires APP_OPERATOR_TOKEN, APP_DATA_ENCRYPTION_KEY, APP_REMNAWAVE_URL, APP_REMNAWAVE_TOKEN, and APP_VALKEY_URL")
	}
	pool, err := app.OpenPool(ctx, cfg.DatabaseURL, cfg.DatabaseMaxConns)
	if err != nil {
		return runtimeServices{}, nil, err
	}
	valkeyClient, err := platform.NewValkeyClient(cfg.ValkeyURL)
	if err != nil {
		pool.Close()
		return runtimeServices{}, nil, err
	}
	closeAll := func() { valkeyClient.Close(); pool.Close() }
	installation := installsettings.New(pool, logger)
	// The api only inserts jobs, in the same transaction as the settlement that
	// requires them; the worker runs them. Commerce maintenance and payment
	// reconciliation used to run here as tickers, once per api replica; they
	// are cluster-wide periodic jobs in the worker now.
	riverClient, err := jobs.NewInsertOnlyClient(pool)
	if err != nil {
		closeAll()
		return runtimeServices{}, nil, err
	}
	core, err := app.NewCommerceCore(cfg.Commerce(), pool, riverClient, app.CommerceOptions{
		Logger: logger, Metrics: metrics,
	})
	if err != nil {
		closeAll()
		return runtimeServices{}, nil, err
	}
	commerceStore, providers, paymentService := core.Store, core.Providers, core.Payments
	remnawaveClient, err := remnawave.NewClient(cfg.RemnawaveURL, cfg.RemnawaveToken, remnawave.OptionsFromEnv(os.Getenv))
	if err != nil {
		closeAll()
		return runtimeServices{}, nil, err
	}
	if metrics != nil {
		remnawaveClient.WithObserver(metrics.ObserveRemnawave)
	}
	// Orders refuse squads the panel no longer has before anything is charged.
	commerceStore.SetSquadLister(app.SquadLister(remnawaveClient))
	customerService, err := customerpg.New(pool, cfg.DataEncryptionKey, 30*24*time.Hour)
	if err != nil {
		closeAll()
		return runtimeServices{}, nil, err
	}

	// Readiness names every dependency a request can touch. The probes are
	// cheap, cached, and never echo a connection string into the response.
	health.Register("postgres", func(probeCtx context.Context) error { return pool.Ping(probeCtx) })
	health.Register("valkey", func(probeCtx context.Context) error {
		return valkeyClient.Do(probeCtx, valkeyClient.B().Ping().Build()).Error()
	})
	health.Register("remnawave", remnawaveClient.Ping)

	// The API process owns automatic maintenance detection because it is the
	// process that already probes every dependency for readiness.
	maintenanceController := maintenance.NewController(commerceStore, health, metrics, logger, maintenance.Config{
		AutoDetect: cfg.Maintenance.AutoDetect, ProbeInterval: cfg.Maintenance.ProbeInterval,
		FailureStreak: cfg.Maintenance.FailureStreak, RecoveryStreak: cfg.Maintenance.RecoveryStreak,
	}).WithAnnouncer(operator.NewQueuedAnnouncer(pool, logger)).
		WithOverrides(func(ctx context.Context, config maintenance.Config) maintenance.Config {
			section := installation.Section(ctx, "maintenance")
			config.AutoDetect = section.Bool("autoEnable", config.AutoDetect)
			config.FailureStreak = section.Positive("failureThreshold", config.FailureStreak)
			config.NoticeRU = section.String("noticeRu", config.NoticeRU)
			config.NoticeEN = section.String("noticeEn", config.NoticeEN)
			return config
		})
	go maintenanceController.Run(ctx)

	handlers := apihttp.NewCommerceHandlers(dbgen.New(pool), catalogpg.New(pool), commerceStore, paymentService, customerService, importservice.New(pool, remnawaveClient), core.Fulfillment, platform.NewRateLimiter(valkeyClient), cfg.OperatorToken)
	handlers.WithOperations(pool, riverClient, commerceStore)

	services := runtimeServices{handlers: handlers, pool: pool, installation: installation}
	services.serverStatus = apihttp.NewServerStatusHandler(remnawaveClient, logger, os.Getenv)
	// The smart subscription: the link VPN clients import while it is on, the
	// operator's settings, and each customer's choices. The link route is
	// mounted even while the module is off, so links handed out while it was
	// on keep answering with the panel's own subscription.
	// Node geochecks are run by the worker and read here for the customer's
	// servers screen.
	smartSubscription := smartsubpg.New(pool, remnawaveClient, cfg.PublicURL, logger).
		WithChecks(smartsubpg.ValkeyChecks{Client: valkeyClient}).
		// Rule icons can be fetched by domain from logo.dev once, then served
		// by the API; without a key the operator uploads them.
		WithLogoSearch(os.Getenv("APP_LOGO_DEV_TOKEN"))
	subscriptionProxies, err := apihttp.NewTrustedProxies(cfg.AdminPanel.TrustedProxies)
	if err != nil {
		closeAll()
		return runtimeServices{}, nil, err
	}
	services.smartSubscription = apihttp.NewSmartSubscriptionHandler(
		smartSubscription, platform.NewRateLimiter(valkeyClient), subscriptionProxies, logger,
	)
	// Mirrored client installers are written by the worker into the object
	// store and served from here. Without a store there is nothing to serve,
	// and the route stays unmounted.
	clientFiles, err := objectstore.ClientDownloads(cfg.ObjectStore)
	if err != nil {
		closeAll()
		return runtimeServices{}, nil, err
	}
	if clientFiles != nil {
		services.clientDownloads = apihttp.NewClientDownloadHandler(
			connectpg.NewMirrors(pool), clientFiles, platform.NewRateLimiter(valkeyClient),
			subscriptionProxies, logger,
		)
	}
	services.remnawaveWebhook = apihttp.NewRemnawaveWebhookHandler(
		remnawavesync.NewIntake(pool, remnawavesync.IntakeOptionsFromEnv(os.Getenv)), logger,
	)
	if cfg.AdminPanel.Enabled {
		adminHandlers, adminErr := buildAdminPanel(
			ctx, logger, cfg, pool, platform.NewRateLimiter(valkeyClient), providers, health,
			core.Fulfillment, remnawaveClient, installation, commerceStore, core.Payments,
		)
		if adminErr != nil {
			closeAll()
			return runtimeServices{}, nil, adminErr
		}
		services.admin = adminHandlers
		adminHandlers.WithSmartSubscription(smartSubscription)
		// Named API tokens reach a set of the panel's handlers under
		// /v1/admin, acting as the operator who made the token.
		handlers.WithMachineRoutes(adminHandlers.MountMachine)
		mcpServer, mcpErr := adminHandlers.MCPHandler()
		if mcpErr != nil {
			closeAll()
			return runtimeServices{}, nil, mcpErr
		}
		handlers.WithMCP(mcpServer)
	}
	if cfg.CustomerPanel.Enabled {
		accountHandlers, identity, accountErr := buildCustomerPanel(
			logger, cfg, pool, platform.NewRateLimiter(valkeyClient), remnawaveClient,
			commerceStore, paymentService, smartSubscription,
		)
		if accountErr != nil {
			closeAll()
			return runtimeServices{}, nil, accountErr
		}
		services.account = accountHandlers
		// How the panel behaves inside Telegram: full screen, and the lite
		// navigation. Read per request, so a save in the panel applies within
		// the settings cache period.
		accountHandlers.SetMiniApp(func(ctx context.Context) apihttp.MiniAppSettings {
			bot := installation.Section(ctx, "bot")
			return apihttp.MiniAppSettings{
				Fullscreen: bot.Bool("miniAppFullscreen", false),
				Lite:       bot.Bool("miniAppLite", false),
			}
		})
		// The operator panel manages the customer sign-in providers, so it needs
		// the same service the customer surface authenticates against.
		if services.admin != nil {
			services.admin.WithCustomerAuth(identity)
		}
	}
	growth, err := buildGrowth(logger, cfg, pool, commerceStore, paymentService)
	if err != nil {
		closeAll()
		return runtimeServices{}, nil, err
	}
	if services.admin != nil {
		services.admin.WithGrowth(growth)
	}
	if services.account != nil {
		services.account.WithGrowth(growth)
		services.account.WithTermsGate(termsgate.New(pool).WithTermsURL(cfg.TermsURL))
	}
	// Business analytics: the panel's subscription, acquisition, traffic
	// history, and satisfaction reports, and the customer panel's funnel steps.
	businessAnalytics := analytics.New(pool)
	if services.admin != nil {
		services.admin.WithAnalytics(businessAnalytics)
	}
	if services.account != nil {
		services.account.WithAnalytics(businessAnalytics)
	}
	return services, closeAll, nil
}

// buildAdminPanel wires the operator panel API.
//
// It reuses APP_DATA_ENCRYPTION_KEY, already validated as 32 bytes by the
// commerce precondition above, to seal TOTP secrets.
func buildAdminPanel(
	ctx context.Context, logger *slog.Logger, cfg config.Config, pool *pgxpool.Pool,
	limiter *platform.RateLimiter, providers []payments.Provider, health *platform.Health,
	fulfillmentService *fulfillment.Service, remnawaveClient *remnawave.Client,
	installation *installsettings.Reader, commerceStore *commercepg.Store, paymentService *paymentservice.Service,
) (*apihttp.AdminHandlers, error) {
	supportFiles, err := objectstore.SupportAttachments(cfg.ObjectStore, cfg.SupportAttachmentDir)
	if err != nil {
		return nil, err
	}
	// The public URL is what a passkey is bound to. Without one the service
	// leaves passkeys off rather than minting credentials the browser will
	// later decline to offer, which is a failure with no error message.
	service, err := adminauthpg.New(pool, cfg.DataEncryptionKey, adminauthpg.Options{
		PublicURL: cfg.PublicURL, ServiceName: cfg.AdminPanel.Issuer,
		SessionOverrides: func(ctx context.Context) (time.Duration, time.Duration) {
			security := installation.Section(ctx, "security")
			return security.Duration("sessionIdleMinutes", time.Minute, 0),
				security.Duration("sessionAbsoluteHours", time.Hour, 0)
		},
	})
	if err != nil {
		return nil, err
	}
	operations, err := panelpg.New(pool, cfg.DataEncryptionKey, panelpg.Options{
		AIAllowPrivateNetwork: cfg.AIAllowPrivateNetwork,
	})
	if err != nil {
		return nil, err
	}
	operations.WithPaymentCredit(paymentService)
	operations.SetOperatorTelegramIDs(cfg.OperatorTelegramIDs)
	seedCommerceSettings(ctx, logger, operations, cfg)
	search, err := panelsearchpg.New(pool, cfg.DataEncryptionKey)
	if err != nil {
		return nil, err
	}
	proxies, err := apihttp.NewTrustedProxies(cfg.AdminPanel.TrustedProxies)
	if err != nil {
		return nil, err
	}
	if !cfg.AdminPanel.CookieSecure {
		// Worth a loud line in the log: a session cookie without Secure can be
		// captured off any plain-HTTP request to the same host.
		logger.Warn("admin session cookie is not marked Secure; use this only for local development")
	}
	issueSetupTokenIfNeeded(logger, service)
	avatars := newAvatarSource(logger, cfg, pool)
	return apihttp.NewAdminHandlers(apihttp.AdminOptions{
		Service: service, Limiter: limiter, Logger: logger, Proxies: proxies,
		Operations: operations, Providers: paymentservice.Index(providers), Health: health,
		Fulfillment: fulfillmentService, Remnawave: remnawaveClient, Avatars: avatars,
		CookieSecure: cfg.AdminPanel.CookieSecure, Issuer: cfg.AdminPanel.Issuer,
		Version: version, UpdateFeedURL: cfg.UpdateFeedURL,
		// The desk reads customer uploads from the same store the customer API
		// writes them to and the bot copies Telegram files into.
		SupportAttachments: supportFiles,
		ClientMirroring:    cfg.ObjectStore.Enabled(),
		Search:             search,
		Stars:              starsShopOptions(logger, cfg, pool),
		Installation:       installation,
		Imports:            importservice.New(pool, remnawaveClient),
		Commerce:           commerceStore,
		Payments:           paymentService,
		Backups: backup.New(pool, logger, backup.Config{
			Enabled: len(cfg.Backup.EncryptionKey) == 32, Directory: cfg.Backup.Directory,
			Retention: cfg.Backup.Retention, EncryptionKey: cfg.Backup.EncryptionKey, DatabaseURL: cfg.DatabaseURL,
		}),
	}), nil
}

// starsShopOptions builds the registry the panel reads the direct Fragment
// provider through. It is its own registry rather than the customer panel's
// because the two panels are built independently; the TON API rate limit is
// process-wide either way, so they share one request budget.
func starsShopOptions(logger *slog.Logger, cfg config.Config, pool *pgxpool.Pool) apihttp.StarsShopOptions {
	registry, err := goodsdelivery.NewRegistry(pool, cfg.DataEncryptionKey, cfg.DefaultCurrency)
	if err != nil {
		logger.Warn("stars shop panel disabled", "error", err)
		return apihttp.StarsShopOptions{}
	}
	registry.WithFragmentDirect(goodsdelivery.DirectOptionsFrom(cfg.Fragment, cfg.DefaultCurrency, logger))
	return apihttp.StarsShopOptions{
		Registry: registry, Currency: cfg.DefaultCurrency,
		WalletVersion: cfg.Fragment.WalletVersion, TONAPIProvider: cfg.Fragment.TONAPIProvider,
		TONAPIRPS: cfg.Fragment.TONAPIRPS, WalletLowStars: cfg.Fragment.WalletLowStars,
		VPNOffer: cfg.Fragment.VPNOffer,
	}
}

// buildCustomerPanel wires the customer web API.
//
// It reuses APP_DATA_ENCRYPTION_KEY, already validated as 32 bytes above, to
// seal OIDC client secrets and the sign-in flow cookie. The Telegram bot token
// is what verifies a login-widget or Mini App payload; without one the panel
// still runs and simply does not offer that route.
func buildCustomerPanel(
	logger *slog.Logger, cfg config.Config, pool *pgxpool.Pool,
	limiter *platform.RateLimiter, remnawaveClient *remnawave.Client,
	commerceStore *commercepg.Store, paymentService *paymentservice.Service,
	smartSubscription *smartsubpg.Service,
) (*apihttp.AccountHandlers, *customerauthpg.Service, error) {
	// E-mail sign-in needs a mail transport and the contact sealer, so an
	// address typed into the form is looked up exactly as it was stored.
	var emailSignIn *customerauthpg.EmailSignInOptions
	mailSettings, err := config.LoadMail()
	if err != nil {
		return nil, nil, err
	}
	disposable := mailer.NewDisposableChecker(mailSettings.BlockedDomains)
	if cfg.CustomerPanel.EmailSignIn {
		sender, mailErr := mailer.New(mailer.Config{
			Transport: mailSettings.Transport, From: mailSettings.From, ResendAPIKey: mailSettings.ResendAPIKey,
			SMTPHost: mailSettings.SMTPHost, SMTPPort: mailSettings.SMTPPort, SMTPUsername: mailSettings.SMTPUsername,
			SMTPPassword: mailSettings.SMTPPassword, SMTPSecurity: mailSettings.SMTPSecurity,
		})
		switch {
		case errors.Is(mailErr, mailer.ErrNotConfigured):
		case mailErr != nil:
			return nil, nil, mailErr
		default:
			contacts, contactsErr := customerpg.New(pool, cfg.DataEncryptionKey, 30*24*time.Hour)
			if contactsErr != nil {
				return nil, nil, contactsErr
			}
			emailSignIn = &customerauthpg.EmailSignInOptions{Contacts: contacts, Mailer: sender, Disposable: disposable}
		}
	}
	access := installsettings.New(pool, logger)
	identity, err := customerauthpg.New(pool, cfg.DataEncryptionKey, customerauthpg.Options{
		TelegramBotToken: cfg.TelegramToken,
		MagicLinkEnabled: cfg.CustomerPanel.MagicLinkEnabled,
		PublicURL:        cfg.PublicURL,
		EmailSignIn:      emailSignIn,
		// Invite-only or closed registration: the web has no invitation link
		// to carry, so only existing customers sign in there.
		SignupAllowed: func(ctx context.Context) bool {
			return access.Section(ctx, "access").String("mode", "open") == "open"
		},
	})
	if err != nil {
		return nil, nil, err
	}
	// The account read model records device removals and link rotations in the
	// same log the identity adapter writes sign-ins to, so the customer reads one
	// history rather than two partial ones.
	connectSettings, err := commerce.ConnectSettingsFromEnv(os.Getenv)
	if err != nil {
		return nil, nil, err
	}
	// The account reads the subscription link through the smart subscription,
	// which hands out its own link while the module is on.
	linkedPanel := smartsubpg.LinkedPanel{Client: remnawaveClient, Links: smartSubscription}
	account, err := accountpg.New(pool, linkedPanel, accountpg.Options{
		Logger: logger, Connect: connectSettings, RecoveryWindow: cfg.RecoveryWindow,
		Security: accountpg.SecurityRecorderFunc(func(
			ctx context.Context, customerID, event string,
			request accountpg.SecurityRequest, metadata map[string]any,
		) error {
			return identity.RecordSecurityEvent(ctx, customerID, event, customerauthpg.RequestContext{
				IP: parseAddress(request.IP), UserAgent: request.UserAgent, RequestID: request.RequestID,
			}, metadata)
		}),
	})
	if err != nil {
		return nil, nil, err
	}
	proxies, err := apihttp.NewTrustedProxies(cfg.AdminPanel.TrustedProxies)
	if err != nil {
		return nil, nil, err
	}
	if !cfg.CustomerPanel.CookieSecure {
		logger.Warn("customer session cookie is not marked Secure; use this only for local development")
	}
	if cfg.CustomerPanel.MagicLinkEnabled && cfg.PublicURL == "" {
		return nil, nil, errors.New("APP_PUBLIC_URL is required when the customer magic-link fallback is enabled")
	}

	giftContacts, err := customerpg.New(pool, cfg.DataEncryptionKey, 30*24*time.Hour)
	if err != nil {
		return nil, nil, err
	}
	checkout, err := accountcheckout.New(pool, commerceStore, paymentService, accountcheckout.Options{
		Logger: logger, Contacts: giftContacts,
		Settings: accountcheckout.Settings{
			Currency: cfg.DefaultCurrency, PublicURL: cfg.PublicURL, TermsURL: cfg.TermsURL,
			RecoveryWindow: cfg.RecoveryWindow, MinimumTrialAccountAge: cfg.MinimumTrialAccountAge,
			MultiSubscription: cfg.Subscriptions.MultiEnabled,
		},
	})
	if err != nil {
		return nil, nil, err
	}
	files, err := objectstore.SupportAttachments(cfg.ObjectStore, cfg.SupportAttachmentDir)
	if err != nil {
		return nil, nil, err
	}
	support, err := accountsupport.New(pool, accountsupport.Options{
		Logger: logger, Attachments: files,
	})
	if err != nil {
		return nil, nil, err
	}
	// The contact key is the installation's own data key, already validated as 32
	// bytes by the commerce precondition. It has to be the same one customerpg
	// uses: a contact added from the panel must collide with one added through
	// the operator API under UNIQUE (kind, value_fingerprint), and that only
	// happens when both derive the fingerprint from the same key.
	referral, err := accountreferral.New(pool, accountreferral.Options{
		PublicURL: cfg.PublicURL, EncryptionKey: cfg.DataEncryptionKey, Logger: logger, Disposable: disposable,
	})
	if err != nil {
		return nil, nil, err
	}
	// The shop needs the encryption key to unseal a gateway credential before it
	// can quote a price. The key is already validated as 32 bytes by the commerce
	// precondition, so the registry is always available here; the bot's
	// conditional exists because the bot may run without a key at all.
	goodsRegistry, err := goodsdelivery.NewRegistry(pool, cfg.DataEncryptionKey, cfg.DefaultCurrency)
	if err != nil {
		return nil, nil, err
	}
	goodsRegistry.WithFragmentDirect(goodsdelivery.DirectOptionsFrom(cfg.Fragment, cfg.DefaultCurrency, logger))
	goodsRegistry.WithSteamProviders(cfg.PlayWallet, cfg.Nervixy, fxrate.New(pool, fxrate.Options{}).DollarRate)
	// A Steam top-up provider appears in the panel's provider list only once
	// its key is in the environment, switched off until an operator enables it.
	listCtx, cancelList := context.WithTimeout(context.Background(), 10*time.Second)
	if listErr := goodsRegistry.EnsureSteamProvidersListed(listCtx); listErr != nil {
		logger.Warn("steam top-up providers could not be listed", "error", listErr)
	}
	cancelList()
	shop, err := accountshop.New(pool, commerceStore, paymentService, goodsRegistry, accountshop.Options{
		Logger:   logger,
		Settings: accountshop.Settings{Currency: cfg.DefaultCurrency, PublicURL: cfg.PublicURL},
	})
	if err != nil {
		return nil, nil, err
	}

	return apihttp.NewAccountHandlers(apihttp.AccountOptions{
		Auth: identity, Account: account, Limiter: limiter, Logger: logger, Proxies: proxies,
		Checkout: checkout, Shop: shop, Support: support, Referral: referral,
		Avatars:      newAvatarSource(logger, cfg, pool),
		Chat:         newChatRemover(logger, cfg),
		CookieSecure: cfg.CustomerPanel.CookieSecure,
	}).WithSmartSubscription(smartSubscription), identity, nil
}

// parseAddress converts a rendered client address back for storage, yielding nil
// for anything unparseable so a malformed value is recorded as "not observed"
// rather than as a placeholder somebody might read as real.
func parseAddress(value string) *netip.Addr {
	address, err := netip.ParseAddr(value)
	if err != nil {
		return nil
	}
	return &address
}

// providerIndex keys the configured adapters by name so the panel can publish
// what each one declares about storing a payment method.

// seedCommerceSettings writes the wallet and subscription policy into the
// database the first time the panel starts.
//
// Seeding from the environment rather than from the schema defaults means the
// limits an operator configured there are the starting point; afterwards the
// row is authoritative and only the panel changes it.
//
// A failure here never blocks startup: the panel simply shows no settings yet,
// and the next start tries again.
func seedCommerceSettings(
	ctx context.Context, logger *slog.Logger, operations *panelpg.Service, cfg config.Config,
) {
	seedCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	if _, err := operations.EnsureCommerceSettings(seedCtx, panelpg.CommerceSettings{
		TopUp: panelpg.TopUpSettings{
			Enabled:          cfg.TopUp.Enabled,
			Currency:         cfg.DefaultCurrency,
			PresetsMinor:     cfg.TopUp.Presets,
			MinimumMinor:     cfg.TopUp.MinimumMinor,
			MaximumMinor:     cfg.TopUp.MaximumMinor,
			WindowSeconds:    int64(cfg.TopUp.Window.Seconds()),
			WindowLimitMinor: cfg.TopUp.WindowLimitMinor,
		},
		Subscriptions: panelpg.SubscriptionSettings{
			MultiEnabled:   cfg.Subscriptions.MultiEnabled,
			MaxPerCustomer: int32(cfg.Subscriptions.MaxPerCustomer),
		},
	}); err != nil {
		logger.Warn("commerce settings could not be seeded; the panel will show none yet", "error", err)
	}
}

// issueSetupTokenIfNeeded prints a one-time bootstrap token when an
// installation has no operator account yet.
//
// The token goes to the log rather than to an HTTP response, because at this
// point nothing can authenticate and an endpoint that handed it out would give
// it to anyone who asked. It is issued only while no operator exists, so a
// restart of an established installation prints nothing.
//
// A failure here never blocks startup: the API is still useful without the
// panel, and the operator can restart to try again.
func issueSetupTokenIfNeeded(logger *slog.Logger, service *adminauthpg.Service) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	state, err := service.BootstrapStatus(ctx)
	if err != nil {
		logger.Warn("could not determine admin setup state", "error", err)
		return
	}
	if !state.Required {
		return
	}

	token, err := service.IssueSetupToken(ctx)
	if err != nil {
		if errors.Is(err, adminauthpg.ErrBootstrapClosed) {
			return
		}
		logger.Warn("could not issue an admin setup token", "error", err)
		return
	}
	logger.Warn(
		"no administrator exists yet; redeem this one-time setup token at /admin/setup",
		"token", token,
		"expires_in", adminauthpg.SetupTokenTTL.String(),
	)
}

// newAvatarSource builds the Telegram photo source both panels serve from,
// backed by the database; nil without a bot token.
func newAvatarSource(logger *slog.Logger, cfg config.Config, pool *pgxpool.Pool) apihttp.AvatarSource {
	source, err := telegramavatar.New(cfg.TelegramToken, cfg.TelegramTransport)
	if err != nil {
		logger.Warn("telegram avatars are unavailable", "error", err)
		return nil
	}
	if source == nil {
		return nil
	}
	return avatarAdapter{source.WithStore(telegramavatar.NewPostgresStore(pool))}
}

// newChatRemover builds the Bot API client that deletes a spent sign-in link's
// message; nil without a bot token.
func newChatRemover(logger *slog.Logger, cfg config.Config) apihttp.ChatMessageRemover {
	if cfg.TelegramToken == "" {
		return nil
	}
	options := append(app.TelegramOptions(cfg.TelegramTransport), telegram.WithSkipGetMe())
	client, err := telegram.New(cfg.TelegramToken, options...)
	if err != nil {
		logger.Warn("sign-in link messages will not be deleted", "error", err)
		return nil
	}
	return chatRemover{client}
}

type chatRemover struct{ client *telegram.Bot }

func (remover chatRemover) DeleteMessage(ctx context.Context, chatID int64, messageID int) error {
	_, err := remover.client.DeleteMessage(ctx, &telegram.DeleteMessageParams{
		ChatID: chatID, MessageID: messageID,
	})
	return err
}

// avatarAdapter maps the Telegram source's "no photo" onto the one the panel
// handler recognises, so neither package imports the other.
type avatarAdapter struct{ source *telegramavatar.Source }

func (adapter avatarAdapter) Avatar(ctx context.Context, telegramID int64) ([]byte, error) {
	data, err := adapter.source.Avatar(ctx, telegramID)
	if errors.Is(err, telegramavatar.ErrNoAvatar) {
		return nil, apihttp.ErrNoAvatar
	}
	return data, err
}
