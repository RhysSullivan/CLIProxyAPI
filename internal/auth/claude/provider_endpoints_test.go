package claude

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/router-for-me/CLIProxyAPI/v8/internal/config"
)

func TestGenerateAuthURLDefaultsWithoutProviderEndpoints(t *testing.T) {
	config.SetProviderEndpoints(config.ProviderEndpoints{})
	authURL, _, err := NewClaudeAuth(nil).GenerateAuthURL("state", &PKCECodes{CodeVerifier: "v", CodeChallenge: "c"})
	if err != nil {
		t.Fatalf("GenerateAuthURL: %v", err)
	}
	if !strings.HasPrefix(authURL, "https://claude.ai/oauth/authorize?") {
		t.Fatalf("auth URL = %q, want built-in claude.ai authorize URL", authURL)
	}
}

// TestProviderEndpointsOverrideClaudeOAuthOverHTTP drives a code exchange and a
// refresh through the real (uTLS) client against a plain-HTTP emulator.
func TestProviderEndpointsOverrideClaudeOAuthOverHTTP(t *testing.T) {
	resetClaudeRefreshState()
	defer resetClaudeRefreshState()

	var mu sync.Mutex
	var paths []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		paths = append(paths, r.Method+" "+r.URL.Path)
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/emu/token", "/emu/refresh":
			_, _ = w.Write([]byte(`{"access_token":"emu-access","refresh_token":"emu-refresh","token_type":"bearer","expires_in":3600,"organization":{"uuid":"org-1","name":"Emu Org"},"account":{"uuid":"acct-1","email_address":"emu@example.test"}}`))
		case "/emu/profile":
			if r.Header.Get("Authorization") != "Bearer emu-access" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			_, _ = w.Write([]byte(`{"account":{"uuid":"acct-1","email":"emu@example.test"},"organization":{"uuid":"org-1","name":"Emu Org","organization_type":"claude_max","rate_limit_tier":"default_claude_max_20x"}}`))
		case "/emu/roles":
			_, _ = w.Write([]byte(`{}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()

	config.SetProviderEndpoints(config.ProviderEndpoints{Claude: config.ClaudeProviderEndpoints{
		AuthURL:         server.URL + "/emu/authorize",
		TokenURL:        server.URL + "/emu/token",
		RefreshTokenURL: server.URL + "/emu/refresh",
		ProfileURL:      server.URL + "/emu/profile",
		RolesURL:        server.URL + "/emu/roles",
	}})
	defer config.SetProviderEndpoints(config.ProviderEndpoints{})

	auth := NewClaudeAuth(nil)
	pkce := &PKCECodes{CodeVerifier: "verifier", CodeChallenge: "challenge"}
	authURL, _, err := auth.GenerateAuthURL("state", pkce)
	if err != nil {
		t.Fatalf("GenerateAuthURL: %v", err)
	}
	if !strings.HasPrefix(authURL, server.URL+"/emu/authorize?") {
		t.Fatalf("auth URL = %q, want emulator authorize URL", authURL)
	}

	bundle, err := auth.ExchangeCodeForTokens(context.Background(), "code#state", "state", pkce)
	if err != nil {
		t.Fatalf("ExchangeCodeForTokens: %v", err)
	}
	if bundle.TokenData.AccessToken != "emu-access" || bundle.TokenData.Email != "emu@example.test" || !bundle.TokenData.ProfileResolved {
		t.Fatalf("unexpected exchange result: %+v", bundle.TokenData)
	}

	refreshed, err := auth.RefreshTokens(context.Background(), "old-refresh")
	if err != nil {
		t.Fatalf("RefreshTokens: %v", err)
	}
	if refreshed.RefreshToken != "emu-refresh" {
		t.Fatalf("refresh token = %q, want emu-refresh", refreshed.RefreshToken)
	}

	mu.Lock()
	defer mu.Unlock()
	joined := strings.Join(paths, ",")
	for _, want := range []string{"POST /emu/token", "GET /emu/profile", "GET /emu/roles", "POST /emu/refresh"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("emulator saw %q, missing %q", joined, want)
		}
	}
}
