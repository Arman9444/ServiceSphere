// Package agent runs controlled LLM tool calling (AI feature 7).
//
// The model never touches the database. It can only *ask* for one of the
// registered tools; the runner then:
//
//  1. checks the tool exists and is allowed for this caller,
//  2. validates the arguments against the tool's JSON schema
//     (types, required, enums, string lengths, numeric ranges),
//  3. runs the Go handler with a per-tool timeout — handlers take the
//     authenticated principal from the server, never from model arguments,
//  4. records the call in ai_tool_calls (audit),
//  5. feeds a size-limited JSON result back to the model.
//
// Limits: at most MaxSteps model turns and MaxCallsPerStep tool calls per
// turn. Tools that change data (create/cancel booking) never execute here:
// their handlers only create a *pending action* that the human must confirm.
package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Arman9444/ServiceSphere/internal/ai/llm"
)

// Tool is one capability exposed to the model.
type Tool struct {
	Def     llm.ToolDef
	Timeout time.Duration
	// Handler receives validated arguments. It must enforce authorisation
	// using the principal captured in its closure.
	Handler func(ctx context.Context, args map[string]any) (any, error)
}

// Event is streamed to the client while the agent works.
type Event struct {
	Type string         // "token" | "tool"
	Text string         // token text
	Tool map[string]any // {name, status, summary}
	// Result is the raw tool output (for the UI to render cards).
	ToolName string
	Result   any
}

// Result of a run.
type Result struct {
	Text      string
	ToolsUsed []string
	Outputs   []ToolOutput
	Steps     int
}

// ToolOutput is kept so the caller can render cards from real data.
type ToolOutput struct {
	Name   string
	Args   map[string]any
	Result any
}

type Runner struct {
	Router          *llm.Router
	Pool            *pgxpool.Pool // for ai_tool_calls; nil disables audit
	Log             *slog.Logger
	MaxSteps        int
	MaxCallsPerStep int
}

// ErrUnknownTool etc. are reported back to the model (so it can recover) and audited.
var (
	ErrUnknownTool = errors.New("unknown tool")
	ErrInvalidArgs = errors.New("invalid arguments")
)

// Run executes the tool loop. history must end with the user's message.
func (r *Runner) Run(ctx context.Context, userID uuid.UUID, conversationID *uuid.UUID, feature, system string,
	history []llm.Message, tools []Tool, onEvent func(Event)) (*Result, error) {
	if onEvent == nil {
		onEvent = func(Event) {}
	}
	maxSteps := r.MaxSteps
	if maxSteps <= 0 {
		maxSteps = 5
	}
	perStep := r.MaxCallsPerStep
	if perStep <= 0 {
		perStep = 3
	}
	byName := map[string]Tool{}
	defs := make([]llm.ToolDef, 0, len(tools))
	for _, t := range tools {
		byName[t.Def.Name] = t
		defs = append(defs, t.Def)
	}
	msgs := append([]llm.Message{}, history...)
	res := &Result{}
	uid := userID
	for step := 1; step <= maxSteps; step++ {
		res.Steps = step
		resp, err := r.Router.Stream(ctx, &uid, llm.Request{Feature: feature, System: system, Messages: msgs, Tools: defs,
			Temperature: 0.2, MaxTokens: 900}, func(d string) { onEvent(Event{Type: "token", Text: d}) })
		if err != nil {
			return res, err
		}
		if len(resp.ToolCalls) == 0 {
			res.Text = strings.TrimSpace(resp.Text)
			return res, nil
		}
		calls := resp.ToolCalls
		if len(calls) > perStep {
			calls = calls[:perStep]
		}
		msgs = append(msgs, llm.Message{Role: llm.RoleAssistant, Content: resp.Text, ToolCalls: calls})
		for _, call := range calls {
			out := r.execute(ctx, userID, conversationID, byName, call, onEvent)
			if out.ok {
				res.ToolsUsed = append(res.ToolsUsed, call.Name)
				res.Outputs = append(res.Outputs, ToolOutput{Name: call.Name, Args: out.args, Result: out.result})
			}
			msgs = append(msgs, llm.Message{Role: llm.RoleTool, ToolCallID: call.ID, ToolName: call.Name, Content: out.payload})
		}
	}
	// Out of steps: ask for a final answer without tools.
	resp, err := r.Router.Stream(ctx, &uid, llm.Request{Feature: feature, System: system + "\nAnswer now with the information you have; do not call tools.",
		Messages: msgs, Temperature: 0.2, MaxTokens: 600}, func(d string) { onEvent(Event{Type: "token", Text: d}) })
	if err != nil {
		return res, err
	}
	res.Text = strings.TrimSpace(resp.Text)
	return res, nil
}

