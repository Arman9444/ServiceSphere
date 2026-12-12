// Package config loads application configuration from environment variables.
//
// Every setting has a safe development default except secrets, which must be
// provided explicitly in production (Validate enforces this).
package config

import (
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
)

type Config struct {
	Env         string // development | test | production
	HTTPAddr    string
	PublicURL   string // frontend origin used in emails and redirects, e.g. http://localhost:3000
	APIURL      string // public base URL of this API (used for sandbox webhooks)
	LogLevel    string
	LogFormat   string // json | text
	CORSOrigins []string
	TrustProxy  bool // trust X-Forwarded-For / X-Real-IP (only behind a reverse proxy)

	DatabaseURL     string
	DBMaxConns      int32
	DBMinConns      int32
	RedisURL        string // empty = run without Redis (in-memory fallbacks, single instance only)
	WorkersEnabled  bool
	WorkerCount     int
	ShutdownTimeout time.Duration

	JWTSecret         string
	AccessTokenTTL    time.Duration
	RefreshTokenTTL   time.Duration
	CookieSecure      bool
	CookieDomain      string
	Argon2MemoryKiB   uint32
	Argon2Iterations  uint32
	Argon2Parallelism uint8

	MailFrom     string
	SMTPHost     string // empty = log mailer (emails are stored + logged, not sent)
	SMTPPort     int
	SMTPUsername string
	SMTPPassword string

	UploadDir     string
	UploadBaseURL string

	PaymentGateway       string // sandbox | stripe
	PlatformFeeBps       int    // basis points, 1000 = 10%
	SandboxWebhookSecret string
	// AllowSandboxPayments must be set explicitly to run the built-in sandbox
	// PSP with APP_ENV=production. The sandbox lets customers complete their
	// own checkout without money moving, so it is only for demo deployments.
	AllowSandboxPayments bool
	StripeSecretKey      string
	StripeWebhookSecret  string

	AI AIConfig
}

type AIConfig struct {
	Provider          string // auto | gemini | openai | none
	FallbackProvider  string
	GeminiAPIKey      string
	GeminiModel       string
	GeminiEmbedModel  string
	OpenAIAPIKey      string
	OpenAIModel       string
	OpenAIEmbedModel  string
	OpenAIBaseURL     string
	EmbeddingProvider string // auto | gemini | openai | local
	RequestTimeout    time.Duration
	MaxRetries        int
	UserDailyRequests int
	UserDailyTokens   int
	GlobalDailyBudget float64 // USD
}

// Load reads configuration from the environment.
func Load() (*Config, error) {
	c := &Config{
		Env:         env("APP_ENV", "development"),
		HTTPAddr:    env("HTTP_ADDR", ":8080"),
		PublicURL:   strings.TrimRight(env("PUBLIC_URL", "http://localhost:3000"), "/"),
		APIURL:      strings.TrimRight(env("API_URL", "http://localhost:8080"), "/"),
		LogLevel:    env("LOG_LEVEL", "info"),
		LogFormat:   env("LOG_FORMAT", "json"),
		CORSOrigins: splitList(env("CORS_ORIGINS", "http://localhost:3000")),
		TrustProxy:  envBool("TRUST_PROXY", false),

		DatabaseURL:     env("DATABASE_URL", "postgres://servicesphere:servicesphere@localhost:5432/servicesphere?sslmode=disable"),
		DBMaxConns:      int32(envInt("DB_MAX_CONNS", 20)),
		DBMinConns:      int32(envInt("DB_MIN_CONNS", 2)),
		RedisURL:        env("REDIS_URL", ""),
		WorkersEnabled:  envBool("WORKERS_ENABLED", true),
		WorkerCount:     envInt("WORKER_COUNT", 4),
		ShutdownTimeout: envDuration("SHUTDOWN_TIMEOUT", 20*time.Second),

		JWTSecret:         env("JWT_SECRET", ""),
		AccessTokenTTL:    envDuration("ACCESS_TOKEN_TTL", 15*time.Minute),
		RefreshTokenTTL:   envDuration("REFRESH_TOKEN_TTL", 30*24*time.Hour),
		CookieSecure:      envBool("COOKIE_SECURE", false),
		CookieDomain:      env("COOKIE_DOMAIN", ""),
		Argon2MemoryKiB:   uint32(envInt("ARGON2_MEMORY_KIB", 64*1024)),
		Argon2Iterations:  uint32(envInt("ARGON2_ITERATIONS", 1)),
		Argon2Parallelism: uint8(envInt("ARGON2_PARALLELISM", 4)),

		MailFrom:     env("MAIL_FROM", "ServiceSphere <no-reply@servicesphere.local>"),
		SMTPHost:     env("SMTP_HOST", ""),
		SMTPPort:     envInt("SMTP_PORT", 1025),
		SMTPUsername: env("SMTP_USERNAME", ""),
		SMTPPassword: env("SMTP_PASSWORD", ""),

		UploadDir:     env("UPLOAD_DIR", "./data/uploads"),
		UploadBaseURL: env("UPLOAD_BASE_URL", "/uploads"),

		PaymentGateway:       env("PAYMENT_GATEWAY", "sandbox"),
		PlatformFeeBps:       envInt("PLATFORM_FEE_BPS", 1000),
		SandboxWebhookSecret: env("SANDBOX_WEBHOOK_SECRET", ""),
		AllowSandboxPayments: envBool("ALLOW_SANDBOX_PAYMENTS", false),
		StripeSecretKey:      env("STRIPE_SECRET_KEY", ""),
		StripeWebhookSecret:  env("STRIPE_WEBHOOK_SECRET", ""),

		AI: AIConfig{
			Provider:          env("AI_PROVIDER", "auto"),
			FallbackProvider:  env("AI_FALLBACK_PROVIDER", ""),
			GeminiAPIKey:      env("GEMINI_API_KEY", ""),
			GeminiModel:       env("GEMINI_MODEL", "gemini-2.5-flash"),
			GeminiEmbedModel:  env("GEMINI_EMBED_MODEL", "gemini-embedding-001"),
			OpenAIAPIKey:      env("OPENAI_API_KEY", ""),
			OpenAIModel:       env("OPENAI_MODEL", "gpt-4.1-mini"),
			OpenAIEmbedModel:  env("OPENAI_EMBED_MODEL", "text-embedding-3-small"),
			OpenAIBaseURL:     env("OPENAI_BASE_URL", "https://api.openai.com/v1"),
			EmbeddingProvider: env("AI_EMBEDDING_PROVIDER", "auto"),
			RequestTimeout:    envDuration("AI_REQUEST_TIMEOUT", 30*time.Second),
			MaxRetries:        envInt("AI_MAX_RETRIES", 2),
			UserDailyRequests: envInt("AI_USER_DAILY_REQUESTS", 200),
			UserDailyTokens:   envInt("AI_USER_DAILY_TOKENS", 200_000),
			GlobalDailyBudget: envFloat("AI_GLOBAL_DAILY_BUDGET_USD", 5),
		},
	}

	if c.Env != "production" {
		// Development conveniences. Never used when APP_ENV=production (Validate rejects empty secrets).
		if c.JWTSecret == "" {
			c.JWTSecret = "dev-only-insecure-jwt-secret-change-me-please-0123456789"
		}
		if c.SandboxWebhookSecret == "" {
			c.SandboxWebhookSecret = "dev-only-sandbox-webhook-secret"
		}
	}
	return c, c.Validate()
}

