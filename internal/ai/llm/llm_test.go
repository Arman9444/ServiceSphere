package llm

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// These are contract tests: fake servers that speak the vendors' wire formats
// verify that our adapters build the right requests and parse real-shaped
// responses. They do not prove the live APIs behave this way today — that
// needs a real key (see docs/ai/AI_FEATURES.md "Live verification").

var searchTool = ToolDef{Name: "search_services", Description: "Search", Parameters: map[string]any{
	"type": "object", "properties": map[string]any{"query": map[string]any{"type": "string"}}, "required": []string{"query"}}}

func TestGeminiGenerateWithToolCall(t *testing.T) {
	var got map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("x-goog-api-key") != "k" || !strings.HasSuffix(r.URL.Path, "/models/gemini-test:generateContent") {
			t.Errorf("bad request %s key=%q", r.URL.Path, r.Header.Get("x-goog-api-key"))
		}
		if r.URL.Query().Get("key") != "" {
			t.Error("API key must not be in the URL")
		}
		_ = json.NewDecoder(r.Body).Decode(&got)
		_, _ = io.WriteString(w, `{"candidates":[{"content":{"role":"model","parts":[
			{"functionCall":{"name":"search_services","args":{"query":"ac repair"}},"thoughtSignature":"sig123"}]}}],
			"usageMetadata":{"promptTokenCount":42,"candidatesTokenCount":7}}`)
	}))
	defer srv.Close()
	g := NewGemini("k", "gemini-test", "emb").WithBaseURL(srv.URL)
	resp, err := g.Generate(context.Background(), Request{System: "sys", Tools: []ToolDef{searchTool},
		Messages: []Message{{Role: RoleUser, Content: "AC not cooling"}}})
	if err != nil {
		t.Fatal(err)
	}
	if len(resp.ToolCalls) != 1 || resp.ToolCalls[0].Name != "search_services" || resp.ToolCalls[0].Signature != "sig123" {
		t.Fatalf("tool calls: %+v", resp.ToolCalls)
	}
	if resp.Usage.InputTokens != 42 || resp.Usage.OutputTokens != 7 {
		t.Fatalf("usage %+v", resp.Usage)
	}
	if got["systemInstruction"] == nil || got["tools"] == nil {
		t.Fatalf("request missing system/tools: %v", got)
	}

	// Second turn: the call and its result are sent back in Gemini's format.
	_, err = g.Generate(context.Background(), Request{Messages: []Message{
		{Role: RoleUser, Content: "AC not cooling"},
		{Role: RoleAssistant, ToolCalls: resp.ToolCalls},
		{Role: RoleTool, ToolCallID: resp.ToolCalls[0].ID, ToolName: "search_services", Content: `{"results":[]}`},
	}})
	if err != nil {
		t.Fatal(err)
	}
	contents := got["contents"].([]any)
	if len(contents) != 3 {
		t.Fatalf("want 3 contents, got %d", len(contents))
	}
	model := contents[1].(map[string]any)
	if model["role"] != "model" || !strings.Contains(fmt.Sprint(model["parts"]), "sig123") {
		t.Fatalf("thought signature not echoed: %v", model)
	}
	if !strings.Contains(fmt.Sprint(contents[2]), "functionResponse") {
		t.Fatalf("tool result not sent as functionResponse: %v", contents[2])
	}
}

func TestGeminiStream(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("alt") != "sse" {
			t.Error("stream must use alt=sse")
		}
		w.Header().Set("Content-Type", "text/event-stream")
		for _, chunk := range []string{"Hello", ", world"} {
			fmt.Fprintf(w, "data: {\"candidates\":[{\"content\":{\"parts\":[{\"text\":%q}]}}]}\n\n", chunk)
		}
		fmt.Fprint(w, "data: {\"candidates\":[{\"content\":{\"parts\":[{\"text\":\"!\"}]}}],\"usageMetadata\":{\"promptTokenCount\":5,\"candidatesTokenCount\":3}}\n\n")
	}))
	defer srv.Close()
	var deltas []string
	resp, err := NewGemini("k", "m", "e").WithBaseURL(srv.URL).Stream(context.Background(),
		Request{Messages: []Message{{Role: RoleUser, Content: "hi"}}}, func(s string) { deltas = append(deltas, s) })
	if err != nil {
		t.Fatal(err)
	}
	if resp.Text != "Hello, world!" || len(deltas) != 3 || resp.Usage.OutputTokens != 3 {
		t.Fatalf("resp=%+v deltas=%v", resp, deltas)
	}
}

