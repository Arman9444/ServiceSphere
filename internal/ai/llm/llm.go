// Package llm is the provider-independent boundary to large language models.
//
// Business code never imports a vendor SDK. It builds a Request (system prompt,
// messages, optional tool definitions) and gets back a Response (text and/or
// tool calls). Adapters translate that to Gemini or OpenAI-compatible HTTP APIs.
// The Router (router.go) adds quotas, timeouts, retries, fallback and usage logs.
//
// Every feature that uses an LLM also has a deterministic baseline, so the app
// works (and tests run) without any API key. See docs/architecture/AI_FEATURES.md.
package llm

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"
)

// Role of a chat message.
type Role string

const (
	RoleUser      Role = "user"
	RoleAssistant Role = "assistant"
	RoleTool      Role = "tool" // the result of a tool call, fed back to the model
)

// Message is one turn of a conversation.
type Message struct {
	Role       Role
	Content    string
	ToolCalls  []ToolCall // set on assistant turns that requested tools
	ToolCallID string     // set on tool turns: which call this answers
	ToolName   string     // set on tool turns
}

// ToolDef describes a function the model may ask us to call.
// Parameters is a JSON-Schema object restricted to the subset both vendors
// accept: type, description, properties, required, enum, items.
type ToolDef struct {
	Name        string
	Description string
	Parameters  map[string]any
}

// ToolCall is the model asking us to run a tool. We validate Arguments
// ourselves; the model's output is never trusted.
type ToolCall struct {
	ID        string
	Name      string
	Arguments json.RawMessage
	// Signature is an opaque vendor token (Gemini "thoughtSignature") that must
	// be echoed back with the call on the next turn.
	Signature string
}

// Request is a single model call.
type Request struct {
	Feature     string // e.g. "assistant", "review_analysis" (usage accounting)
	System      string
	Messages    []Message
	Tools       []ToolDef
	JSON        bool    // ask for a JSON object response
	Temperature float64 // 0 = deterministic-ish
	MaxTokens   int     // 0 = adapter default
}

// Usage reports token counts for cost accounting.
type Usage struct {
	InputTokens  int
	OutputTokens int
}

// Response is the model's answer.
type Response struct {
	Text      string
	ToolCalls []ToolCall
	Usage     Usage
	Provider  string
	Model     string
}

// Client is implemented by each vendor adapter.
type Client interface {
	Name() string
	Model() string
	Generate(ctx context.Context, req Request) (*Response, error)
	// Stream calls onDelta with text fragments as they arrive and returns the
	// complete response (including any tool calls) at the end.
	Stream(ctx context.Context, req Request, onDelta func(string)) (*Response, error)
}

// EmbedKind lets providers optimise query vs document embeddings.
type EmbedKind string

const (
	EmbedDocument EmbedKind = "document"
	EmbedQuery    EmbedKind = "query"
)

// Embedder turns texts into fixed-size vectors (768 dimensions in this app).
type Embedder interface {
	Name() string // stored with each vector; vectors from different models are never compared
	Dims() int
	Embed(ctx context.Context, texts []string, kind EmbedKind) ([][]float32, error)
}

// Errors callers can branch on.
var (
	// ErrUnavailable: no provider configured, feature disabled, or budget exhausted.
	// Callers fall back to their deterministic baseline.
	ErrUnavailable = errors.New("llm: unavailable")
	// ErrQuota: this user exhausted their daily AI allowance.
	ErrQuota = errors.New("llm: quota exceeded")
)

// APIError is a non-2xx answer from a vendor.
type APIError struct {
	Provider string
	Status   int
	Body     string
}

func (e *APIError) Error() string {
	return fmt.Sprintf("%s: HTTP %d: %s", e.Provider, e.Status, truncate(e.Body, 300))
}

// Retryable reports whether trying again might succeed (rate limit / server error).
func (e *APIError) Retryable() bool {
	return e.Status == http.StatusTooManyRequests || e.Status >= 500
}

func isRetryable(err error) bool {
	var ae *APIError
	if errors.As(err, &ae) {
		return ae.Retryable()
	}
	// Network errors and timeouts of a single attempt are retryable;
	// a cancelled parent context is not (checked by the caller).
	return err != nil
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}

// httpClient is shared by adapters; per-call deadlines come from the context.
var httpClient = &http.Client{Timeout: 120 * time.Second}

// Price is an approximate USD cost per million tokens, used only for budget
// estimates and the admin dashboard (never for billing).
type Price struct{ InputPerM, OutputPerM float64 }

var prices = map[string]Price{
	"gemini-2.5-flash":       {0.30, 2.50},
	"gemini-2.5-flash-lite":  {0.10, 0.40},
	"gemini-2.5-pro":         {1.25, 10.0},
	"gpt-4.1-mini":           {0.40, 1.60},
	"gpt-4.1-nano":           {0.10, 0.40},
	"gpt-4o-mini":            {0.15, 0.60},
	"text-embedding-3-small": {0.02, 0},
	"gemini-embedding-001":   {0.15, 0},
}

// CostMicros estimates the USD cost of a call in micro-dollars.
func CostMicros(model string, u Usage) int64 {
	p, ok := prices[model]
	if !ok {
		p = Price{0.50, 2.00} // conservative default for unknown models
	}
	usd := float64(u.InputTokens)*p.InputPerM/1e6 + float64(u.OutputTokens)*p.OutputPerM/1e6
	return int64(usd * 1e6)
}

// EstimateTokens is a rough count (~4 chars/token) used when a vendor does not report usage.
func EstimateTokens(s string) int { return (len([]rune(s)) + 3) / 4 }

// ExtractJSON trims code fences or prose around the outermost JSON object in a
// model reply. Callers must still validate the decoded value.
func ExtractJSON(s string) string {
	start, end := strings.Index(s, "{"), strings.LastIndex(s, "}")
	if start < 0 || end <= start {
		return s
	}
	return s[start : end+1]
}
