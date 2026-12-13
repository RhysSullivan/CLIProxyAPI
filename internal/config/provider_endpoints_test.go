package config

import (
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"
)

var allProviderEndpointKeys = []string{
	"antigravity.auth-url", "antigravity.model-base-url", "antigravity.token-url", "antigravity.userinfo-url",
	"claude.api-base-url", "claude.auth-url", "claude.profile-url", "claude.refresh-token-url",
	"claude.roles-url", "claude.token-url", "claude.usage-base-url",
	"codex.api-base-url", "codex.auth-url", "codex.device-token-url", "codex.device-user-code-url",
	"codex.device-verification-url", "codex.siwc-api-base-url", "codex.siwc-authorize-url",
	"codex.siwc-token-url", "codex.token-url", "codex.usage-base-url",
}

func fullProviderEndpoints() ProviderEndpoints {
	var p ProviderEndpoints
	root := reflect.ValueOf(&p).Elem()
	for i := 0; i < root.NumField(); i++ {
		group := root.Field(i)
		for j := 0; j < group.NumField(); j++ {
			group.Field(j).SetString("http://127.0.0.1:9/" + yamlTagName(root.Type().Field(i)) + "/" + yamlTagName(group.Type().Field(j)))
		}
	}
	return p
}

func TestProviderEndpointKeysAreComplete(t *testing.T) {
	flat := fullProviderEndpoints().Flatten()
	got := make([]string, 0, len(flat))
	for key := range flat {
		got = append(got, key)
	}
	sort.Strings(got)
	if !reflect.DeepEqual(got, allProviderEndpointKeys) {
		t.Fatalf("keys = %v, want %v", got, allProviderEndpointKeys)
	}
}

// Every ProviderEndpoint("...") call site must name a real config key; a typo
// would silently keep the built-in address.
func TestProviderEndpointCallSitesUseKnownKeys(t *testing.T) {
	known := make(map[string]bool)
	for _, key := range allProviderEndpointKeys {
		known[key] = true
	}
	used := make(map[string]bool)
	const marker = `ProviderEndpoint("`
	root := filepath.Join("..", "..")
	errWalk := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && (d.Name() == ".git" || d.Name() == "node_modules") {
			return filepath.SkipDir
		}
		if d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		data, errRead := os.ReadFile(path)
		if errRead != nil {
			return errRead
		}
		text := string(data)
		for {
			idx := strings.Index(text, marker)
			if idx < 0 {
				break
			}
			text = text[idx+len(marker):]
			key, _, _ := strings.Cut(text, `"`)
			if !known[key] {
				t.Errorf("%s uses unknown provider endpoint key %q", path, key)
			}
			used[key] = true
		}
		return nil
	})
	if errWalk != nil {
		t.Fatal(errWalk)
	}
	for _, key := range allProviderEndpointKeys {
		if !used[key] {
			t.Errorf("provider endpoint key %q is never read", key)
		}
	}
}

