package auth

import "github.com/router-for-me/CLIProxyAPI/v8/internal/config"

// antigravityModelBaseURLs returns the Cloud Code bases to fetch the model
// catalog from: only provider-endpoints' antigravity.model-base-url when it is
// set, so an emulated run never reaches the production catalog; otherwise the
// caller's bases unchanged.
func antigravityModelBaseURLs(bases []string) []string {
	if override := config.ProviderEndpoint("antigravity.model-base-url", ""); override != "" {
		return []string{override}
	}
	return bases
}
