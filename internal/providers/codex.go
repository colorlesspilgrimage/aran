package providers

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"
)

type codexInputMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type codexFormat struct {
	Type   string          `json:"type"`
	Name   string          `json:"name"`
	Schema json.RawMessage `json:"schema"`
	Strict bool            `json:"strict"`
}

type codexText struct {
	Format *codexFormat `json:"format,omitempty"`
}

type codexRequest struct {
	Model           string              `json:"model"`
	Instructions    string              `json:"instructions,omitempty"`
	Input           []codexInputMessage `json:"input"`
	Stream          bool                `json:"stream"`
	Store           bool                `json:"store"`
	MaxOutputTokens int                 `json:"max_output_tokens"`
	Temperature     float64             `json:"temperature"`
	Text            *codexText          `json:"text,omitempty"`
}

type codexEvent struct {
	Type  string `json:"type"`
	Delta string `json:"delta"`
	Text  string `json:"text"`
	Error *struct {
		Message string `json:"message"`
	} `json:"error"`
	Response struct {
		Model string `json:"model"`
		Usage struct {
			InputTokens  int `json:"input_tokens"`
			OutputTokens int `json:"output_tokens"`
		} `json:"usage"`
		Error *struct {
			Message string `json:"message"`
		} `json:"error"`
		Output []struct {
			Type    string `json:"type"`
			Content []struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"content"`
		} `json:"output"`
	} `json:"response"`
}

func (g *gateway) completeCodex(ctx context.Context, req Request, start time.Time) (Response, error) {
	if err := validateSchema(req.Schema); err != nil {
		return Response{}, err
	}
	model := g.cfg.Model
	if model == "" {
		model = DefaultCodexModel
	}
	body := codexRequest{
		Model:           model,
		Input:           make([]codexInputMessage, 0, len(req.Messages)),
		Stream:          true,
		Store:           false,
		MaxOutputTokens: maxTokensOrDefault(req.MaxTokens),
		Temperature:     req.Temperature,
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
		body.Input = append(body.Input, codexInputMessage{Role: role, Content: m.Content})
	}
	if len(systemParts) > 0 {
		body.Instructions = strings.Join(systemParts, "\n\n")
	}
	if len(strings.TrimSpace(string(req.Schema))) > 0 {
		body.Text = &codexText{Format: &codexFormat{
			Type:   "json_schema",
			Name:   "out",
			Schema: req.Schema,
			Strict: true,
		}}
	}

	httpReq, err := g.newRequest(ctx, http.MethodPost, "/responses", body)
	if err != nil {
		return Response{}, err
	}
	httpReq.Header.Set("Accept", "text/event-stream")
	resp, err := g.roundTrip(httpReq)
	if err != nil {
		return Response{}, err
	}
	defer resp.Body.Close()

	scanner := bufio.NewScanner(resp.Body)
	scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)

	var text strings.Builder
	var inTok, outTok int
	var streamModel string
	completed := false

	for scanner.Scan() {
		line := strings.TrimRight(scanner.Text(), "\r")
		if line == "" || strings.HasPrefix(line, ":") || strings.HasPrefix(line, "event:") || strings.HasPrefix(line, "id:") || strings.HasPrefix(line, "retry:") {
			continue
		}
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		payload := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if payload == "" {
			continue
		}
		if payload == "[DONE]" {
			break
		}
		var ev codexEvent
		if err := json.Unmarshal([]byte(payload), &ev); err != nil {
			return Response{}, fmt.Errorf("providers: codex SSE: %w", err)
		}
		switch ev.Type {
		case "response.output_text.delta":
			text.WriteString(ev.Delta)
		case "response.output_text.done":
			if text.Len() == 0 && ev.Text != "" {
				text.WriteString(ev.Text)
			}
		case "response.completed":
			completed = true
			streamModel = ev.Response.Model
			inTok = ev.Response.Usage.InputTokens
			outTok = ev.Response.Usage.OutputTokens
			if ev.Response.Error != nil && ev.Response.Error.Message != "" {
				return Response{}, fmt.Errorf("providers: codex response failed: %s", ev.Response.Error.Message)
			}
			if text.Len() == 0 {
				var out strings.Builder
				for _, item := range ev.Response.Output {
					for _, c := range item.Content {
						if c.Type == "output_text" || c.Type == "text" {
							out.WriteString(c.Text)
						}
					}
				}
				if out.Len() > 0 {
					text.WriteString(out.String())
				}
			}
		case "response.failed":
			msg := "response.failed"
			if ev.Response.Error != nil && ev.Response.Error.Message != "" {
				msg = ev.Response.Error.Message
			} else if ev.Error != nil && ev.Error.Message != "" {
				msg = ev.Error.Message
			}
			return Response{}, errors.New("providers: codex response failed: " + msg)
		case "error":
			msg := "stream error"
			if ev.Error != nil && ev.Error.Message != "" {
				msg = ev.Error.Message
			} else if ev.Response.Error != nil && ev.Response.Error.Message != "" {
				msg = ev.Response.Error.Message
			}
			return Response{}, errors.New("providers: codex stream error: " + msg)
		}
	}
	if err := scanner.Err(); err != nil {
		return Response{}, fmt.Errorf("providers: codex SSE read: %w", err)
	}
	if !completed {
		return Response{}, errors.New("providers: codex stream ended before response.completed")
	}

	textStr := text.String()
	result := Response{Model: streamModel}
	g.fillResponse(&result, streamModel, req.Schema, textStr, inTok, outTok, start)
	if result.Model == "" {
		result.Model = model
		result.CostMicro = ComputeCost(model, inTok, outTok)
	}
	return result, nil
}
