package config

import (
	"fmt"
	"net/url"
	"reflect"
	"sort"
	"strings"
	"sync"

	log "github.com/sirupsen/logrus"
)

// ProviderEndpoints overrides the provider sign-in, token, account-info and
// model API addresses that are otherwise compiled in. It exists so a provider
// emulator can stand in for the real service. Every key is optional; an empty
// key keeps the built-in address.
//
// Keys ending in "-url" are full URLs used verbatim. Keys ending in
// "-base-url" are base URLs that the proxy appends its usual paths to.
type ProviderEndpoints struct {
	Claude      ClaudeProviderEndpoints      `yaml:"claude,omitempty" json:"claude,omitempty"`
	Codex       CodexProviderEndpoints       `yaml:"codex,omitempty" json:"codex,omitempty"`
	Antigravity AntigravityProviderEndpoints `yaml:"antigravity,omitempty" json:"antigravity,omitempty"`
}

// ClaudeProviderEndpoints overrides Anthropic addresses.
type ClaudeProviderEndpoints struct {
	AuthURL         string `yaml:"auth-url,omitempty" json:"auth-url,omitempty"`
	TokenURL        string `yaml:"token-url,omitempty" json:"token-url,omitempty"`
	RefreshTokenURL string `yaml:"refresh-token-url,omitempty" json:"refresh-token-url,omitempty"`
	ProfileURL      string `yaml:"profile-url,omitempty" json:"profile-url,omitempty"`
	RolesURL        string `yaml:"roles-url,omitempty" json:"roles-url,omitempty"`
	APIBaseURL      string `yaml:"api-base-url,omitempty" json:"api-base-url,omitempty"`
	UsageBaseURL    string `yaml:"usage-base-url,omitempty" json:"usage-base-url,omitempty"`
}

// CodexProviderEndpoints overrides OpenAI/ChatGPT addresses.
type CodexProviderEndpoints struct {
	AuthURL               string `yaml:"auth-url,omitempty" json:"auth-url,omitempty"`
	TokenURL              string `yaml:"token-url,omitempty" json:"token-url,omitempty"`
	DeviceUserCodeURL     string `yaml:"device-user-code-url,omitempty" json:"device-user-code-url,omitempty"`
	DeviceTokenURL        string `yaml:"device-token-url,omitempty" json:"device-token-url,omitempty"`
	DeviceVerificationURL string `yaml:"device-verification-url,omitempty" json:"device-verification-url,omitempty"`
	SIWCAuthorizeURL      string `yaml:"siwc-authorize-url,omitempty" json:"siwc-authorize-url,omitempty"`
	SIWCTokenURL          string `yaml:"siwc-token-url,omitempty" json:"siwc-token-url,omitempty"`
	APIBaseURL            string `yaml:"api-base-url,omitempty" json:"api-base-url,omitempty"`
	SIWCAPIBaseURL        string `yaml:"siwc-api-base-url,omitempty" json:"siwc-api-base-url,omitempty"`
	UsageBaseURL          string `yaml:"usage-base-url,omitempty" json:"usage-base-url,omitempty"`
}

// AntigravityProviderEndpoints overrides the Google OAuth addresses used by
// Antigravity and the Cloud Code address its model catalog is fetched from.
type AntigravityProviderEndpoints struct {
	AuthURL      string `yaml:"auth-url,omitempty" json:"auth-url,omitempty"`
	TokenURL     string `yaml:"token-url,omitempty" json:"token-url,omitempty"`
	UserInfoURL  string `yaml:"userinfo-url,omitempty" json:"userinfo-url,omitempty"`
	ModelBaseURL string `yaml:"model-base-url,omitempty" json:"model-base-url,omitempty"`
}

// Flatten returns the set keys as "provider.key" -> trimmed URL. Base URLs lose
// any trailing slash because callers append paths that start with one.
func (p ProviderEndpoints) Flatten() map[string]string {
	out := make(map[string]string)
	root := reflect.ValueOf(p)
	for i := 0; i < root.NumField(); i++ {
		provider := yamlTagName(root.Type().Field(i))
		group := root.Field(i)
		for j := 0; j < group.NumField(); j++ {
			key := yamlTagName(group.Type().Field(j))
			value := strings.TrimSpace(group.Field(j).String())
			if strings.HasSuffix(key, "-base-url") {
				value = strings.TrimRight(value, "/")
			}
			if value != "" {
				out[provider+"."+key] = value
			}
		}
	}
	return out
}

// Validate rejects overrides that are not absolute http or https URLs, URLs
// carrying credentials or a fragment (an override is an address, and it is
// logged), and base URLs with a query (callers append paths to them). Full
// URLs may keep a query: the built-in userinfo address has one.
func (p ProviderEndpoints) Validate() error {
	for key, value := range p.Flatten() {
		parsed, errParse := url.Parse(value)
		if errParse != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
			return fmt.Errorf("provider-endpoints.%s must be an absolute http or https URL", key)
		}
		if parsed.User != nil || parsed.Fragment != "" {
			return fmt.Errorf("provider-endpoints.%s must not carry credentials or a fragment", key)
		}
		if strings.HasSuffix(key, "-base-url") && (parsed.RawQuery != "" || parsed.ForceQuery) {
			return fmt.Errorf("provider-endpoints.%s is a base URL and must not carry a query", key)
		}
	}
	return nil
}

func yamlTagName(field reflect.StructField) string {
	name, _, _ := strings.Cut(field.Tag.Get("yaml"), ",")
	return name
}

var (
	providerEndpointsMu  sync.RWMutex
	providerEndpointsSet map[string]string
)

// SetProviderEndpoints installs the active overrides. It logs one line naming
// every override whenever the set changes and is non-empty.
func SetProviderEndpoints(p ProviderEndpoints) {
	next := p.Flatten()
	providerEndpointsMu.Lock()
	changed := !reflect.DeepEqual(next, providerEndpointsSet) && (len(next) > 0 || len(providerEndpointsSet) > 0)
	providerEndpointsSet = next
	providerEndpointsMu.Unlock()
	if !changed {
		return
	}
	if len(next) == 0 {
		log.Info("provider-endpoints: overrides cleared; using built-in provider addresses")
		return
	}
	keys := make([]string, 0, len(next))
	for key := range next {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, key := range keys {
		parts = append(parts, key+"="+next[key])
	}
	log.Warnf("provider-endpoints: overriding built-in provider addresses: %s", strings.Join(parts, " "))
}

// ProviderEndpoint returns the override for key ("provider.key", for example
// "claude.token-url") or def when none is set.
func ProviderEndpoint(key, def string) string {
	providerEndpointsMu.RLock()
	value, ok := providerEndpointsSet[key]
	providerEndpointsMu.RUnlock()
	if ok {
		return value
	}
	return def
}
