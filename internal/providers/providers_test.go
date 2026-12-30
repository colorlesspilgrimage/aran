package providers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func newTestGateway(t *testing.T, cfg Config, ts *httptest.Server) *gateway {
	t.Helper()
	if cfg.BaseURL == "" {
		cfg.BaseURL = ts.URL
	}
	gw, err := New(cfg)
	if err != nil {
		t.Fatalf("New(%s): %v", cfg.Kind, err)
	}
	g := gw.(*gateway)
	g.client = ts.Client()
	return g
}

func readBody(t *testing.T, r *http.Request) map[string]any {
	t.Helper()
	data, err := io.ReadAll(r.Body)
	if err != nil {
		t.Fatalf("read request body: %v", err)
	}
	var m map[string]any
	if err := json.Unmarshal(data, &m); err != nil {
		t.Fatalf("decode request body %q: %v", string(data), err)
	}
	return m
}

func TestOpenAIComplete(t *testing.T) {
	var path, auth string
	var body map[string]any
	ts := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path = r.URL.Path
		auth = r.Header.Get("Authorization")
		body = readBody(t, r)
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"model":"gpt-4o-mini","choices":[{"message":{"content":"{\"answer\":42}"}}],"usage":{"prompt_tokens":100,"completion_tokens":50}}`)
	}))
	defer ts.Close()

	schema := json.RawMessage(`{"type":"object","properties":{"answer":{"type":"integer"}},"required":["answer"],"additionalProperties":false}`)
	g := newTestGateway(t, Config{Kind: KindOpenAI, BaseURL: ts.URL + "/v1", Model: "gpt-4o-mini", APIKey: "sk-test"}, ts)
	resp, err := g.Complete(context.Background(), Request{
		System:      "be terse",
		Messages:    []Message{{Role: "user", Content: "hi"}},
		Schema:      schema,
		MaxTokens:   64,
		Temperature: 0.2,
	})
	if err != nil {
		t.Fatalf("Complete: %v", err)
	}
	if path != "/v1/chat/completions" {
		t.Errorf("path = %q", path)
	}
	if auth != "Bearer sk-test" {
		t.Errorf("Authorization = %q", auth)
	}
	if body["model"] != "gpt-4o-mini" {
		t.Errorf("model = %v", body["model"])
	}
	msgs, _ := body["messages"].([]any)
	if len(msgs) != 2 {
		t.Fatalf("messages len = %d", len(msgs))
	}
	if m0, _ := msgs[0].(map[string]any); m0["role"] != "system" || m0["content"] != "be terse" {
		t.Errorf("first message = %v", msgs[0])
	}
	if m1, _ := msgs[1].(map[string]any); m1["role"] != "user" || m1["content"] != "hi" {
		t.Errorf("second message = %v", msgs[1])
	}
	if body["max_tokens"] != float64(64) {
		t.Errorf("max_tokens = %v", body["max_tokens"])
	}
	if body["temperature"] != float64(0.2) {
		t.Errorf("temperature = %v", body["temperature"])
	}
	rf, _ := body["response_format"].(map[string]any)
	if rf["type"] != "json_schema" {
		t.Fatalf("response_format = %v", body["response_format"])
	}
	js, _ := rf["json_schema"].(map[string]any)
	if js["name"] != "out" || js["strict"] != true {
		t.Errorf("json_schema = %v", js)
	}
	if _, ok := js["schema"]; !ok {
		t.Errorf("json_schema missing schema: %v", js)
	}
	if resp.Text != `{"answer":42}` {
		t.Errorf("Text = %q", resp.Text)
	}
	if string(resp.JSON) != `{"answer":42}` {
		t.Errorf("JSON = %s", resp.JSON)
	}
	if resp.Provider != KindOpenAI || resp.Model != "gpt-4o-mini" {
		t.Errorf("provider/model = %s/%s", resp.Provider, resp.Model)
	}
	if resp.InputTokens != 100 || resp.OutputTokens != 50 {
		t.Errorf("tokens = %d/%d", resp.InputTokens, resp.OutputTokens)
	}
	if want := ComputeCost("gpt-4o-mini", 100, 50); resp.CostMicro != want {
		t.Errorf("cost = %d, want %d", resp.CostMicro, want)
	}
}

func TestOpenAICompatHTTPWithoutSchema(t *testing.T) {
	var path, auth string
	var body map[string]any
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path = r.URL.Path
		auth = r.Header.Get("Authorization")
		body = readBody(t, r)
		fmt.Fprint(w, `{"choices":[{"message":{"content":"hello"}}],"usage":{"prompt_tokens":3,"completion_tokens":2}}`)
	}))
	defer ts.Close()

	// No TLS client swap: exercises the SSRF client end-to-end on loopback.
	gw, err := New(Config{Kind: KindOpenAICompat, BaseURL: ts.URL + "/v1", Model: "llama3", APIKey: "local-key"})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	resp, err := gw.Complete(context.Background(), Request{
		Messages:  []Message{{Role: "user", Content: "hi"}},
		MaxTokens: 8,
	})
	if err != nil {
		t.Fatalf("Complete: %v", err)
	}
	if path != "/v1/chat/completions" {
		t.Errorf("path = %q", path)
	}
	if auth != "Bearer local-key" {
		t.Errorf("Authorization = %q", auth)
	}
	if _, ok := body["response_format"]; ok {
		t.Errorf("response_format should be absent without schema: %v", body["response_format"])
	}
	if resp.Text != "hello" || resp.JSON != nil {
		t.Errorf("resp = %+v", resp)
	}
	if resp.Provider != KindOpenAICompat || resp.Model != "llama3" {
		t.Errorf("provider/model = %s/%s", resp.Provider, resp.Model)
	}
}

func TestAnthropicCompleteToolUse(t *testing.T) {
	var path string
	var hdr http.Header
	var body map[string]any
	ts := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path = r.URL.Path
		hdr = r.Header.Clone()
		body = readBody(t, r)
		fmt.Fprint(w, `{"model":"claude-sonnet-4-5","content":[{"type":"text","text":"thinking"},{"type":"tool_use","id":"tu_1","name":"out","input":{"verdict":"pay"}}],"usage":{"input_tokens":12,"output_tokens":7}}`)
	}))
	defer ts.Close()

	schema := json.RawMessage(`{"type":"object","properties":{"verdict":{"type":"string"}},"required":["verdict"],"additionalProperties":false}`)
	g := newTestGateway(t, Config{Kind: KindAnthropic, BaseURL: ts.URL, Model: "claude-sonnet-4-5", APIKey: "anth-key"}, ts)
	resp, err := g.Complete(context.Background(), Request{
		System:      "top system",
		Messages:    []Message{{Role: "system", Content: "inline system"}, {Role: "user", Content: "classify"}},
		Schema:      schema,
		MaxTokens:   128,
		Temperature: 0.1,
	})
	if err != nil {
		t.Fatalf("Complete: %v", err)
	}
	if path != "/v1/messages" {
		t.Errorf("path = %q", path)
	}
	if hdr.Get("x-api-key") != "anth-key" {
		t.Errorf("x-api-key = %q", hdr.Get("x-api-key"))
	}
	if hdr.Get("anthropic-version") != "2023-06-01" {
		t.Errorf("anthropic-version = %q", hdr.Get("anthropic-version"))
	}
	if hdr.Get("Authorization") != "" {
		t.Errorf("unexpected Authorization header %q", hdr.Get("Authorization"))
	}
	if body["system"] != "top system\n\ninline system" {
		t.Errorf("system = %v", body["system"])
	}
	if body["max_tokens"] != float64(128) || body["temperature"] != float64(0.1) {
		t.Errorf("max_tokens/temperature = %v/%v", body["max_tokens"], body["temperature"])
	}
	msgs, _ := body["messages"].([]any)
	if len(msgs) != 1 {
		t.Fatalf("messages = %v", body["messages"])
	}
	if m, _ := msgs[0].(map[string]any); m["role"] != "user" || m["content"] != "classify" {
		t.Errorf("message = %v", msgs[0])
	}
	tools, _ := body["tools"].([]any)
	if len(tools) != 1 {
		t.Fatalf("tools = %v", body["tools"])
	}
	tool, _ := tools[0].(map[string]any)
	if tool["name"] != "out" {
		t.Errorf("tool name = %v", tool["name"])
	}
	if _, ok := tool["input_schema"]; !ok {
		t.Errorf("tool missing input_schema: %v", tool)
	}
	tc, _ := body["tool_choice"].(map[string]any)
	if tc["type"] != "tool" || tc["name"] != "out" {
		t.Errorf("tool_choice = %v", body["tool_choice"])
	}
	if resp.Text != "thinking" {
		t.Errorf("Text = %q", resp.Text)
	}
	if string(resp.JSON) != `{"verdict":"pay"}` {
		t.Errorf("JSON = %s", resp.JSON)
	}
	if resp.InputTokens != 12 || resp.OutputTokens != 7 {
		t.Errorf("tokens = %d/%d", resp.InputTokens, resp.OutputTokens)
	}
	if resp.Provider != KindAnthropic || resp.Model != "claude-sonnet-4-5" {
		t.Errorf("provider/model = %s/%s", resp.Provider, resp.Model)
	}
}

func TestClaudeOAuthWire(t *testing.T) {
	var path string
	var hdr http.Header
	var body map[string]any
	ts := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path = r.URL.Path
		hdr = r.Header.Clone()
		body = readBody(t, r)
		fmt.Fprint(w, `{"model":"claude-sonnet-4-5","content":[{"type":"tool_use","name":"out","input":{"ok":true}}],"usage":{"input_tokens":20,"output_tokens":5}}`)
	}))
	defer ts.Close()

	g := newTestGateway(t, Config{Kind: KindClaudeOAuth, BaseURL: ts.URL, Model: "claude-sonnet-4-5", AccessToken: "claude-tok"}, ts)
	resp, err := g.Complete(context.Background(), Request{
		System:   "system prompt",
		Messages: []Message{{Role: "user", Content: "go"}},
		Schema:   json.RawMessage(`{"type":"object"}`),
	})
	if err != nil {
		t.Fatalf("Complete: %v", err)
	}
	if path != "/v1/messages" {
		t.Errorf("path = %q", path)
	}
	if hdr.Get("Authorization") != "Bearer claude-tok" {
		t.Errorf("Authorization = %q", hdr.Get("Authorization"))
	}
	if hdr.Get("anthropic-beta") != "oauth-2025-04-20" {
		t.Errorf("anthropic-beta = %q", hdr.Get("anthropic-beta"))
	}
	if hdr.Get("User-Agent") != "claude-cli/1.0" {
		t.Errorf("User-Agent = %q", hdr.Get("User-Agent"))
	}
	if hdr.Get("anthropic-version") != "2023-06-01" {
		t.Errorf("anthropic-version = %q", hdr.Get("anthropic-version"))
	}
	if hdr.Get("x-api-key") != "" {
		t.Errorf("unexpected x-api-key %q", hdr.Get("x-api-key"))
	}
	if body["system"] != "system prompt" {
		t.Errorf("system = %v", body["system"])
	}
	if _, ok := body["tools"]; !ok {
		t.Errorf("missing tools: %v", body)
	}
	if string(resp.JSON) != `{"ok":true}` {
		t.Errorf("JSON = %s", resp.JSON)
	}
}

func TestCodexOAuthSSE(t *testing.T) {
	var path string
	var hdr http.Header
	var body map[string]any
	ts := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path = r.URL.Path
		hdr = r.Header.Clone()
		body = readBody(t, r)
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "event: response.output_text.delta\n")
		fmt.Fprint(w, `data: {"type":"response.output_text.delta","delta":"{\"ok\":"}`+"\n\n")
		fmt.Fprint(w, "event: response.output_text.delta\n")
		fmt.Fprint(w, `data: {"type":"response.output_text.delta","delta":"true}"}`+"\n\n")
		fmt.Fprint(w, "event: response.completed\n")
		fmt.Fprint(w, `data: {"type":"response.completed","response":{"model":"gpt-5-codex","usage":{"input_tokens":11,"output_tokens":4}}}`+"\n\n")
	}))
	defer ts.Close()

	schema := json.RawMessage(`{"type":"object","properties":{"ok":{"type":"boolean"}},"required":["ok"],"additionalProperties":false}`)
	g := newTestGateway(t, Config{Kind: KindCodexOAuth, BaseURL: ts.URL, AccessToken: "codex-tok", AccountID: "acct-123"}, ts)
	resp, err := g.Complete(context.Background(), Request{
		System:      "be helpful",
		Messages:    []Message{{Role: "user", Content: "say ok"}},
		Schema:      schema,
		MaxTokens:   256,
		Temperature: 0.3,
	})
	if err != nil {
		t.Fatalf("Complete: %v", err)
	}
	if path != "/responses" {
		t.Errorf("path = %q", path)
	}
	if hdr.Get("Authorization") != "Bearer codex-tok" {
		t.Errorf("Authorization = %q", hdr.Get("Authorization"))
	}
	if hdr.Get("ChatGPT-Account-ID") != "acct-123" {
		t.Errorf("ChatGPT-Account-ID = %q", hdr.Get("ChatGPT-Account-ID"))
	}
	if hdr.Get("originator") != "codex_cli_rs" {
		t.Errorf("originator = %q", hdr.Get("originator"))
	}
	if hdr.Get("Accept") != "text/event-stream" {
		t.Errorf("Accept = %q", hdr.Get("Accept"))
	}
	if body["model"] != "gpt-5-codex" {
		t.Errorf("model = %v (default expected)", body["model"])
	}
	if body["stream"] != true {
		t.Errorf("stream = %v", body["stream"])
	}
	if body["instructions"] != "be helpful" {
		t.Errorf("instructions = %v", body["instructions"])
	}
	input, _ := body["input"].([]any)
	if len(input) != 1 {
		t.Fatalf("input = %v", body["input"])
	}
	if m, _ := input[0].(map[string]any); m["role"] != "user" || m["content"] != "say ok" {
		t.Errorf("input[0] = %v", input[0])
	}
	if _, ok := body["text"]; !ok {
		t.Errorf("missing structured text format: %v", body)
	}
	if resp.Text != `{"ok":true}` {
		t.Errorf("Text = %q", resp.Text)
	}
	if string(resp.JSON) != `{"ok":true}` {
		t.Errorf("JSON = %s", resp.JSON)
	}
	if resp.InputTokens != 11 || resp.OutputTokens != 4 {
		t.Errorf("tokens = %d/%d", resp.InputTokens, resp.OutputTokens)
	}
	if resp.Model != "gpt-5-codex" || resp.Provider != KindCodexOAuth {
		t.Errorf("provider/model = %s/%s", resp.Provider, resp.Model)
	}
	if resp.CostMicro != ComputeCost("gpt-5-codex", 11, 4) {
		t.Errorf("cost = %d", resp.CostMicro)
	}
}

func TestCodexSSEErrorEvent(t *testing.T) {
	ts := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `data: {"type":"error","error":{"message":"bad token"}}`+"\n\n")
	}))
	defer ts.Close()
	g := newTestGateway(t, Config{Kind: KindCodexOAuth, BaseURL: ts.URL, AccessToken: "x"}, ts)
	_, err := g.Complete(context.Background(), Request{Messages: []Message{{Role: "user", Content: "hi"}}})
	if err == nil || !strings.Contains(err.Error(), "bad token") {
		t.Fatalf("expected stream error, got %v", err)
	}
	if strings.Contains(err.Error(), "Bearer") || strings.Contains(err.Error(), " x") {
		t.Errorf("error leaked auth material: %v", err)
	}
}

func TestReadyOpenAIEndToEndCompat(t *testing.T) {
	var modelsPath string
	var modelsAuth string
	var pingBody map[string]any
	chatCalled := false
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/models":
			modelsPath = r.URL.Path
			modelsAuth = r.Header.Get("Authorization")
			w.WriteHeader(http.StatusNotFound)
			fmt.Fprint(w, `{"error":"no models"}`)
		case "/chat/completions":
			chatCalled = true
			pingBody = readBody(t, r)
			fmt.Fprint(w, `{"choices":[{"message":{"content":"{\"ok\":true}"}}],"usage":{"prompt_tokens":1,"completion_tokens":1}}`)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer ts.Close()

	gw, err := New(Config{Kind: KindOpenAICompat, BaseURL: ts.URL, Model: "local", APIKey: "k"})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if err := gw.Ready(context.Background()); err != nil {
		t.Fatalf("Ready: %v", err)
	}
	if modelsPath != "/models" || modelsAuth != "Bearer k" {
		t.Errorf("models probe path/auth = %q/%q", modelsPath, modelsAuth)
	}
	if !chatCalled {
		t.Fatal("expected completion ping after /models 404")
	}
	if pingBody["max_tokens"] != float64(1) {
		t.Errorf("ping max_tokens = %v", pingBody["max_tokens"])
	}
	if _, ok := pingBody["response_format"]; !ok {
		t.Errorf("ping missing response_format: %v", pingBody)
	}
}

func TestReadyCompatFailureCases(t *testing.T) {
	t.Run("models 500", func(t *testing.T) {
		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusInternalServerError)
		}))
		defer ts.Close()
		gw, err := New(Config{Kind: KindOpenAICompat, BaseURL: ts.URL, Model: "local"})
		if err != nil {
			t.Fatal(err)
		}
		if err := gw.Ready(context.Background()); err == nil {
			t.Fatal("expected readiness error")
		}
	})
	t.Run("models 404 and ping fails", func(t *testing.T) {
		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusNotFound)
		}))
		defer ts.Close()
		gw, err := New(Config{Kind: KindOpenAICompat, BaseURL: ts.URL, Model: "local"})
		if err != nil {
			t.Fatal(err)
		}
		if err := gw.Ready(context.Background()); err == nil {
			t.Fatal("expected readiness error")
		}
	})
	t.Run("models ok no ping", func(t *testing.T) {
		chatCalled := false
		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/chat/completions" {
				chatCalled = true
			}
			fmt.Fprint(w, `{"data":[]}`)
		}))
		defer ts.Close()
		gw, err := New(Config{Kind: KindOpenAICompat, BaseURL: ts.URL, Model: "local"})
		if err != nil {
			t.Fatal(err)
		}
		if err := gw.Ready(context.Background()); err != nil {
			t.Fatalf("Ready: %v", err)
		}
		if chatCalled {
			t.Errorf("unexpected ping when /models succeeded")
		}
	})
}

func TestReadyHeadersForAllKinds(t *testing.T) {
	cases := []struct {
		name      string
		cfg       Config
		wantPath  string
		checkAuth func(t *testing.T, h http.Header)
	}{
		{
			name:     "openai",
			cfg:      Config{Kind: KindOpenAI, Model: "m", APIKey: "sk-r"},
			wantPath: "/v1/models",
			checkAuth: func(t *testing.T, h http.Header) {
				if h.Get("Authorization") != "Bearer sk-r" {
					t.Errorf("Authorization = %q", h.Get("Authorization"))
				}
			},
		},
		{
			name:     "anthropic",
			cfg:      Config{Kind: KindAnthropic, Model: "m", APIKey: "an-r"},
			wantPath: "/models",
			checkAuth: func(t *testing.T, h http.Header) {
				if h.Get("x-api-key") != "an-r" || h.Get("anthropic-version") != "2023-06-01" {
					t.Errorf("headers = %v", h)
				}
			},
		},
		{
			name:     "claude_oauth",
			cfg:      Config{Kind: KindClaudeOAuth, Model: "m", AccessToken: "at-r"},
			wantPath: "/models",
			checkAuth: func(t *testing.T, h http.Header) {
				if h.Get("Authorization") != "Bearer at-r" || h.Get("anthropic-beta") != "oauth-2025-04-20" || h.Get("User-Agent") != "claude-cli/1.0" {
					t.Errorf("headers = %v", h)
				}
			},
		},
		{
			name:     "codex_oauth",
			cfg:      Config{Kind: KindCodexOAuth, Model: "m", AccessToken: "ct-r", AccountID: "acct-r"},
			wantPath: "/models",
			checkAuth: func(t *testing.T, h http.Header) {
				if h.Get("Authorization") != "Bearer ct-r" || h.Get("ChatGPT-Account-ID") != "acct-r" || h.Get("originator") != "codex_cli_rs" {
					t.Errorf("headers = %v", h)
				}
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var gotPath string
			var gotHdr http.Header
			ts := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				gotPath = r.URL.Path
				gotHdr = r.Header.Clone()
				fmt.Fprint(w, `{"data":[{"id":"m"}]}`)
			}))
			defer ts.Close()
			cfg := tc.cfg
			if cfg.Kind == KindOpenAI {
				cfg.BaseURL = ts.URL + "/v1"
			} else {
				cfg.BaseURL = ts.URL
			}
			g := newTestGateway(t, cfg, ts)
			if err := g.Ready(context.Background()); err != nil {
				t.Fatalf("Ready: %v", err)
			}
			if gotPath != tc.wantPath {
				t.Errorf("path = %q, want %q", gotPath, tc.wantPath)
			}
			tc.checkAuth(t, gotHdr)
		})
	}
}

func TestReadyNon2xxIsHTTPError(t *testing.T) {
	ts := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		fmt.Fprint(w, `{"error":{"message":"invalid key"}}`)
	}))
	defer ts.Close()
	g := newTestGateway(t, Config{Kind: KindOpenAI, BaseURL: ts.URL + "/v1", Model: "m", APIKey: "bad"}, ts)
	err := g.Ready(context.Background())
	if err == nil {
		t.Fatal("expected error")
	}
	var he *HTTPError
	if !errors.As(err, &he) || he.StatusCode != http.StatusUnauthorized {
		t.Fatalf("err = %v, want HTTPError 401", err)
	}
	if strings.Contains(err.Error(), "Bearer") || strings.Contains(err.Error(), "bad") {
		t.Errorf("error leaked key: %v", err)
	}
}

func TestExtractJSON(t *testing.T) {
	if got := extractJSON("  {\"a\":1} "); string(got) != `{"a":1}` {
		t.Errorf("plain = %q", got)
	}
	if got := extractJSON("```json\n{\"a\":1}\n```"); string(got) != `{"a":1}` {
		t.Errorf("fenced = %q", got)
	}
	if got := extractJSON("not json"); got != nil {
		t.Errorf("invalid = %q, want nil", got)
	}
}
