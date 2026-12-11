package cliproxy

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v8/internal/misc"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/registry"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/runtime/executor/helps"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/config"
)

// This pinned personal build never fetches the Antigravity Hub manifest: the
// service must keep reporting the embedded fallback version and changelist.
func TestServiceStartModelCatalogUpdatersKeepsAntigravityVersionPinned(t *testing.T) {
	registry.SetLocalModelCatalogs(true)
	defer registry.SetLocalModelCatalogs(false)

	restoreCache := misc.SetAntigravityVersionCacheForTest("", time.Time{})
	defer restoreCache()

	var manifestHits atomic.Int32
	manifestServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		manifestHits.Add(1)
		w.Header().Set("Content-Type", "application/yaml")
		_, _ = w.Write([]byte("version: 9.9.9\npath: Antigravity-arm64-mac.zip\n"))
	}))
	defer manifestServer.Close()
	restoreManifestURL := misc.OverrideAntigravityHubManifestURLForTest(manifestServer.URL)
	defer restoreManifestURL()

	xaiServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"version":"1.0.46"}`))
	}))
	defer xaiServer.Close()
	restoreXAIURL := helps.OverrideXAINPMRegistryURLForTest(xaiServer.URL)
	defer restoreXAIURL()

	notified := make(chan struct{}, 1)
	restoreHook := misc.SetAntigravityVersionRefreshedHookForTest(notified)
	defer restoreHook()

	before := misc.AntigravityUserAgent()
	s := &Service{cfg: &config.Config{SDKConfig: config.SDKConfig{ProxyURL: "direct"}}}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s.startModelCatalogUpdaters(ctx)

	select {
	case <-notified:
		t.Fatal("antigravity version updater ran in a pinned build")
	case <-time.After(200 * time.Millisecond):
	}
	if hits := manifestHits.Load(); hits != 0 {
		t.Fatalf("antigravity hub manifest fetched %d times, want 0", hits)
	}
	if got := misc.AntigravityUserAgent(); got != before {
		t.Fatalf("AntigravityUserAgent() = %q, want pinned %q", got, before)
	}
}
