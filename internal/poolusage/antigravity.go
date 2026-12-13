package poolusage

import (
	"context"
	"errors"
	"os"
	"strings"
	"time"

	"github.com/MoeForge/moego/ojson"
	sdkAuth "github.com/router-for-me/CLIProxyAPI/v8/sdk/auth"
)

func readAntigravityAuth(path, filename string) (authAccount, bool) {
	raw, err := os.ReadFile(path)
	if err != nil || !ojson.ValidBytes(raw) {
		return authAccount{}, false
	}
	a := ojson.ParseBytes(raw)
	email := strings.TrimSpace(a.Get("email").Str)
	if a.Get("type").Str != "antigravity" || a.Get("disabled").Bool() || email == "" {
		return authAccount{}, false
	}
	return authAccount{
		Filename: filename, Path: path, Provider: providerAntigravity,
		Email: email, Tier: a.Get("current_tier").Str,
		Token: a.Get("access_token").Str, ProjectID: a.Get("project_id").Str,
		ProxyURL: a.Get("proxy_url").Str,
	}, true
}

func (h *Handler) fetchAntigravity(ctx context.Context, rec authAccount, fetchedAt time.Time) (account, error) {
	a := account{Provider: string(rec.Provider), Email: rec.Email, Tier: rec.Tier}
	if rec.Token == "" {
		return a, errors.New("no access_token")
	}
	req := sdkAuth.AntigravityModelProbeRequest{
		BaseURLs:    []string{sdkAuth.AntigravityModelBaseURLDaily},
		AccessToken: rec.Token, ProjectID: rec.ProjectID, ProxyURL: rec.ProxyURL,
	}
	if rec.ProxyURL == "" {
		req.HTTPClient = h.client
	}
	quotas, status := sdkAuth.FetchAntigravityModelQuotas(ctx, req)
	switch status {
	case sdkAuth.AntigravityProbeStatusAuthError:
		return a, errors.New("http 401")
	case sdkAuth.AntigravityProbeStatusSuccess:
	default:
		return a, errors.New("Antigravity quota request failed")
	}
	for _, q := range quotas {
		a.Scoped = append(a.Scoped, scopedLimit{Name: q.Name, Percent: 100 - 100*q.RemainingFraction, ResetsAt: q.ResetTime})
	}
	a.OK = true
	a.FetchedAt = &fetchedAt
	return a, nil
}