type execOut struct {
	ok      bool
	args    map[string]any
	result  any
	payload string
}

func (r *Runner) execute(ctx context.Context, userID uuid.UUID, conv *uuid.UUID, tools map[string]Tool, call llm.ToolCall, onEvent func(Event)) execOut {
	start := time.Now()
	t, ok := tools[call.Name]
	if !ok {
		r.audit(ctx, userID, conv, call.Name, call.Arguments, "forbidden", ErrUnknownTool.Error(), start)
		return execOut{payload: errPayload("unknown_tool", "This tool does not exist or is not available to this user.")}
	}
	args, err := ValidateArgs(t.Def.Parameters, call.Arguments)
	if err != nil {
		r.audit(ctx, userID, conv, call.Name, call.Arguments, "invalid_args", err.Error(), start)
		onEvent(Event{Type: "tool", Tool: map[string]any{"name": call.Name, "status": "error", "summary": "Invalid request"}})
		return execOut{payload: errPayload("invalid_arguments", err.Error())}
	}
	onEvent(Event{Type: "tool", Tool: map[string]any{"name": call.Name, "status": "running", "summary": summarize(call.Name, args)}})
	timeout := t.Timeout
	if timeout <= 0 {
		timeout = 8 * time.Second
	}
	tctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	result, err := t.Handler(tctx, args)
	if err != nil {
		status := "error"
		if errors.Is(err, context.DeadlineExceeded) {
			status = "timeout"
		}
		var fe interface{ Forbidden() bool }
		if errors.As(err, &fe) && fe.Forbidden() {
			status = "forbidden"
		}
		r.audit(ctx, userID, conv, call.Name, call.Arguments, status, err.Error(), start)
		onEvent(Event{Type: "tool", Tool: map[string]any{"name": call.Name, "status": "error", "summary": "Could not complete " + strings.ReplaceAll(call.Name, "_", " ")}})
		return execOut{payload: errPayload(status, publicMessage(err))}
	}
	r.audit(ctx, userID, conv, call.Name, call.Arguments, "ok", "", start)
	onEvent(Event{Type: "tool", Tool: map[string]any{"name": call.Name, "status": "done", "summary": summarize(call.Name, args)}, ToolName: call.Name, Result: result})
	b, _ := json.Marshal(map[string]any{"ok": true, "result": result})
	payload := string(b)
	if len(payload) > 8000 {
		payload = payload[:8000] + `…"} (truncated)`
	}
	return execOut{ok: true, args: args, result: result, payload: payload}
}

// publicMessage hides internal error details from the model (and so from users).
func publicMessage(err error) string {
	var pe interface{ PublicMessage() string }
	if errors.As(err, &pe) {
		return pe.PublicMessage()
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return "The tool took too long. Try again."
	}
	return "The tool failed."
}

func errPayload(code, msg string) string {
	b, _ := json.Marshal(map[string]any{"ok": false, "error": code, "message": msg})
	return string(b)
}

func summarize(name string, args map[string]any) string {
	label := strings.ReplaceAll(name, "_", " ")
	if q, ok := args["query"].(string); ok && q != "" {
		return fmt.Sprintf("%s: “%s”", label, q)
	}
	if d, ok := args["date"].(string); ok && d != "" {
		return fmt.Sprintf("%s for %s", label, d)
	}
	return label
}

func (r *Runner) audit(ctx context.Context, userID uuid.UUID, conv *uuid.UUID, tool string, args json.RawMessage, status, errText string, start time.Time) {
	if r.Pool == nil {
		return
	}
	if !json.Valid(args) || len(args) == 0 {
		args = json.RawMessage(`{}`)
	}
	if len(args) > 4000 {
		args = json.RawMessage(`{"truncated":true}`)
	}
	_, err := r.Pool.Exec(context.WithoutCancel(ctx), `INSERT INTO ai_tool_calls (conversation_id, user_id, tool, args, status, error, duration_ms)
		VALUES ($1, $2, $3, $4, $5, $6, $7)`, conv, userID, tool, args, status, errText, time.Since(start).Milliseconds())
	if err != nil && r.Log != nil {
		r.Log.Warn("tool call audit failed", "err", err)
	}
}

