// Package app is the composition root: it builds every dependency exactly once
// and wires modules together ("manual dependency injection"). Nothing else in
// the codebase constructs infrastructure — that keeps modules testable.
package app

import (
	"context"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/redis/go-redis/v9"

	"github.com/Arman9444/ServiceSphere/internal/auth"
	"github.com/Arman9444/ServiceSphere/internal/booking"
	"github.com/Arman9444/ServiceSphere/internal/catalog"
	"github.com/Arman9444/ServiceSphere/internal/events"
	"github.com/Arman9444/ServiceSphere/internal/jobs"
	"github.com/Arman9444/ServiceSphere/internal/notification"
	"github.com/Arman9444/ServiceSphere/internal/payment"
	"github.com/Arman9444/ServiceSphere/internal/platform/cache"
	"github.com/Arman9444/ServiceSphere/internal/platform/config"
	"github.com/Arman9444/ServiceSphere/internal/platform/database"
	"github.com/Arman9444/ServiceSphere/internal/platform/mailer"
	"github.com/Arman9444/ServiceSphere/internal/platform/pubsub"
	"github.com/Arman9444/ServiceSphere/internal/platform/ratelimit"
	"github.com/Arman9444/ServiceSphere/internal/platform/storage"
	"github.com/Arman9444/ServiceSphere/internal/provider"
	"github.com/Arman9444/ServiceSphere/internal/user"
	"github.com/Arman9444/ServiceSphere/migrations"
)

type App struct {
	Cfg     *config.Config
	Log     *slog.Logger
	Pool    *pgxpool.Pool
	Redis   *redis.Client // nil when REDIS_URL is empty
	Cache   cache.Cache
	Limiter ratelimit.Limiter
	Broker  pubsub.Broker
	Storage *storage.Local
	Mailer  mailer.Mailer

	Queue      *jobs.Queue
	Dispatcher *events.Dispatcher

	Tokens        *auth.TokenIssuer
	Auth          *auth.Service
	AuthMW        *auth.Middleware
	Users         *user.Service
	Providers     *provider.Service
	Catalog       *catalog.Service
	Bookings      *booking.Service
	Payments      *payment.Service
	Notifications *notification.Service

	modules // review, support, search, analytics, fraud and AI services (modules.go)
}

// New connects to infrastructure, runs migrations and builds all services.
func New(ctx context.Context, cfg *config.Config, log *slog.Logger) (*App, error) {
	a := &App{Cfg: cfg, Log: log}

	pool, err := database.Connect(ctx, cfg.DatabaseURL, cfg.DBMaxConns, cfg.DBMinConns)
	if err != nil {
		return nil, err
	}
	a.Pool = pool
	if n, err := database.Migrate(ctx, pool, migrations.FS, log); err != nil {
		pool.Close()
		return nil, fmt.Errorf("migrate: %w", err)
	} else if n > 0 {
		log.Info("migrations applied", "count", n)
	}

	if cfg.RedisURL != "" {
		opt, err := redis.ParseURL(cfg.RedisURL)
		if err != nil {
			return nil, fmt.Errorf("parse REDIS_URL: %w", err)
		}
		a.Redis = redis.NewClient(opt)
		pingCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
		err = a.Redis.Ping(pingCtx).Err()
		cancel()
		if err != nil {
			return nil, fmt.Errorf("ping redis: %w", err)
		}
		a.Cache, a.Limiter, a.Broker = cache.NewRedis(a.Redis), ratelimit.NewRedis(a.Redis), pubsub.NewRedis(a.Redis)
	} else {
		log.Warn("REDIS_URL not set: using in-memory cache, rate limiter and pub/sub (single instance only)")
		a.Cache, a.Limiter, a.Broker = cache.NewMemory(), ratelimit.NewMemory(), pubsub.NewMemory()
	}

	if a.Storage, err = storage.NewLocal(cfg.UploadDir, cfg.UploadBaseURL); err != nil {
		return nil, fmt.Errorf("storage: %w", err)
	}
	if cfg.SMTPHost != "" {
		a.Mailer = &mailer.SMTP{Host: cfg.SMTPHost, Port: cfg.SMTPPort, Username: cfg.SMTPUsername, Password: cfg.SMTPPassword, From: cfg.MailFrom}
	} else {
		a.Mailer = &mailer.Log{Logger: log}
	}

	a.Queue = jobs.NewQueue(pool, log)
	a.Dispatcher = events.NewDispatcher(pool, log)

	// Core modules.
	a.Tokens = auth.NewTokenIssuer(cfg.JWTSecret, cfg.AccessTokenTTL)
	a.Users = user.NewService(pool)
	hasher := auth.NewPasswordHasher(cfg.Argon2MemoryKiB, cfg.Argon2Iterations, cfg.Argon2Parallelism)
	a.Auth = auth.NewService(pool, hasher, a.Tokens, a.Cache, a.Users, log, cfg.RefreshTokenTTL, cfg.PublicURL)
	a.Users.SetAuth(a.Auth)
	a.AuthMW = auth.NewMiddleware(a.Tokens, a.Auth)
	a.Providers = provider.NewService(pool, a.Storage)
	a.Catalog = catalog.NewService(pool, a.Cache, a.Storage)
	a.Bookings = booking.NewService(pool, log, cfg.PlatformFeeBps)

	var gw payment.Gateway
	switch cfg.PaymentGateway {
	case "stripe":
		gw = payment.NewStripe(cfg.StripeSecretKey, cfg.StripeWebhookSecret)
	default:
		gw = payment.NewSandbox(pool, cfg.SandboxWebhookSecret, cfg.PublicURL)
	}
	a.Payments = payment.NewService(pool, gw, a.Bookings, log, cfg.PublicURL, cfg.APIURL)
	a.Bookings.SetRefunder(a.Payments)
	a.Notifications = notification.NewService(pool, a.Broker, a.Mailer, log, cfg.PublicURL)

	if err := a.buildModules(ctx); err != nil {
		return nil, err
	}
	a.registerJobs()
	return a, nil
}

