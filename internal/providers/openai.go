package providers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"
)

const (
	anthropicVersion   = "2023-06-01"
	claudeOAuthBeta    = "oauth-2025-04-20"
	claudeCLIUserAgent = "claude-cli/1.0"
	codexOriginator    = "codex_cli_rs"
)

type responseFormatJSONSchema struct {
	Name   string          `json:"name"`
	Schema json.RawMessage `json:"schema"`
	Strict bool            `json:"strict"`
}

type responseFormat struct {
	Type       string                   `json:"type"`
	JSONSchema responseFormatJSONSchema `json:"json_schema"`
}

type chatRequest struct {
	Model          string          `json:"model"`
	Messages       []Message       `json:"messages"`
	MaxTokens      int             `json:"max_tokens"`
	Temperature    float64         `json:"temperature"`
	ResponseFormat *responseFormat `json:"response_format,omitempty"`
}

type chatResponse struct {
	Model   string `json:"model"`
	Choices []struct {
		Message struct {
			Content string `json:"content"`
		} `json:"message"`
	} `json:"choices"`
	Usage struct {
		PromptTokens     int `json:"prompt_tokens"`
		CompletionTokens int `json:"completion_tokens"`
	} `json:"usage"`
}

func (g *gateway) buildChatRequest(req Request) (chatRequest, error) {
	if err := validateSchema(req.Schema); err != nil {
		return chatRequest{}, err
	}
	msgs := make([]Message, 0, len(req.Messages)+1)
	if req.System != "" {
		msgs = append(msgs, Message{Role: "system", Content: req.System})
	}
	msgs = append(msgs, req.Messages...)
	body := chatRequest{
		Model:       g.cfg.Model,
		Messages:    msgs,
		MaxTokens:   maxTokensOrDefault(req.MaxTokens),
		Temperature: req.Temperature,
	}
	if len(strings.TrimSpace(string(req.Schema))) > 0 {
		body.ResponseFormat = &responseFormat{
			Type: "json_schema",
			JSONSchema: responseFormatJSONSchema{
				Name:   "out",
				Schema: req.Schema,
				Strict: true,
			},
		}
	}
	return body, nil
}

func (g *gateway) completeOpenAI(ctx context.Context, req Request, start time.Time) (Response, error) {
	body, err := g.buildChatRequest(req)
	if err != nil {
		return Response{}, err
	}
	data, err := g.send(ctx, http.MethodPost, "/chat/completions", body)
	if err != nil {
		return Response{}, err
	}
	var out chatResponse
	if err := decodeJSON(data, &out); err != nil {
		return Response{}, err
	}
	if len(out.Choices) == 0 {
		return Response{}, errors.New("providers: openai response has no choices")
	}
	text := out.Choices[0].Message.Content
	resp := Response{Model: out.Model}
	g.fillResponse(&resp, out.Model, req.Schema, text, out.Usage.PromptTokens, out.Usage.CompletionTokens, start)
	return resp, nil
}

// ---- Anthropic wire (anthropic and claude_oauth) ----

type anthropicMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type anthropicTool struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	InputSchema json.RawMessage `json:"input_schema"`
}

type anthropicToolChoice struct {
	Type string `json:"type"`
	Name string `json:"name"`
}

type anthropicRequest struct {
	Model       string               `json:"model"`
	System      string               `json:"system,omitempty"`
	Messages    []anthropicMessage   `json:"messages"`
	MaxTokens   int                  `json:"max_tokens"`
	Temperature float64              `json:"temperature"`
	Tools       []anthropicTool      `json:"tools,omitempty"`
	ToolChoice  *anthropicToolChoice `json:"tool_choice,omitempty"`
	Stream      bool                 `json:"stream,omitempty"`
}

type anthropicResponse struct {
	Model   string `json:"model"`
	Content []struct {
		Type  string          `json:"type"`
		Text  string          `json:"text"`
		Name  string          `json:"name"`
		Input json.RawMessage `json:"input"`
	} `json:"content"`
	Usage struct {
		InputTokens  int `json:"input_tokens"`
		OutputTokens int `json:"output_tokens"`
	} `json:"usage"`
}

func (g *gateway) completeAnthropic(ctx context.Context, req Request, start time.Time) (Response, error) {
	if err := validateSchema(req.Schema); err != nil {
		return Response{}, err
	}
	body := anthropicRequest{
		Model:       g.cfg.Model,
		MaxTokens:   maxTokensOrDefault(req.MaxTokens),
		Temperature: req.Temperature,
	}
	var systemParts []string
	if req.System != "" {
		systemParts = append(systemParts, req.System)
	}
	for _, m := range req.Messages {
		if strings.EqualFold(m.Role, "system") {
			if m.Content != "" {
				systemParts = append(systemParts, m.Content)
			}
			continue
		}
		role := m.Role
		if role == "" {
			role = "user"
		}
		body.Messages = append(body.Messages, anthropicMessage{Role: role, Content: m.Content})
	}
	if len(systemParts) > 0 {
		body.System = strings.Join(systemParts, "\n\n")
	}
	if len(strings.TrimSpace(string(req.Schema))) > 0 {
		body.Tools = []anthropicTool{{
			Name:        "out",
			Description: "",
			InputSchema: req.Schema,
		}}
		body.ToolChoice = &anthropicToolChoice{Type: "tool", Name: "out"}
	}

	data, err := g.send(ctx, http.MethodPost, "/v1/messages", body)
	if err != nil {
		return Response{}, err
	}
	var out anthropicResponse
	if err := decodeJSON(data, &out); err != nil {
		return Response{}, err
	}
	var textParts []string
	var toolInput json.RawMessage
	for _, block := range out.Content {
		switch block.Type {
		case "text":
			if block.Text != "" {
				textParts = append(textParts, block.Text)
			}
		case "tool_use":
			if toolInput == nil && (block.Name == "out" || block.Name == "") && len(block.Input) > 0 {
				toolInput = block.Input
			}
		}
	}
	if toolInput == nil {
		for _, block := range out.Content {
			if block.Type == "tool_use" && len(block.Input) > 0 {
				toolInput = block.Input
				break
			}
		}
	}
	text := strings.Join(textParts, "")
	resp := Response{Model: out.Model, JSON: toolInput}
	g.fillResponse(&resp, out.Model, req.Schema, text, out.Usage.InputTokens, out.Usage.OutputTokens, start)
	return resp, nil
}

// ---- Readiness ----

func (g *gateway) Ready(ctx context.Context) error {
	// The models endpoint is a cheap authenticated probe. For openai_compat a
	// 404 is tolerated if a 1-token completion ping succeeds.
	_, err := g.send(ctx, http.MethodGet, "/models", nil)
	if err == nil {
		return nil
	}
	if g.kind == KindOpenAICompat {
		var he *HTTPError
		if errors.As(err, &he) && he.StatusCode == http.StatusNotFound {
			ping := Request{
				Messages:  []Message{{Role: "user", Content: "ping"}},
				Schema:    json.RawMessage(`{"type":"object","properties":{"ok":{"type":"boolean"}},"required":["ok"],"additionalProperties":false}`),
				MaxTokens: 1,
			}
			if _, pingErr := g.completeOpenAI(ctx, ping, time.Now()); pingErr == nil {
				return nil
			} else {
				return fmt.Errorf("providers: openai_compat readiness ping failed: %w", pingErr)
			}
		}
	}
	return err
}
