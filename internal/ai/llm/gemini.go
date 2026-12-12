package llm

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
)

// Gemini talks to the Google Gemini REST API (generativelanguage.googleapis.com).
// The key is sent in the x-goog-api-key header, never in the URL, so it does
// not end up in proxy or access logs.
type Gemini struct {
	apiKey     string
	model      string
	embedModel string
	baseURL    string
}

func NewGemini(apiKey, model, embedModel string) *Gemini {
	return &Gemini{apiKey: apiKey, model: model, embedModel: embedModel,
		baseURL: "https://generativelanguage.googleapis.com/v1beta"}
}

// WithBaseURL points the adapter at a test server.
func (g *Gemini) WithBaseURL(u string) *Gemini { g.baseURL = strings.TrimRight(u, "/"); return g }

func (g *Gemini) Name() string  { return "gemini" }
func (g *Gemini) Model() string { return g.model }

// ---- wire types (only the fields we use) ----

type gemPart struct {
	Text             string           `json:"text,omitempty"`
	FunctionCall     *gemFunctionCall `json:"functionCall,omitempty"`
	FunctionResponse *gemFunctionResp `json:"functionResponse,omitempty"`
	ThoughtSignature string           `json:"thoughtSignature,omitempty"`
	Thought          bool             `json:"thought,omitempty"`
}
type gemFunctionCall struct {
	ID   string          `json:"id,omitempty"`
	Name string          `json:"name"`
	Args json.RawMessage `json:"args,omitempty"`
}
type gemFunctionResp struct {
	ID       string         `json:"id,omitempty"`
	Name     string         `json:"name"`
	Response map[string]any `json:"response"`
}
type gemContent struct {
	Role  string    `json:"role,omitempty"`
	Parts []gemPart `json:"parts"`
}
type gemRequest struct {
	SystemInstruction *gemContent    `json:"systemInstruction,omitempty"`
	Contents          []gemContent   `json:"contents"`
	Tools             []gemTool      `json:"tools,omitempty"`
	GenerationConfig  map[string]any `json:"generationConfig,omitempty"`
}
type gemTool struct {
	FunctionDeclarations []gemFuncDecl `json:"functionDeclarations"`
}
type gemFuncDecl struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	Parameters  map[string]any `json:"parameters,omitempty"`
}
type gemResponse struct {
	Candidates []struct {
		Content      gemContent `json:"content"`
		FinishReason string     `json:"finishReason"`
	} `json:"candidates"`
	UsageMetadata struct {
		PromptTokenCount     int `json:"promptTokenCount"`
		CandidatesTokenCount int `json:"candidatesTokenCount"`
	} `json:"usageMetadata"`
	PromptFeedback *struct {
		BlockReason string `json:"blockReason"`
	} `json:"promptFeedback"`
}

func (g *Gemini) buildRequest(req Request) gemRequest {
	out := gemRequest{}
	if req.System != "" {
		out.SystemInstruction = &gemContent{Parts: []gemPart{{Text: req.System}}}
	}
	for _, m := range req.Messages {
		switch m.Role {
		case RoleUser:
			out.Contents = append(out.Contents, gemContent{Role: "user", Parts: []gemPart{{Text: m.Content}}})
		case RoleAssistant:
			c := gemContent{Role: "model"}
			if m.Content != "" {
				c.Parts = append(c.Parts, gemPart{Text: m.Content})
			}
			for _, tc := range m.ToolCalls {
				args := tc.Arguments
				if len(args) == 0 {
					args = json.RawMessage(`{}`)
				}
				c.Parts = append(c.Parts, gemPart{FunctionCall: &gemFunctionCall{ID: tc.ID, Name: tc.Name, Args: args}, ThoughtSignature: tc.Signature})
			}
			if len(c.Parts) > 0 {
				out.Contents = append(out.Contents, c)
			}
		case RoleTool:
			var resp map[string]any
			if err := json.Unmarshal([]byte(m.Content), &resp); err != nil {
				resp = map[string]any{"result": m.Content}
			}
			part := gemPart{FunctionResponse: &gemFunctionResp{ID: m.ToolCallID, Name: m.ToolName, Response: resp}}
			// Consecutive tool results belong in one user turn.
			if n := len(out.Contents); n > 0 && out.Contents[n-1].Role == "user" && out.Contents[n-1].Parts[0].FunctionResponse != nil {
				out.Contents[n-1].Parts = append(out.Contents[n-1].Parts, part)
			} else {
				out.Contents = append(out.Contents, gemContent{Role: "user", Parts: []gemPart{part}})
			}
		}
	}
	if len(req.Tools) > 0 {
		t := gemTool{}
		for _, d := range req.Tools {
			t.FunctionDeclarations = append(t.FunctionDeclarations, gemFuncDecl{Name: d.Name, Description: d.Description, Parameters: geminiSchema(d.Parameters)})
		}
		out.Tools = []gemTool{t}
	}
	cfg := map[string]any{"temperature": req.Temperature}
	if req.MaxTokens > 0 {
		cfg["maxOutputTokens"] = req.MaxTokens
	}
	if req.JSON {
		cfg["responseMimeType"] = "application/json"
	}
	out.GenerationConfig = cfg
	return out
}

func (g *Gemini) headers() map[string]string { return map[string]string{"x-goog-api-key": g.apiKey} }

func (g *Gemini) endpoint(action string) string {
	return fmt.Sprintf("%s/models/%s:%s", g.baseURL, url.PathEscape(g.model), action)
}

