package llm

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
)

// OpenAI talks to the Chat Completions and Embeddings APIs. Because the base
// URL is configurable it also works with any OpenAI-compatible server
// (for example a local Ollama or vLLM instance), which is the safe local
// alternative when no cloud key is available.
type OpenAI struct {
	apiKey     string
	model      string
	embedModel string
	baseURL    string
}

func NewOpenAI(apiKey, model, embedModel, baseURL string) *OpenAI {
	if baseURL == "" {
		baseURL = "https://api.openai.com/v1"
	}
	return &OpenAI{apiKey: apiKey, model: model, embedModel: embedModel, baseURL: strings.TrimRight(baseURL, "/")}
}

func (o *OpenAI) Name() string  { return "openai" }
func (o *OpenAI) Model() string { return o.model }

type oaiToolCall struct {
	Index    int    `json:"index,omitempty"`
	ID       string `json:"id,omitempty"`
	Type     string `json:"type,omitempty"`
	Function struct {
		Name      string `json:"name,omitempty"`
		Arguments string `json:"arguments,omitempty"`
	} `json:"function"`
}
type oaiMessage struct {
	Role       string        `json:"role"`
	Content    *string       `json:"content"`
	ToolCalls  []oaiToolCall `json:"tool_calls,omitempty"`
	ToolCallID string        `json:"tool_call_id,omitempty"`
}
type oaiUsage struct {
	PromptTokens     int `json:"prompt_tokens"`
	CompletionTokens int `json:"completion_tokens"`
}

func (o *OpenAI) headers() map[string]string {
	h := map[string]string{}
	if o.apiKey != "" {
		h["Authorization"] = "Bearer " + o.apiKey
	}
	return h
}

func (o *OpenAI) buildRequest(req Request, stream bool) map[string]any {
	str := func(s string) *string { return &s }
	var msgs []oaiMessage
	if req.System != "" {
		msgs = append(msgs, oaiMessage{Role: "system", Content: str(req.System)})
	}
	for _, m := range req.Messages {
		switch m.Role {
		case RoleUser:
			msgs = append(msgs, oaiMessage{Role: "user", Content: str(m.Content)})
		case RoleAssistant:
			om := oaiMessage{Role: "assistant"}
			if m.Content != "" {
				om.Content = str(m.Content)
			}
			for _, tc := range m.ToolCalls {
				c := oaiToolCall{ID: tc.ID, Type: "function"}
				c.Function.Name = tc.Name
				c.Function.Arguments = string(tc.Arguments)
				if c.Function.Arguments == "" {
					c.Function.Arguments = "{}"
				}
				om.ToolCalls = append(om.ToolCalls, c)
			}
			msgs = append(msgs, om)
		case RoleTool:
			msgs = append(msgs, oaiMessage{Role: "tool", Content: str(m.Content), ToolCallID: m.ToolCallID})
		}
	}
	body := map[string]any{"model": o.model, "messages": msgs, "temperature": req.Temperature}
	if req.MaxTokens > 0 {
		body["max_completion_tokens"] = req.MaxTokens
	}
	if req.JSON {
		body["response_format"] = map[string]string{"type": "json_object"}
	}
	if len(req.Tools) > 0 {
		var tools []map[string]any
		for _, t := range req.Tools {
			tools = append(tools, map[string]any{"type": "function", "function": map[string]any{
				"name": t.Name, "description": t.Description, "parameters": t.Parameters}})
		}
		body["tools"] = tools
	}
	if stream {
		body["stream"] = true
		body["stream_options"] = map[string]bool{"include_usage": true}
	}
	return body
}

func (o *OpenAI) Generate(ctx context.Context, req Request) (*Response, error) {
	var resp struct {
		Choices []struct {
			Message oaiMessage `json:"message"`
		} `json:"choices"`
		Usage oaiUsage `json:"usage"`
	}
	if err := postJSON(ctx, "openai", o.baseURL+"/chat/completions", o.headers(), o.buildRequest(req, false), &resp); err != nil {
		return nil, err
	}
	if len(resp.Choices) == 0 {
		return nil, &APIError{Provider: "openai", Status: 502, Body: "no choices"}
	}
	m := resp.Choices[0].Message
	out := &Response{Provider: "openai", Model: o.model,
		Usage: Usage{InputTokens: resp.Usage.PromptTokens, OutputTokens: resp.Usage.CompletionTokens}}
	if m.Content != nil {
		out.Text = *m.Content
	}
	for _, tc := range m.ToolCalls {
		out.ToolCalls = append(out.ToolCalls, ToolCall{ID: tc.ID, Name: tc.Function.Name, Arguments: json.RawMessage(nonEmptyJSON(tc.Function.Arguments))})
	}
	return out, nil
}

