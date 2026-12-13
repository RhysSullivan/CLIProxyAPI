package antigravity

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/router-for-me/CLIProxyAPI/v8/internal/config"
)

func TestProviderEndpointsOverrideAntigravityGoogleOAuth(t *testing.T) {
	config.SetProviderEndpoints(config.ProviderEndpoints{})
	if got := NewAntigravityAuth(nil, nil).BuildAuthURL("s", ""); !strings.HasPrefix(got, AuthEndpoint+"?") {
		t.Fatalf("default auth URL = %q", got)
	}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/oauth2/token":
			_, _ = w.Write([]byte(`{"access_token":"emu-access","refresh_token":"emu-refresh","expires_in":3600,"token_type":"Bearer"}`))
		case "/oauth2/v2/userinfo":
			_, _ = w.Write([]byte(`{"id":"1","email":"emu@example.test"}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()
	config.SetProviderEndpoints(config.ProviderEndpoints{Antigravity: config.AntigravityProviderEndpoints{
		AuthURL:     server.URL + "/o/oauth2/v2/auth",
		TokenURL:    server.URL + "/oauth2/token",
		UserInfoURL: server.URL + "/oauth2/v2/userinfo",
	}})
	defer config.SetProviderEndpoints(config.ProviderEndpoints{})

	auth := NewAntigravityAuth(nil, server.Client())
	if got := auth.BuildAuthURL("s", ""); !strings.HasPrefix(got, server.URL+"/o/oauth2/v2/auth?") {
		t.Fatalf("auth URL = %q", got)
	}
	token, err := auth.ExchangeCodeForTokens(context.Background(), "code", "http://localhost:51121/oauth-callback")
	if err != nil || token.AccessToken != "emu-access" {
		t.Fatalf("ExchangeCodeForTokens = %+v, %v", token, err)
	}
	email, err := auth.FetchUserInfo(context.Background(), token.AccessToken)
	if err != nil || email != "emu@example.test" {
		t.Fatalf("FetchUserInfo = %q, %v", email, err)
	}
}
