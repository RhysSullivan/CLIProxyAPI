package auth

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync"
	"testing"

	"github.com/router-for-me/CLIProxyAPI/v8/internal/config"
)

// With antigravity.model-base-url set, the model catalog is fetched from the
// override only, even when the caller names the production base: an emulated
// run makes no production provider request.
func TestAntigravityModelCatalogUsesOverrideOnly(t *testing.T) {
	var mu sync.Mutex
	var paths []string
	emulator := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		paths = append(paths, r.Method+" "+r.URL.Path)
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"models":{}}`))
	}))
	defer emulator.Close()
	emulatorHost := mustHost(t, emulator.URL)

	var production []string
	guard := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host != emulatorHost {
			production = append(production, r.URL.String())
			return nil, fmt.Errorf("blocked request to %s", r.URL.Host)
		}
		return http.DefaultTransport.RoundTrip(r)
	})}

	config.SetProviderEndpoints(config.ProviderEndpoints{Antigravity: config.AntigravityProviderEndpoints{ModelBaseURL: emulator.URL + "/"}})
	t.Cleanup(func() { config.SetProviderEndpoints(config.ProviderEndpoints{}) })

	FetchAntigravityAvailableModels(context.Background(), AntigravityModelProbeRequest{
		HTTPClient:  guard,
		BaseURLs:    []string{AntigravityModelBaseURLDaily},
		AccessToken: "test-access",
	})
	if len(production) != 0 {
		t.Fatalf("production requests made: %v", production)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(paths) != 1 || paths[0] != "POST "+AntigravityModelsPath {
		t.Fatalf("emulator saw %v, want one POST %s", paths, AntigravityModelsPath)
	}
}

func TestAntigravityModelBaseURLsWithoutOverride(t *testing.T) {
	config.SetProviderEndpoints(config.ProviderEndpoints{})
	bases := []string{AntigravityModelBaseURLDaily, "https://example.invalid"}
	if got := antigravityModelBaseURLs(bases); len(got) != 2 || got[0] != bases[0] || got[1] != bases[1] {
		t.Fatalf("antigravityModelBaseURLs = %v, want %v", got, bases)
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func mustHost(t *testing.T, raw string) string {
	t.Helper()
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	return u.Host
}
