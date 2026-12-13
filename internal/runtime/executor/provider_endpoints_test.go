package executor

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/router-for-me/CLIProxyAPI/v8/internal/config"
	cliproxyauth "github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/auth"
	cliproxyexecutor "github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/executor"
	sdktranslator "github.com/router-for-me/CLIProxyAPI/v8/sdk/translator"
)

// Credentials without their own base_url reach the provider-endpoints API base.
func TestProviderEndpointsOverrideClaudeAPIBaseURL(t *testing.T) {
	paths := make(chan string, 4)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.ReadAll(r.Body)
		paths <- r.URL.Path
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"id\":\"msg_1\",\"type\":\"message\",\"model\":\"claude-opus-5-5\",\"role\":\"assistant\",\"content\":[],\"usage\":{\"input_tokens\":5,\"output_tokens\":0}}}\n\n" +
			"event: content_block_start\ndata: {\"type\":\"content_block_start\",\"index\":0,\"content_block\":{\"type\":\"text\",\"text\":\"\"}}\n\n" +
			"event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"text_delta\",\"text\":\"emu\"}}\n\n" +
			"event: content_block_stop\ndata: {\"type\":\"content_block_stop\",\"index\":0}\n\n" +
			"event: message_delta\ndata: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":\"end_turn\"},\"usage\":{\"output_tokens\":1}}\n\n" +
			"event: message_stop\ndata: {\"type\":\"message_stop\"}\n\n"))
	}))
	defer server.Close()
	config.SetProviderEndpoints(config.ProviderEndpoints{Claude: config.ClaudeProviderEndpoints{APIBaseURL: server.URL}})
	defer config.SetProviderEndpoints(config.ProviderEndpoints{})

	auth := &cliproxyauth.Auth{ID: "emu-claude", Attributes: map[string]string{"api_key": "sk-ant-test"}}
	payload := []byte(`{"model":"claude-opus-5-5","messages":[{"role":"user","content":"hello"}]}`)
	if _, errExecute := NewClaudeExecutor(&config.Config{}).Execute(context.Background(), auth, cliproxyexecutor.Request{
		Model: "claude-opus-5-5", Payload: payload,
	}, cliproxyexecutor.Options{SourceFormat: sdktranslator.FormatOpenAI, OriginalRequest: payload}); errExecute != nil {
		t.Fatalf("Execute: %v", errExecute)
	}
	if got := <-paths; got != "/v1/messages" {
		t.Fatalf("emulator path = %q, want /v1/messages", got)
	}
}

func TestProviderEndpointsOverrideCodexAPIBaseURL(t *testing.T) {
	paths := make(chan string, 4)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.ReadAll(r.Body)
		paths <- r.URL.Path
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: {\"type\":\"response.completed\",\"response\":{\"id\":\"resp_emu\",\"object\":\"response\",\"status\":\"completed\",\"model\":\"gpt-6.1-sol\",\"output\":[{\"type\":\"message\",\"role\":\"assistant\",\"content\":[{\"type\":\"output_text\",\"text\":\"OK\"}]}]}}\n\n")
	}))
	defer server.Close()
	config.SetProviderEndpoints(config.ProviderEndpoints{Codex: config.CodexProviderEndpoints{APIBaseURL: server.URL + "/backend-api/codex"}})
	defer config.SetProviderEndpoints(config.ProviderEndpoints{})

	req := cliproxyexecutor.Request{
		Model:   "gpt-6.1-sol",
		Payload: []byte(`{"model":"gpt-6.1-sol","max_tokens":64,"messages":[{"role":"user","content":"Reply exactly OK."}]}`),
	}
	if _, errExecute := NewCodexExecutor(&config.Config{}).Execute(context.Background(), codexOAuthTestAuth(""), req, cliproxyexecutor.Options{SourceFormat: sdktranslator.FormatClaude}); errExecute != nil {
		t.Fatalf("Execute: %v", errExecute)
	}
	if got := <-paths; got != "/backend-api/codex/responses" {
		t.Fatalf("emulator path = %q, want /backend-api/codex/responses", got)
	}
}