func TestProviderEndpointsAbsentKeepsBuiltins(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	if err := os.WriteFile(path, []byte("port: 8317\nauth-dir: "+dir+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := LoadConfig(path)
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	if !reflect.DeepEqual(cfg.ProviderEndpoints, ProviderEndpoints{}) {
		t.Fatalf("ProviderEndpoints = %+v, want zero", cfg.ProviderEndpoints)
	}
	written, _ := os.ReadFile(path)
	if strings.Contains(string(written), "provider-endpoints") {
		t.Fatalf("startup rewrite added provider-endpoints:\n%s", written)
	}
	SetProviderEndpoints(cfg.ProviderEndpoints)
	for _, key := range allProviderEndpointKeys {
		if got := ProviderEndpoint(key, "https://builtin.example/"+key); got != "https://builtin.example/"+key {
			t.Fatalf("ProviderEndpoint(%q) = %q, want the built-in default", key, got)
		}
	}
}

func TestProviderEndpointsLoadedFromConfigFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	section := "provider-endpoints:\n  claude:\n    token-url: http://127.0.0.1:4010/v1/oauth/token\n    api-base-url: http://127.0.0.1:4010/\n  codex:\n    token-url: http://127.0.0.1:4011/oauth/token\n  antigravity:\n    userinfo-url: http://127.0.0.1:4012/oauth2/v2/userinfo\n"
	if err := os.WriteFile(path, []byte("port: 8317\nauth-dir: "+dir+"\n"+section), 0o600); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		"claude.token-url":         "http://127.0.0.1:4010/v1/oauth/token",
		"claude.api-base-url":      "http://127.0.0.1:4010",
		"codex.token-url":          "http://127.0.0.1:4011/oauth/token",
		"antigravity.userinfo-url": "http://127.0.0.1:4012/oauth2/v2/userinfo",
	}
	cfg, err := LoadConfig(path)
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	if got := cfg.ProviderEndpoints.Flatten(); !reflect.DeepEqual(got, want) {
		t.Fatalf("overrides = %v, want %v", got, want)
	}
	SetProviderEndpoints(cfg.ProviderEndpoints)
	defer SetProviderEndpoints(ProviderEndpoints{})
	if got := ProviderEndpoint("claude.token-url", "https://platform.claude.com/v1/oauth/token"); got != want["claude.token-url"] {
		t.Fatalf("claude.token-url = %q", got)
	}
	if got := ProviderEndpoint("claude.auth-url", "https://claude.ai/oauth/authorize"); got != "https://claude.ai/oauth/authorize" {
		t.Fatalf("unset key changed: %q", got)
	}

	// The v8 migration must keep the section live (not archive it as a comment),
	// and a v8 document carrying it must validate and parse.
	migrated, changed, err := NormalizeConfigLayout([]byte("proxy-url: old\n"+section), true)
	if err != nil || !changed {
		t.Fatalf("migrate: changed=%v error=%v", changed, err)
	}
	if strings.Contains(string(migrated), "# provider-endpoints") || !strings.Contains("\n"+string(migrated), "\nprovider-endpoints:\n") {
		t.Fatalf("migration did not keep provider-endpoints live:\n%s", migrated)
	}
	if err = ValidateV8Config(migrated); err != nil {
		t.Fatalf("ValidateV8Config: %v", err)
	}
	parsed, err := ParseConfigBytes(migrated)
	if err != nil {
		t.Fatalf("ParseConfigBytes: %v", err)
	}
	if got := parsed.ProviderEndpoints.Flatten(); !reflect.DeepEqual(got, want) {
		t.Fatalf("migrated overrides = %v, want %v", got, want)
	}
	if err = ValidateV8Config([]byte("config-version: 8\nprovider-endpoints:\n  claude:\n    tokn-url: http://127.0.0.1:1/\n")); err == nil {
		t.Fatal("ValidateV8Config accepted an unknown provider-endpoints key")
	}
}

func TestProviderEndpointsRejectsNonHTTPURLs(t *testing.T) {
	for _, value := range []string{"127.0.0.1:4010", "ftp://example.test/token", "/v1/oauth/token"} {
		p := ProviderEndpoints{Claude: ClaudeProviderEndpoints{TokenURL: value}}
		if err := p.Validate(); err == nil {
			t.Fatalf("Validate(%q) = nil, want error", value)
		}
	}
	if err := fullProviderEndpoints().Validate(); err != nil {
		t.Fatalf("Validate(full) = %v", err)
	}
}

// An override is an address and is logged, so it may not carry credentials or
// a fragment; a base URL may not carry a query because paths are appended.
func TestProviderEndpointsRejectsCredentialsFragmentsAndBaseQueries(t *testing.T) {
	bad := []ProviderEndpoints{
		{Claude: ClaudeProviderEndpoints{TokenURL: "http://user:pass@127.0.0.1:9/v1/oauth/token"}},
		{Claude: ClaudeProviderEndpoints{TokenURL: "http://user@127.0.0.1:9/v1/oauth/token"}},
		{Codex: CodexProviderEndpoints{AuthURL: "http://127.0.0.1:9/oauth/authorize#frag"}},
		{Claude: ClaudeProviderEndpoints{APIBaseURL: "http://127.0.0.1:9?key=value"}},
		{Antigravity: AntigravityProviderEndpoints{ModelBaseURL: "http://127.0.0.1:9/?"}},
	}
	for _, p := range bad {
		if err := p.Validate(); err == nil {
			t.Fatalf("Validate(%v) = nil, want error", p.Flatten())
		}
	}
	// The built-in userinfo address has a query; a full URL may keep one.
	ok := ProviderEndpoints{Antigravity: AntigravityProviderEndpoints{UserInfoURL: "http://127.0.0.1:9/oauth2/v2/userinfo?alt=json"}}
	if err := ok.Validate(); err != nil {
		t.Fatalf("Validate(userinfo with query) = %v", err)
	}
}