func (g *Gemini) Generate(ctx context.Context, req Request) (*Response, error) {
	var gr gemResponse
	if err := postJSON(ctx, "gemini", g.endpoint("generateContent"), g.headers(), g.buildRequest(req), &gr); err != nil {
		return nil, err
	}
	return g.toResponse([]gemResponse{gr})
}

func (g *Gemini) Stream(ctx context.Context, req Request, onDelta func(string)) (*Response, error) {
	var chunks []gemResponse
	err := postSSE(ctx, "gemini", g.endpoint("streamGenerateContent")+"?alt=sse", g.headers(), g.buildRequest(req), func(data []byte) error {
		var gr gemResponse
		if err := json.Unmarshal(data, &gr); err != nil {
			return err
		}
		for _, c := range gr.Candidates {
			for _, p := range c.Content.Parts {
				if p.Text != "" && !p.Thought && onDelta != nil {
					onDelta(p.Text)
				}
			}
		}
		chunks = append(chunks, gr)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return g.toResponse(chunks)
}

// toResponse merges one or more (streamed) answers into a Response.
func (g *Gemini) toResponse(chunks []gemResponse) (*Response, error) {
	out := &Response{Provider: "gemini", Model: g.model}
	var text strings.Builder
	for _, gr := range chunks {
		if gr.PromptFeedback != nil && gr.PromptFeedback.BlockReason != "" {
			return nil, &APIError{Provider: "gemini", Status: 400, Body: "prompt blocked: " + gr.PromptFeedback.BlockReason}
		}
		for _, c := range gr.Candidates {
			for _, p := range c.Content.Parts {
				switch {
				case p.FunctionCall != nil:
					id := p.FunctionCall.ID
					if id == "" {
						id = fmt.Sprintf("call_%d", len(out.ToolCalls)+1)
					}
					out.ToolCalls = append(out.ToolCalls, ToolCall{ID: id, Name: p.FunctionCall.Name, Arguments: p.FunctionCall.Args, Signature: p.ThoughtSignature})
				case p.Text != "" && !p.Thought:
					text.WriteString(p.Text)
				}
			}
		}
		// Usage metadata is cumulative; the last chunk carries the totals.
		if gr.UsageMetadata.PromptTokenCount > 0 {
			out.Usage = Usage{InputTokens: gr.UsageMetadata.PromptTokenCount, OutputTokens: gr.UsageMetadata.CandidatesTokenCount}
		}
	}
	out.Text = text.String()
	return out, nil
}

// ---- embeddings ----

// GeminiEmbedder uses batchEmbedContents with outputDimensionality=dims.
type GeminiEmbedder struct {
	g    *Gemini
	dims int
}

func (g *Gemini) Embedder(dims int) *GeminiEmbedder { return &GeminiEmbedder{g: g, dims: dims} }

func (e *GeminiEmbedder) Name() string { return "gemini:" + e.g.embedModel }
func (e *GeminiEmbedder) Dims() int    { return e.dims }

func (e *GeminiEmbedder) Embed(ctx context.Context, texts []string, kind EmbedKind) ([][]float32, error) {
	task := "RETRIEVAL_DOCUMENT"
	if kind == EmbedQuery {
		task = "RETRIEVAL_QUERY"
	}
	type part struct {
		Text string `json:"text"`
	}
	type item struct {
		Model   string `json:"model"`
		Content struct {
			Parts []part `json:"parts"`
		} `json:"content"`
		TaskType             string `json:"taskType"`
		OutputDimensionality int    `json:"outputDimensionality"`
	}
	var body struct {
		Requests []item `json:"requests"`
	}
	for _, t := range texts {
		it := item{Model: "models/" + e.g.embedModel, TaskType: task, OutputDimensionality: e.dims}
		it.Content.Parts = []part{{Text: t}}
		body.Requests = append(body.Requests, it)
	}
	var resp struct {
		Embeddings []struct {
			Values []float32 `json:"values"`
		} `json:"embeddings"`
	}
	u := fmt.Sprintf("%s/models/%s:batchEmbedContents", e.g.baseURL, url.PathEscape(e.g.embedModel))
	if err := postJSON(ctx, "gemini", u, e.g.headers(), body, &resp); err != nil {
		return nil, err
	}
	if len(resp.Embeddings) != len(texts) {
		return nil, fmt.Errorf("gemini: got %d embeddings for %d texts", len(resp.Embeddings), len(texts))
	}
	out := make([][]float32, len(texts))
	for i, em := range resp.Embeddings {
		if len(em.Values) != e.dims {
			return nil, fmt.Errorf("gemini: embedding has %d dims, want %d", len(em.Values), e.dims)
		}
		// Truncated (MRL) Gemini embeddings are not unit length; normalise for cosine.
		out[i] = Normalize(em.Values)
	}
	return out, nil
}

// geminiSchema keeps only the schema keywords Gemini's function declarations
// accept. Our own validator (package agent) still enforces the full schema.
func geminiSchema(in map[string]any) map[string]any {
	if in == nil {
		return nil
	}
	out := map[string]any{}
	for k, v := range in {
		switch k {
		case "type", "description", "required", "enum":
			out[k] = v
		case "format":
			if v == "date-time" {
				out[k] = v
			}
		case "items":
			if m, ok := v.(map[string]any); ok {
				out[k] = geminiSchema(m)
			}
		case "properties":
			if m, ok := v.(map[string]any); ok {
				props := map[string]any{}
				for name, p := range m {
					if pm, ok := p.(map[string]any); ok {
						props[name] = geminiSchema(pm)
					}
				}
				out[k] = props
			}
		}
	}
	return out
}
