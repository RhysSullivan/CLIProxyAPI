package codex

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/MoeForge/moego/base64"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/config"
)

func TestCodexAuthURLDefaultsWithoutProviderEndpoints(t *testing.T) {
	config.SetProviderEndpoints(config.ProviderEndpoints{})
	authURL, err := NewCodexAuth(nil).GenerateAuthURL("state", &PKCECodes{CodeVerifier: "v", CodeChallenge: "c"})
	if err != nil {
		t.Fatalf("GenerateAuthURL: %v", err)
	}
	if !strings.HasPrefix(authURL, "https://auth.openai.com/oauth/authorize?") {
		t.Fatalf("auth URL = %q, want built-in auth.openai.com authorize URL", authURL)
	}
}

func TestProviderEndpointsOverrideCodexTokenExchange(t *testing.T) {
	header := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"none","typ":"JWT"}`))
	claims := base64.RawURLEncoding.EncodeToString([]byte(`{"email":"emu@example.test","https://api.openai.com/auth":{"chatgpt_account_id":"acct-emu","chatgpt_plan_type":"pro"}}`))
	idToken := header + "." + claims + ".sig"

	var gotPath, gotGrant string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		_ = r.ParseForm()
		gotGrant = r.PostForm.Get("grant_type")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"access_token":"emu-access","refresh_token":"emu-refresh","id_token":"` + idToken + `","token_type":"bearer","expires_in":3600}`))
	}))
	defer server.Close()

	config.SetProviderEndpoints(config.ProviderEndpoints{Codex: config.CodexProviderEndpoints{
		AuthURL:  server.URL + "/oauth/authorize",
		TokenURL: server.URL + "/oauth/token",
	}})
	defer config.SetProviderEndpoints(config.ProviderEndpoints{})

	auth := NewCodexAuth(nil)
	pkce := &PKCECodes{CodeVerifier: "verifier", CodeChallenge: "challenge"}
	authURL, err := auth.GenerateAuthURL("state", pkce)
	if err != nil {
		t.Fatalf("GenerateAuthURL: %v", err)
	}
	if !strings.HasPrefix(authURL, server.URL+"/oauth/authorize?") {
		t.Fatalf("auth URL = %q, want emulator authorize URL", authURL)
	}
	bundle, err := auth.ExchangeCodeForTokens(context.Background(), "code", pkce)
	if err != nil {
		t.Fatalf("ExchangeCodeForTokens: %v", err)
	}
	if gotPath != "/oauth/token" || gotGrant != "authorization_code" {
		t.Fatalf("emulator saw path %q grant %q", gotPath, gotGrant)
	}
	if bundle.TokenData.AccessToken != "emu-access" || bundle.TokenData.AccountID != "acct-emu" || bundle.TokenData.Email != "emu@example.test" {
		t.Fatalf("unexpected exchange result: %+v", bundle.TokenData)
	}
}