func (o *OpenAI) Stream(ctx context.Context, req Request, onDelta func(string)) (*Response, error) {
	out := &Response{Provider: "openai", Model: o.model}
	var text strings.Builder
	calls := map[int]*oaiToolCall{}
	err := postSSE(ctx, "openai", o.baseURL+"/chat/completions", o.headers(), o.buildRequest(req, true), func(data []byte) error {
		var chunk struct {
			Choices []struct {
				Delta struct {
					Content   string        `json:"content"`
					ToolCalls []oaiToolCall `json:"tool_calls"`
				} `json:"delta"`
			} `json:"choices"`
			Usage *oaiUsage `json:"usage"`
		}
		if err := json.Unmarshal(data, &chunk); err != nil {
			return err
		}
		for _, c := range chunk.Choices {
			if c.Delta.Content != "" {
				text.WriteString(c.Delta.Content)
				if onDelta != nil {
					onDelta(c.Delta.Content)
				}
			}
			// Tool calls arrive in fragments keyed by index; concatenate arguments.
			for _, tc := range c.Delta.ToolCalls {
				cur, ok := calls[tc.Index]
				if !ok {
					cur = &oaiToolCall{Index: tc.Index}
					calls[tc.Index] = cur
				}
				if tc.ID != "" {
					cur.ID = tc.ID
				}
				if tc.Function.Name != "" {
					cur.Function.Name = tc.Function.Name
				}
				cur.Function.Arguments += tc.Function.Arguments
			}
		}
		if chunk.Usage != nil {
			out.Usage = Usage{InputTokens: chunk.Usage.PromptTokens, OutputTokens: chunk.Usage.CompletionTokens}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	idx := make([]int, 0, len(calls))
	for i := range calls {
		idx = append(idx, i)
	}
	sort.Ints(idx)
	for _, i := range idx {
		c := calls[i]
		out.ToolCalls = append(out.ToolCalls, ToolCall{ID: c.ID, Name: c.Function.Name, Arguments: json.RawMessage(nonEmptyJSON(c.Function.Arguments))})
	}
	out.Text = text.String()
	return out, nil
}

func nonEmptyJSON(s string) string {
	if strings.TrimSpace(s) == "" {
		return "{}"
	}
	return s
}

// OpenAIEmbedder calls /embeddings with dimensions=dims (text-embedding-3-* support shortening).
type OpenAIEmbedder struct {
	o    *OpenAI
	dims int
}

func (o *OpenAI) Embedder(dims int) *OpenAIEmbedder { return &OpenAIEmbedder{o: o, dims: dims} }

func (e *OpenAIEmbedder) Name() string { return "openai:" + e.o.embedModel }
func (e *OpenAIEmbedder) Dims() int    { return e.dims }

func (e *OpenAIEmbedder) Embed(ctx context.Context, texts []string, _ EmbedKind) ([][]float32, error) {
	var resp struct {
		Data []struct {
			Index     int       `json:"index"`
			Embedding []float32 `json:"embedding"`
		} `json:"data"`
	}
	body := map[string]any{"model": e.o.embedModel, "input": texts, "dimensions": e.dims}
	if err := postJSON(ctx, "openai", e.o.baseURL+"/embeddings", e.o.headers(), body, &resp); err != nil {
		return nil, err
	}
	if len(resp.Data) != len(texts) {
		return nil, fmt.Errorf("openai: got %d embeddings for %d texts", len(resp.Data), len(texts))
	}
	out := make([][]float32, len(texts))
	for _, d := range resp.Data {
		if d.Index < 0 || d.Index >= len(out) || len(d.Embedding) != e.dims {
			return nil, fmt.Errorf("openai: bad embedding index %d / dims %d", d.Index, len(d.Embedding))
		}
		out[d.Index] = Normalize(d.Embedding)
	}
	return out, nil
}