// Validate rejects configurations that are unsafe or inconsistent.
func (c *Config) Validate() error {
	var errs []error
	if c.Env == "production" {
		if len(c.JWTSecret) < 32 {
			errs = append(errs, errors.New("JWT_SECRET must be at least 32 characters in production"))
		}
		if !c.CookieSecure {
			errs = append(errs, errors.New("COOKIE_SECURE must be true in production"))
		}
		if c.PaymentGateway == "sandbox" && !c.AllowSandboxPayments {
			errs = append(errs, errors.New("PAYMENT_GATEWAY=sandbox in production lets customers mark their own payments as paid; "+
				"use PAYMENT_GATEWAY=stripe, or set ALLOW_SANDBOX_PAYMENTS=true for a demo deployment where no real money is involved"))
		}
		if c.PaymentGateway == "sandbox" && c.SandboxWebhookSecret == "" {
			errs = append(errs, errors.New("SANDBOX_WEBHOOK_SECRET is required"))
		}
	}
	if c.PaymentGateway == "stripe" && (c.StripeSecretKey == "" || c.StripeWebhookSecret == "") {
		errs = append(errs, errors.New("PAYMENT_GATEWAY=stripe requires STRIPE_SECRET_KEY and STRIPE_WEBHOOK_SECRET"))
	}
	if c.PlatformFeeBps < 0 || c.PlatformFeeBps > 5000 {
		errs = append(errs, errors.New("PLATFORM_FEE_BPS must be between 0 and 5000"))
	}
	if c.DBMaxConns < 1 {
		errs = append(errs, errors.New("DB_MAX_CONNS must be >= 1"))
	}
	return errors.Join(errs...)
}

func (c *Config) IsProduction() bool { return c.Env == "production" }

func env(key, def string) string {
	if v, ok := os.LookupEnv(key); ok && strings.TrimSpace(v) != "" {
		return strings.TrimSpace(v)
	}
	return def
}

func envInt(key string, def int) int {
	v := env(key, "")
	if v == "" {
		return def
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		panic(fmt.Sprintf("config: %s must be an integer, got %q", key, v))
	}
	return n
}

func envFloat(key string, def float64) float64 {
	v := env(key, "")
	if v == "" {
		return def
	}
	f, err := strconv.ParseFloat(v, 64)
	if err != nil {
		panic(fmt.Sprintf("config: %s must be a number, got %q", key, v))
	}
	return f
}

func envBool(key string, def bool) bool {
	v := env(key, "")
	if v == "" {
		return def
	}
	b, err := strconv.ParseBool(v)
	if err != nil {
		panic(fmt.Sprintf("config: %s must be true/false, got %q", key, v))
	}
	return b
}

func envDuration(key string, def time.Duration) time.Duration {
	v := env(key, "")
	if v == "" {
		return def
	}
	d, err := time.ParseDuration(v)
	if err != nil {
		panic(fmt.Sprintf("config: %s must be a duration like 15m, got %q", key, v))
	}
	return d
}

func splitList(s string) []string {
	var out []string
	for _, p := range strings.Split(s, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}
