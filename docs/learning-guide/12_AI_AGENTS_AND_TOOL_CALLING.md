# 12 — AI Agents and Tool Calling

## What problem it solves

A chat assistant that can only *talk* is limited. Customers want it to *do* things: "find an AC technician near Mirpur", "is tomorrow 10am free?", "book it", "cancel my booking SS-…".

**Tool calling** lets a model ask your code to run a function, for example `check_availability(service_id, date)`. An **agent** is a loop that calls the model, runs the requested tools, feeds the results back, and repeats until the model can answer.

That is powerful and also risky. A model that can call tools can be tricked (prompt injection), loop forever, pass bad arguments, or take actions the user did not want. This chapter shows how ServiceSphere gives the model useful tools while keeping it on a short leash.

## How ServiceSphere does it

### 1. The agent loop

`internal/ai/agent/agent.go` explains the contract in its package comment:

```go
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
```

```mermaid
sequenceDiagram
    participant U as Customer
    participant R as agent.Runner
    participant M as LLM (via Router)
    participant T as Tool handler (Go)
    U->>R: "Is AC repair free tomorrow at 10?"
    loop up to MaxSteps (5)
        R->>M: system prompt + history + tool definitions
        M-->>R: tool_call check_availability {...}
        R->>R: tool exists? ValidateArgs(schema)
        R->>T: handler(ctx with timeout, args)
        T-->>R: result (minimal JSON view)
        R->>R: audit row in ai_tool_calls
        R->>M: tool result (truncated to 8000 chars)
    end
    M-->>R: final text
    R-->>U: streamed answer + cards
```

`Runner.Run` in code:

```go
for step := 1; step <= maxSteps; step++ {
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
	...
}
// Out of steps: ask for a final answer without tools.
```

The **hard limits**:

| Limit | Assistant | Provider insights (`bizai`) |
|---|---|---|
| `MaxSteps` (model turns) | 5 | 4 |
| `MaxCallsPerStep` | 3 | 3 |
| Per-tool timeout | default 8 s (`create_booking`: 10 s) | default 8 s |
| Result size fed back | 8,000 characters | 8,000 characters |

When the steps run out, the runner makes one last call **without tools**: "Answer now with the information you have; do not call tools." This guarantees the loop ends.

### 2. Executing a tool safely

`Runner.execute`:

```go
t, ok := tools[call.Name]
if !ok {
	r.audit(ctx, userID, conv, call.Name, call.Arguments, "forbidden", ErrUnknownTool.Error(), start)
	return execOut{payload: errPayload("unknown_tool", "This tool does not exist or is not available to this user.")}
}
args, err := ValidateArgs(t.Def.Parameters, call.Arguments)
if err != nil {
	r.audit(ctx, userID, conv, call.Name, call.Arguments, "invalid_args", err.Error(), start)
	...
	return execOut{payload: errPayload("invalid_arguments", err.Error())}
}
...
tctx, cancel := context.WithTimeout(ctx, timeout)
defer cancel()
result, err := t.Handler(tctx, args)
```

Notice that errors are **returned to the model as data** ("invalid_arguments: ..."), so it can correct itself on the next step. Internal error details are hidden by `publicMessage`. Every call, successful or not, is written to `ai_tool_calls` with the status `ok`, `invalid_args`, `forbidden`, `error` or `timeout`. The arguments are truncated to 4,000 characters.

### 3. JSON-schema validation of arguments

`ValidateArgs` implements the subset of JSON Schema the tools use:

- `required` fields,
- **no unknown properties**, so a model tricked into adding `"customer_id": "<someone else>"` is refused,
- strings: `maxLength`, `enum`, `format` (`uuid`, `date`, `date-time`),
- integers and numbers: `minimum`, `maximum`,
- booleans, and arrays with `maxItems` and `items`.

`TestValidateArgs` and `TestRunnerValidatesAndRejectsUnknownTools` in `agent_test.go` cover these rules. Five of the `guardrails` eval cases (chapter 10) check them again.

### 4. The assistant's tools

`internal/ai/assistant/tools.go` registers eleven tools for the LLM engine:

| Tool | What it does |
|---|---|
| `search_services` | Hybrid search (chapter 11) with optional city, category, price and rating filters |
| `get_service_details` | One listing |
| `search_providers` | Find providers |
| `compare_providers` | Side-by-side comparison |
| `check_availability` | Real slots from the booking engine (chapter 07) |
| `get_booking_details` | One of *this customer's* bookings |
| `get_customer_bookings` | This customer's bookings |
| `get_service_recommendations` | Recommender (chapter 13) |
| `create_booking` | **PREPARE only**, creates a pending action |
| `cancel_booking` | **PREPARE only**, creates a pending action |
| `search_knowledge` | RAG over policies (chapter 11) |

Three design points:

1. **Identity comes from the session, not from the model.** Tool handlers close over the turn's principal (`t.p`). No tool takes a `customer_id` argument. `findBooking` looks a booking up by reference **and** the customer's ID, so a customer cannot read someone else's booking by guessing a reference.
2. **The model sees a minimal view.** A tool result is an `out` value whose `MarshalJSON` returns only `View`: "the model sees View (via MarshalJSON); the UI gets the card." Rich data goes to the frontend as cards, while the model receives only what it needs. This is less data to leak and fewer tokens.
3. **Tools reuse business services.** `check_availability` calls `Bookings.AvailableSlots`; it does not have its own SQL. The rules stay in one place.

### 5. Human-in-the-loop: the model can only *propose*

ADR-018, "Human-in-the-loop for sensitive AI actions", is the key safety rule. The tool description says it directly:

```go
{Def: llm.ToolDef{Name: "create_booking", Description: "PREPARE a booking request for an open slot returned by check_availability. This does NOT book: the customer must press Confirm on the card that appears.",
```