// registerJobs binds job kinds to handlers and events to job kinds.
func (a *App) registerJobs() {
	q, d := a.Queue, a.Dispatcher

	q.Register(mailer.JobKind, 30*time.Second, a.Notifications.SendEmailJob)
	q.Register("notification.from_event", 30*time.Second, a.Notifications.FromEventJob)
	for _, ev := range []string{events.BookingCreated, events.BookingStatusChanged, events.BookingRescheduled, events.RefundUpdated,
		events.ProviderVerification, events.ReviewCreated, events.TicketCreated} {
		d.Subscribe(ev, "notification.from_event")
	}

	q.Register(payment.JobProcessRefund, time.Minute, a.Payments.ProcessRefundJob)
	q.Register(payment.JobSandboxWebhook, 30*time.Second, a.Payments.DeliverSandboxWebhookJob)
	q.Register(payment.JobReconcile, 2*time.Minute, a.Payments.ReconcileJob)
	q.Register("booking.expire", 2*time.Minute, func(ctx context.Context, _ jobs.Job) error {
		n, err := a.Bookings.ExpireStale(ctx)
		if n > 0 {
			a.Log.Info("expired stale bookings", "count", n)
		}
		return err
	})
	q.Register("maintenance.retention", 5*time.Minute, a.retentionJob)

	a.registerModuleJobs()
}

// periodicTasks are scheduled by the worker process.
func (a *App) periodicTasks() []jobs.Periodic {
	tasks := []jobs.Periodic{
		{Kind: "booking.expire", Every: 5 * time.Minute},
		{Kind: payment.JobReconcile, Every: 10 * time.Minute},
		{Kind: "maintenance.retention", Every: 24 * time.Hour},
	}
	return append(tasks, a.modulePeriodicTasks()...)
}

func (a *App) retentionJob(ctx context.Context, _ jobs.Job) error { return a.EnforceRetention(ctx) }

// EnforceRetention deletes data past its retention period
// (docs/database/DATABASE.md section 15). It runs daily as a background job.
func (a *App) EnforceRetention(ctx context.Context) error {
	stmts := []string{
		`DELETE FROM outbox_events WHERE dispatched_at < now() - interval '7 days'`,
		`DELETE FROM jobs WHERE status = 'done' AND completed_at < now() - interval '7 days'`,
		`DELETE FROM idempotency_keys WHERE created_at < now() - interval '2 days'`,
		`DELETE FROM search_history WHERE created_at < now() - interval '180 days'`,
		`DELETE FROM notifications WHERE read_at < now() - interval '90 days'`,
		`DELETE FROM email_messages WHERE created_at < now() - interval '30 days'`,
		`DELETE FROM user_tokens WHERE expires_at < now() - interval '7 days'`,
		`DELETE FROM refresh_tokens WHERE expires_at < now()`,
		`DELETE FROM auth_sessions WHERE expires_at < now() - interval '30 days'`,
		`DELETE FROM ai_usage_logs WHERE created_at < now() - interval '365 days'`,
		`DELETE FROM ai_pending_actions WHERE expires_at < now() - interval '7 days'`,
		`DELETE FROM ai_tool_calls WHERE created_at < now() - interval '90 days'`,
		`DELETE FROM recommendation_events WHERE created_at < now() - interval '180 days'`,
		`DELETE FROM jobs WHERE status = 'dead' AND updated_at < now() - interval '30 days'`,
		// Payment outcomes live in payments/refunds; the raw webhook payloads
		// are only needed for deduplication and debugging.
		`DELETE FROM webhook_events WHERE processed_at < now() - interval '90 days'`,
		// Embeddings whose source row is gone (deleted services, chunks, tickets).
		`DELETE FROM embeddings e WHERE
			(e.entity_type = 'service' AND NOT EXISTS (SELECT 1 FROM services s WHERE s.id = e.entity_id)) OR
			(e.entity_type = 'chunk' AND NOT EXISTS (SELECT 1 FROM document_chunks c WHERE c.id = e.entity_id)) OR
			(e.entity_type = 'ticket' AND NOT EXISTS (SELECT 1 FROM support_tickets t WHERE t.id = e.entity_id))`,
		// audit_logs are deliberately kept: they are the append-only security
		// and financial trail (docs/database/DATABASE.md section 15).
	}
	for _, s := range stmts {
		if _, err := a.Pool.Exec(ctx, s); err != nil {
			return err
		}
	}
	return nil
}

// RunWorkers runs the job queue, outbox dispatcher and scheduler until ctx ends.
func (a *App) RunWorkers(ctx context.Context) {
	var wg sync.WaitGroup
	wg.Add(3)
	go func() { defer wg.Done(); a.Queue.Run(ctx, max(a.Cfg.WorkerCount, 1)) }()
	go func() { defer wg.Done(); a.Dispatcher.Run(ctx) }()
	go func() { defer wg.Done(); jobs.NewScheduler(a.Pool, a.Log, a.periodicTasks()...).Run(ctx) }()
	a.Log.Info("workers started", "count", a.Cfg.WorkerCount)
	wg.Wait()
	a.Log.Info("workers stopped")
}

func (a *App) Close() {
	if a.Redis != nil {
		_ = a.Redis.Close()
	}
	a.Pool.Close()
}
