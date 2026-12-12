package app

import (
	"context"
	"fmt"
	"time"

	"github.com/Arman9444/ServiceSphere/internal/ai/embedding"
	"github.com/Arman9444/ServiceSphere/internal/ai/llm"
	"github.com/Arman9444/ServiceSphere/internal/ai/reviewai"
	"github.com/Arman9444/ServiceSphere/internal/events"
	"github.com/Arman9444/ServiceSphere/internal/jobs"
	"github.com/Arman9444/ServiceSphere/internal/recommendation"
	"github.com/Arman9444/ServiceSphere/internal/review"
	"github.com/Arman9444/ServiceSphere/internal/search"
)

// modules holds services added on top of the core marketplace.
type modules struct {
	LLM             *llm.Router     // nil-safe: Enabled() is false without a provider
	Embeddings      *embedding.Store
	Search          *search.Service
	Recommendations *recommendation.Service
	Reviews         *review.Service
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

	a.Search = search.NewService(a.Pool, store, a.Log)
	a.Recommendations = recommendation.NewService(a.Pool, store, a.Log)
	a.Reviews = review.NewService(a.Pool, a.Log, a.Cache, reviewai.New(a.LLM))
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
}

func (a *App) modulePeriodicTasks() []jobs.Periodic {
	return []jobs.Periodic{
		{Kind: search.JobEmbedBackfill, Every: time.Hour},
		{Kind: review.JobBackfill, Every: 5 * time.Minute},
	}
}
