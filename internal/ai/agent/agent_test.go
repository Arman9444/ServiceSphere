package agent

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Arman9444/ServiceSphere/internal/ai/llm"
)

var schema = map[string]any{"type": "object", "properties": map[string]any{
	"query":      map[string]any{"type": "string", "maxLength": 20},
	"service_id": map[string]any{"type": "string", "format": "uuid"},
	"limit":      map[string]any{"type": "integer", "minimum": 1, "maximum": 10},
	"sort":       map[string]any{"type": "string", "enum": []string{"rating", "price"}},
}, "required": []string{"query"}}

func TestValidateArgs(t *testing.T) {
	ok := []string{`{"query":"ac"}`, `{"query":"ac","limit":5,"sort":"rating"}`, `{"query":"x","service_id":"` + uuid.NewString() + `"}`}
	for _, s := range ok {
		if _, err := ValidateArgs(schema, json.RawMessage(s)); err != nil {
			t.Errorf("%s: %v", s, err)
		}
	}
	bad := []string{`{}`, `{"query":""}`, `{"query":"ac","limit":0}`, `{"query":"ac","limit":2.5}`, `{"query":"ac","sort":"cheapest"}`,
		`{"query":"ac","service_id":"x"}`, `{"query":"ac","drop_table":true}`, `{"query":"this string is far too long"}`, `[1,2]`, `{"query":5}`}
	for _, s := range bad {
		if _, err := ValidateArgs(schema, json.RawMessage(s)); !errors.Is(err, ErrInvalidArgs) {
			t.Errorf("%s: expected invalid args, got %v", s, err)
		}
	}
}

// scripted is a fake LLM: first asks for a tool (once valid, once invalid), then answers.
type scripted struct{ turn int }

func (s *scripted) Name() string  { return "fake" }
func (s *scripted) Model() string { return "fake-1" }
func (s *scripted) Generate(ctx context.Context, r llm.Request) (*llm.Response, error) {
	return s.Stream(ctx, r, nil)
}
func (s *scripted) Stream(_ context.Context, r llm.Request, on func(string)) (*llm.Response, error) {
	s.turn++
	switch s.turn {
	case 1:
		return &llm.Response{ToolCalls: []llm.ToolCall{
			{ID: "1", Name: "search", Arguments: json.RawMessage(`{"query":"ac"}`)},
			{ID: "2", Name: "search", Arguments: json.RawMessage(`{"query":"ac","limit":99}`)},
			{ID: "3", Name: "delete_everything", Arguments: json.RawMessage(`{}`)},
		}}, nil
	default:
		last := r.Messages[len(r.Messages)-1]
		if on != nil {
			on("done")
		}
		return &llm.Response{Text: "final: " + last.ToolName}, nil
	}
}

func TestRunnerValidatesAndRejectsUnknownTools(t *testing.T) {
	calls := 0
	tools := []Tool{{Def: llm.ToolDef{Name: "search", Parameters: schema}, Timeout: time.Second,
		Handler: func(ctx context.Context, args map[string]any) (any, error) {
			calls++
			return []string{"AC Repair"}, nil
		}}}
	r := &Runner{Router: llm.NewRouter(nil, slog.New(slog.NewTextHandler(io.Discard, nil)), &scripted{}, nil,
		llm.RouterConfig{Timeout: time.Second, Defaults: llm.Limits{DailyBudgetUSD: 1}})}
	var events []Event
	res, err := r.Run(context.Background(), uuid.New(), nil, "assistant", "sys",
		[]llm.Message{{Role: llm.RoleUser, Content: "find ac"}}, tools, func(e Event) { events = append(events, e) })
	if err != nil {
		t.Fatal(err)
	}
	if calls != 1 {
		t.Fatalf("handler must run only for the valid call, ran %d times", calls)
	}
	if len(res.ToolsUsed) != 1 || res.Steps != 2 || res.Text == "" {
		t.Fatalf("result %+v", res)
	}
}