What happens:

```mermaid
flowchart TD
    A[Model calls create_booking] --> B["proposeBooking: re-check the slot<br/>against Bookings.AvailableSlots"]
    B -->|slot gone| X[Error to the model: slot no longer available]
    B -->|ok| C["createAction: cancel older pending action of same kind,<br/>INSERT ai_pending_actions (expires in 15 min)"]
    C --> D[Card with Confirm / Cancel shown to the customer]
    D -->|customer clicks Confirm| E["POST /assistant/actions/{id}/confirm"]
    E --> F["Atomic claim: UPDATE ... SET status='confirmed'<br/>WHERE status='pending' AND expires_at > now()"]
    F --> G["Bookings.Create(... Source: 'assistant')<br/>full validation + lock + exclusion constraint"]
    G -->|ok| H[status stays confirmed; result stored; audit assistant.action_confirmed]
    G -->|fails, e.g. slot taken| I[status = failed; audit assistant.action_failed; 409 to the customer]
```

Important properties, each checked by an API test in `internal/server/server_test.go`:

- **Nothing is written until the human confirms.** `TestAssistantBookingNeedsConfirmation` counts bookings before the confirm and expects zero.
- **Exactly once.** A second confirm gets `409 action_already_confirmed`.
- **Only the owner can confirm.** Another customer gets a 404 for both the conversation and the action.
- **The stored proposal is not trusted.** `TestAssistantConfirmRevalidatesTheSlot` has another customer book the slot between proposal and confirmation. The confirm then fails with `409 slot_unavailable`, and the action is marked `failed`. As the test comment says: "The booking engine — not the stored proposal — decides."
- **Proposals expire** after 15 minutes (`ActionTTL`). A newer proposal of the same kind replaces older unconfirmed ones in that conversation.

`cancel_booking` works the same way. `proposeCancel` also checks the booking's `AllowedActions` and previews the refund using the same `CancellationRefund` function the real cancellation will use, so the preview cannot disagree with the policy.

### 6. The baseline dialogue manager

Without an LLM, `assistant/engine.go` runs a deterministic **dialogue manager** built on `internal/ai/nlp`:

- `ClassifyIntent` uses ordered phrase rules in English and Bangla: greeting, help, policy question, my bookings, booking detail, cancel, compare, recommend, book/availability, search.
- `ParseWhen` understands phrases like "tomorrow at 10" and "next Friday evening" (the supported phrases are listed in `nlp/when.go`). `Ordinal` understands "the first one" and "second".
- `BookingRef` extracts references matching `SS-[A-Z0-9]{6}`.
- **Conversation state** (the services and slots in focus, the remembered date, the current goal) is stored in `conversations.state` (`jsonb`), so "book the first one tomorrow at 10" works as a follow-up to a search.

The baseline uses **the same capability functions** as the LLM tools (`searchServices`, `proposeBooking`, `proposeCancel`, ...) and writes `ai_tool_calls` rows with `{"engine":"baseline"}` arguments. The safety properties above therefore hold for both engines. The API tests run against the baseline (`AI_PROVIDER=none`), and the `proposeBooking` helper in `server_test.go` drives it with "AC repair" followed by "book the first one tomorrow at 10:00".

### 7. Streaming the agent to the browser

`assistant/handler.go` streams Server-Sent Events when the client sends `Accept: text/event-stream`: `meta` (engine, language, fallback flag), `token` (text fragments), `tool` (running/done/error with a short summary), cards and actions, then `done`, or `error`. If the LLM fails mid-turn, the service falls back to the baseline and emits `meta` with `fallback: true`.

## Why this design over alternatives

- **"Let the model call the booking API directly"** is the risky default. One injected sentence in a service description could trigger a booking or cancellation. The proposal/confirm split keeps a human in charge of every state change.
- **Free-form arguments without schema validation** let a model (or an attacker steering it) send anything. Strict validation turns that into a recoverable error.
- **An agent framework** (LangChain and similar) would hide the loop. Here the whole loop is about 200 readable lines with explicit limits.
- **The same capabilities for the LLM and baseline engines** mean the safety tests cover both, and the product works without a key.

## Common mistakes

- **Trusting model-supplied IDs for authorization.**
- **No step limit**, so a confused model loops and burns money.
- **Returning raw internal errors or full database rows to the model.**
- **Executing an action because the model *said* the user agreed.** Only a real HTTP request from the user's session counts.
- **Trusting a stored proposal at execution time.** Re-validate, because the world changed.
- **Not auditing tool calls.** Without `ai_tool_calls`, you cannot investigate what an agent did.

## Try it yourself

1. In the UI (or with `curl` against `/api/v1/assistant/...`), say "AC repair", then "book the first one tomorrow at 10:00". Inspect the new row: `SELECT action, status, expires_at, args FROM ai_pending_actions ORDER BY created_at DESC LIMIT 1;`.
2. Confirm it twice and read the second error.
3. Run `SELECT tool, status, args FROM ai_tool_calls ORDER BY created_at DESC LIMIT 10;`.
4. Add a test case to `TestValidateArgs` for an integer below `minimum`.
5. Read `systemPrompt` in `assistant/engine.go` and find each rule's matching *code-level* enforcement. Which rules are only "asked for" in the prompt and not enforced in code?

## Self-check questions

1. What five things does the runner do for every tool call?
2. How does ServiceSphere stop a model from acting on another customer's booking, even if the prompt is injected?
3. Why does `Confirm` call `Bookings.Create` instead of trusting the slot stored in the pending action?
4. What happens when the agent reaches `MaxSteps`?
5. Why do the baseline and LLM engines share the same capability functions?
