package app

import (
	"context"
	"fmt"
	"time"

	"github.com/Arman9444/ServiceSphere/internal/ai/assistant"
	"github.com/Arman9444/ServiceSphere/internal/ai/bizai"
	"github.com/Arman9444/ServiceSphere/internal/ai/descgen"
	"github.com/Arman9444/ServiceSphere/internal/ai/embedding"
	"github.com/Arman9444/ServiceSphere/internal/ai/eval"
	"github.com/Arman9444/ServiceSphere/internal/ai/llm"
	"github.com/Arman9444/ServiceSphere/internal/ai/rag"
	"github.com/Arman9444/ServiceSphere/internal/ai/reviewai"
	"github.com/Arman9444/ServiceSphere/internal/ai/supportai"
	"github.com/Arman9444/ServiceSphere/internal/analytics"
	"github.com/Arman9444/ServiceSphere/internal/auth"
	"github.com/Arman9444/ServiceSphere/internal/events"
	"github.com/Arman9444/ServiceSphere/internal/fraud"
	"github.com/Arman9444/ServiceSphere/internal/jobs"
	"github.com/Arman9444/ServiceSphere/internal/ops"
	"github.com/Arman9444/ServiceSphere/internal/recommendation"
	"github.com/Arman9444/ServiceSphere/internal/review"
	"github.com/Arman9444/ServiceSphere/internal/search"
	"github.com/Arman9444/ServiceSphere/internal/support"
	"github.com/Arman9444/ServiceSphere/knowledge"
)

// modules holds services added on top of the core marketplace.
type modules struct {
	LLM             *llm.Router // nil-safe: Enabled() is false without a provider
	Embeddings      *embedding.Store
	Search          *search.Service
	Recommendations *recommendation.Service
	Reviews         *review.Service
	Knowledge       *rag.Service
	Support         *support.Service
	Analytics       *analytics.Service
	Assistant       *assistant.Service
	BizAI           *bizai.Service
	DescGen         *descgen.Service
	Fraud           *fraud.Service
	Ops             *ops.Service
}