func TestGeminiEmbeddingsNormalised(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Requests []struct {
				TaskType             string `json:"taskType"`
				OutputDimensionality int    `json:"outputDimensionality"`
			} `json:"requests"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		if len(body.Requests) != 2 || body.Requests[0].TaskType != "RETRIEVAL_QUERY" || body.Requests[0].OutputDimensionality != 4 {
			t.Errorf("bad embed request: %+v", body)
		}
		_, _ = io.WriteString(w, `{"embeddings":[{"values":[3,0,0,4]},{"values":[0,0,0,2]}]}`)
	}))
	defer srv.Close()
	vecs, err := NewGemini("k", "m", "gemini-embedding-001").WithBaseURL(srv.URL).Embedder(4).Embed(context.Background(), []string{"a", "b"}, EmbedQuery)
	if err != nil {
		t.Fatal(err)
	}
	if vecs[0][0] != 0.6 || vecs[0][3] != 0.8 || vecs[1][3] != 1 {
		t.Fatalf("not normalised: %v", vecs)
	}
}

func TestOpenAIToolCallAndStream(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer sk-test" {
			t.Error("missing bearer")
		}
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		if body["stream"] == true {
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprint(w, `data: {"choices":[{"delta":{"tool_calls":[{"index":0,"id":"call_1","type":"function","function":{"name":"check_availability","arguments":"{\"service_id\":"}}]}}]}`+"\n\n")
			fmt.Fprint(w, `data: {"choices":[{"delta":{"tool_calls":[{"index":0,"function":{"arguments":"\"abc\"}"}}]}}]}`+"\n\n")
			fmt.Fprint(w, `data: {"choices":[],"usage":{"prompt_tokens":11,"completion_tokens":4}}`+"\n\n")
			fmt.Fprint(w, "data: [DONE]\n\n")
			return
		}
		_, _ = io.WriteString(w, `{"choices":[{"message":{"role":"assistant","content":"Sure."}}],"usage":{"prompt_tokens":9,"completion_tokens":2}}`)
	}))
	defer srv.Close()
	o := NewOpenAI("sk-test", "gpt-test", "emb", srv.URL)
	resp, err := o.Generate(context.Background(), Request{Messages: []Message{{Role: RoleUser, Content: "hi"}}})
	if err != nil || resp.Text != "Sure." || resp.Usage.InputTokens != 9 {
		t.Fatalf("generate: %+v %v", resp, err)
	}
	resp, err = o.Stream(context.Background(), Request{Tools: []ToolDef{searchTool}, Messages: []Message{{Role: RoleUser, Content: "x"}}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(resp.ToolCalls) != 1 || string(resp.ToolCalls[0].Arguments) != `{"service_id":"abc"}` || resp.Usage.OutputTokens != 4 {
		t.Fatalf("stream tool call: %+v", resp)
	}
}

// fakeClient lets router tests script failures.
type fakeClient struct {
	name  string
	errs  []error
	calls atomic.Int32
}

func (f *fakeClient) Name() string  { return f.name }
func (f *fakeClient) Model() string { return f.name + "-model" }
func (f *fakeClient) Generate(ctx context.Context, req Request) (*Response, error) {
	n := int(f.calls.Add(1)) - 1
	if n < len(f.errs) && f.errs[n] != nil {
		return nil, f.errs[n]
	}
	return &Response{Text: "ok from " + f.name, Provider: f.name}, nil
}
func (f *fakeClient) Stream(ctx context.Context, req Request, on func(string)) (*Response, error) {
	return f.Generate(ctx, req)
}

func testRouter(primary, fallback Client, retries int) *Router {
	return NewRouter(nil, slog.New(slog.NewTextHandler(io.Discard, nil)), primary, fallback,
		RouterConfig{Timeout: time.Second, MaxRetries: retries, Defaults: Limits{DailyBudgetUSD: 1}})
}

func TestRouterRetriesTransientErrors(t *testing.T) {
	p := &fakeClient{name: "p", errs: []error{&APIError{Provider: "p", Status: 503}}}
	resp, err := testRouter(p, nil, 2).Generate(context.Background(), nil, Request{Feature: "assistant"})
	if err != nil || resp.Text != "ok from p" || p.calls.Load() != 2 {
		t.Fatalf("resp=%v err=%v calls=%d", resp, err, p.calls.Load())
	}
}

func TestRouterDoesNotRetryClientErrorsButFallsBack(t *testing.T) {
	p := &fakeClient{name: "p", errs: []error{&APIError{Provider: "p", Status: 400}}}
	f := &fakeClient{name: "f"}
	resp, err := testRouter(p, f, 2).Generate(context.Background(), nil, Request{Feature: "assistant"})
	if err != nil || resp.Text != "ok from f" || p.calls.Load() != 1 {
		t.Fatalf("resp=%v err=%v primary calls=%d", resp, err, p.calls.Load())
	}
}

func TestRouterUnavailableWithoutProvider(t *testing.T) {
	_, err := testRouter(nil, nil, 0).Generate(context.Background(), nil, Request{Feature: "assistant"})
	if !errors.Is(err, ErrUnavailable) {
		t.Fatalf("want ErrUnavailable, got %v", err)
	}
}

func TestRouterRespectsFeatureSwitch(t *testing.T) {
	r := testRouter(&fakeClient{name: "p"}, nil, 0)
	r.settings = &Settings{Features: map[string]bool{"assistant": false}, Limits: Limits{DailyBudgetUSD: 1}}
	r.settingsAt = time.Now()
	if _, err := r.Generate(context.Background(), nil, Request{Feature: "assistant"}); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("disabled feature must be unavailable, got %v", err)
	}
}