// ValidateArgs checks raw JSON arguments against a (subset) JSON schema and
// returns the decoded object. Unknown properties are rejected.
func ValidateArgs(schema map[string]any, raw json.RawMessage) (map[string]any, error) {
	if len(raw) == 0 {
		raw = json.RawMessage(`{}`)
	}
	var args map[string]any
	if err := json.Unmarshal(raw, &args); err != nil {
		return nil, fmt.Errorf("%w: arguments must be a JSON object", ErrInvalidArgs)
	}
	if args == nil {
		args = map[string]any{}
	}
	props, _ := schema["properties"].(map[string]any)
	for _, req := range toStrings(schema["required"]) {
		if v, ok := args[req]; !ok || v == nil || v == "" {
			return nil, fmt.Errorf("%w: %s is required", ErrInvalidArgs, req)
		}
	}
	for k, v := range args {
		ps, ok := props[k].(map[string]any)
		if !ok {
			return nil, fmt.Errorf("%w: unknown argument %q", ErrInvalidArgs, k)
		}
		if err := checkValue(k, ps, v); err != nil {
			return nil, err
		}
	}
	return args, nil
}

func checkValue(name string, s map[string]any, v any) error {
	bad := func(msg string) error { return fmt.Errorf("%w: %s %s", ErrInvalidArgs, name, msg) }
	switch s["type"] {
	case "string":
		str, ok := v.(string)
		if !ok {
			return bad("must be a string")
		}
		if ml, ok := s["maxLength"].(int); ok && len([]rune(str)) > ml {
			return bad(fmt.Sprintf("must be at most %d characters", ml))
		}
		if enum := toStrings(s["enum"]); len(enum) > 0 && !slices.Contains(enum, str) {
			return bad("must be one of " + strings.Join(enum, ", "))
		}
		if s["format"] == "uuid" {
			if _, err := uuid.Parse(str); err != nil {
				return bad("must be a UUID")
			}
		}
		if s["format"] == "date" {
			if _, err := time.Parse("2006-01-02", str); err != nil {
				return bad("must be a date YYYY-MM-DD")
			}
		}
		if s["format"] == "date-time" {
			if _, err := time.Parse(time.RFC3339, str); err != nil {
				return bad("must be an RFC 3339 date-time")
			}
		}
	case "integer", "number":
		f, ok := v.(float64)
		if !ok || math.IsNaN(f) {
			return bad("must be a number")
		}
		if s["type"] == "integer" && f != math.Trunc(f) {
			return bad("must be an integer")
		}
		if mn, ok := toFloat(s["minimum"]); ok && f < mn {
			return bad(fmt.Sprintf("must be ≥ %v", mn))
		}
		if mx, ok := toFloat(s["maximum"]); ok && f > mx {
			return bad(fmt.Sprintf("must be ≤ %v", mx))
		}
	case "boolean":
		if _, ok := v.(bool); !ok {
			return bad("must be true or false")
		}
	case "array":
		arr, ok := v.([]any)
		if !ok {
			return bad("must be an array")
		}
		if mi, ok := s["maxItems"].(int); ok && len(arr) > mi {
			return bad(fmt.Sprintf("must have at most %d items", mi))
		}
		if items, ok := s["items"].(map[string]any); ok {
			for _, it := range arr {
				if err := checkValue(name+"[]", items, it); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

func toStrings(v any) []string {
	switch x := v.(type) {
	case []string:
		return x
	case []any:
		out := make([]string, 0, len(x))
		for _, e := range x {
			if s, ok := e.(string); ok {
				out = append(out, s)
			}
		}
		return out
	}
	return nil
}

func toFloat(v any) (float64, bool) {
	switch x := v.(type) {
	case int:
		return float64(x), true
	case float64:
		return x, true
	}
	return 0, false
}

// Helpers for handlers reading validated args.

func Str(args map[string]any, k string) string { s, _ := args[k].(string); return strings.TrimSpace(s) }

func Int(args map[string]any, k string, def int) int {
	if f, ok := args[k].(float64); ok {
		return int(f)
	}
	return def
}

func UUID(args map[string]any, k string) (uuid.UUID, bool) {
	id, err := uuid.Parse(Str(args, k))
	return id, err == nil
}

func Strs(args map[string]any, k string) []string {
	return toStrings(args[k])
}