func (a *App) buildModules(ctx context.Context) error {
	cfg := a.Cfg.AI
	var gemini *llm.Gemini
	var openai *llm.OpenAI
	if cfg.GeminiAPIKey != "" {
		gemini = llm.NewGemini(cfg.GeminiAPIKey, cfg.GeminiModel, cfg.GeminiEmbedModel)
	}
	if cfg.OpenAIAPIKey != "" || cfg.OpenAIBaseURL != "https://api.openai.com/v1" {
		// A custom base URL (e.g. local Ollama) works without a key.
		openai = llm.NewOpenAI(cfg.OpenAIAPIKey, cfg.OpenAIModel, cfg.OpenAIEmbedModel, cfg.OpenAIBaseURL)
	}
	pick := func(name string) llm.Client {
		switch name {
		case "gemini":
			if gemini != nil {
				return gemini
			}
		case "openai":
			if openai != nil {
				return openai
			}
		}
		return nil
	}
	var primary llm.Client
	switch cfg.Provider {
	case "none":
	case "auto":
		if primary = pick("gemini"); primary == nil {
			primary = pick("openai")
		}
	default:
		primary = pick(cfg.Provider)
	}
	fallback := pick(cfg.FallbackProvider)
	if fallback != nil && primary != nil && fallback.Name() == primary.Name() {
		fallback = nil
	}
	a.LLM = llm.NewRouter(a.Pool, a.Log, primary, fallback, llm.RouterConfig{
		Timeout: cfg.RequestTimeout, MaxRetries: cfg.MaxRetries,
		Defaults: llm.Limits{UserDailyRequests: cfg.UserDailyRequests, UserDailyTokens: cfg.UserDailyTokens, DailyBudgetUSD: cfg.GlobalDailyBudget},
	})
	if primary == nil {
		a.Log.Warn("no LLM provider configured: AI features use their deterministic baselines (set GEMINI_API_KEY or OPENAI_API_KEY)")
	} else {
		a.Log.Info("LLM provider", "primary", primary.Name(), "model", primary.Model(), "fallback", a.LLM.Provider() != "" && fallback != nil)
	}

	embedder := embedding.FromConfig(cfg.EmbeddingProvider, gemini, openai)
	store, err := embedding.NewStore(ctx, a.Pool, a.Log, embedder)
	if err != nil {
		return fmt.Errorf("embeddings: %w", err)
	}
	a.Embeddings = store
	a.Log.Info("embeddings", "model", embedder.Name(), "pgvector", store.UsesPgvector())

	a.Search = search.NewService(a.Pool, store, a.Log, a.LLM)
	a.Recommendations = recommendation.NewService(a.Pool, store, a.Log, a.LLM)
	a.Reviews = review.NewService(a.Pool, a.Log, a.Cache, reviewai.New(a.LLM))

	a.Knowledge = rag.NewService(a.Pool, a.Log, a.LLM, store)
	if n, err := a.Knowledge.SyncBuiltins(ctx, knowledge.Docs, "docs"); err != nil {
		a.Log.Error("knowledge base sync failed; the knowledge assistant may be incomplete", "err", err)
	} else if n > 0 {
		a.Log.Info("knowledge base synced", "documents_indexed", n)
	}

	a.Support = support.NewService(a.Pool, a.Log, supportai.New(a.LLM), store, a.Notifications, a.Payments, a.Bookings)
	a.Support.SetPolicyLookup(func(ctx context.Context, q string) string {
		ans, err := a.Knowledge.Ask(ctx, nil, auth.RoleCustomer, q)
		if err != nil || !ans.Found {
			return ""
		}
		return ans.Answer
	})
	a.Analytics = analytics.NewService(a.Pool, a.Log, a.Cache, a.Bookings)
	a.Assistant = assistant.NewService(a.Pool, a.Log, a.LLM, assistant.Deps{
		Search: a.Search, Recs: a.Recommendations, Bookings: a.Bookings, Catalog: a.Catalog, Providers: a.Providers, Knowledge: a.Knowledge,
	})
	a.BizAI = bizai.NewService(a.Pool, a.Log, a.LLM, a.Analytics, a.Reviews)
	a.DescGen = descgen.NewService(a.Pool, a.Log, a.LLM)
	a.Fraud = fraud.NewService(a.Pool, a.Log)

	var redisPing func(context.Context) error
	if a.Redis != nil {
		redisPing = func(ctx context.Context) error { return a.Redis.Ping(ctx).Err() }
	}
	a.Ops = ops.NewService(a.Pool, a.Log, a.LLM, embedder.Name(), store.UsesPgvector(), eval.Deps{
		Pool: a.Pool, AI: a.LLM, Search: a.Search, Knowledge: a.Knowledge,
		Reviews: reviewai.New(a.LLM), Support: supportai.New(a.LLM), Embedder: embedder.Name(),
	}, redisPing)
	return nil
}

func (a *App) registerModuleJobs() {
	q, d := a.Queue, a.Dispatcher
	q.Register(search.JobEmbedService, time.Minute, a.Search.EmbedServicesJob)
	q.Register(search.JobEmbedBackfill, 10*time.Minute, a.Search.BackfillJob)
	d.Subscribe(events.ServiceChanged, search.JobEmbedService)

	q.Register(review.JobAnalyze, time.Minute, a.Reviews.AnalyzeJob)
	q.Register(review.JobBackfill, 5*time.Minute, a.Reviews.BackfillJob)
	d.Subscribe(events.ReviewCreated, review.JobAnalyze)

	q.Register(analytics.JobTrain, 10*time.Minute, a.Analytics.TrainJob)
	q.Register(fraud.JobScan, 5*time.Minute, a.Fraud.ScanJob)
}

func (a *App) modulePeriodicTasks() []jobs.Periodic {
	return []jobs.Periodic{
		{Kind: search.JobEmbedBackfill, Every: time.Hour},
		{Kind: review.JobBackfill, Every: 5 * time.Minute},
		{Kind: analytics.JobTrain, Every: 24 * time.Hour},
		{Kind: fraud.JobScan, Every: 6 * time.Hour},
	}
}
