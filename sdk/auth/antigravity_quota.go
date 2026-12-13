package auth

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/MoeForge/moego/ojson"
)

// AntigravityModelQuota is a named model's remaining subscription allowance.
type AntigravityModelQuota struct {
	Name              string
	RemainingFraction float64
	ResetTime         string
}

// FetchAntigravityModelQuotas reads quotaInfo without storing transient usage in capability hints.
func FetchAntigravityModelQuotas(ctx context.Context, req AntigravityModelProbeRequest) ([]AntigravityModelQuota, AntigravityProbeStatus) {
	data, status := fetchAntigravityCatalog(ctx, req)
	if status != AntigravityProbeStatusSuccess {
		return nil, status
	}
	hints, ok := ParseAntigravityModelCapabilityHints(data)
	if !ok {
		return nil, AntigravityProbeStatusTransientError
	}
	top := ojson.ParseBytes(data)
	byID := make(map[string]AntigravityModelQuota)
	for id, entry := range top.Get("models").Map() {
		model := hints.CatalogModels[NormalizeAntigravityModelID(id)]
		info := entry.Get("quotaInfo")
		fraction := info.Get("remainingFraction")
		if model.DisplayName == "" {
			continue
		}
		q := AntigravityModelQuota{Name: model.DisplayName}
		if reset, err := time.Parse(time.RFC3339, info.Get("resetTime").Str); err == nil {
			q.ResetTime = reset.UTC().Format(time.RFC3339Nano)
		}
		// A zero protobuf scalar can be omitted on exhausted buckets.
		// An empty quotaInfo without a reset carries no usable measurement.
		if fraction.Type == ojson.Number && fraction.Float() >= 0 && fraction.Float() <= 1 {
			q.RemainingFraction = fraction.Float()
		} else if fraction.Exists() || q.ResetTime == "" {
			return nil, AntigravityProbeStatusTransientError
		}
		byID[id] = q
	}
	// Collapse declared thinking levels only when all report the same quota and reset.
	groups := top.Get("groupedModels").Map()
	aliases := make(map[AntigravityModelQuota]string)
	for group, levels := range hints.ThinkingGroups {
		name := catalogText(groups[group].Get("displayName").Str)
		if name == "" || len(levels) < 2 {
			continue
		}
		var shared AntigravityModelQuota
		for level := range levels {
			q, found := byID[group+"-"+level]
			q.Name = name
			if !found || shared.Name != "" && shared != q {
				shared = AntigravityModelQuota{}
				break
			}
			shared = q
		}
		if shared.Name != "" {
			for level := range levels {
				aliases[byID[group+"-"+level]] = name
			}
		}
	}
	// Aliases can have different IDs and the same display name. Keep distinct
	// windows identifiable by ID if their numbers disagree.
	byName := make(map[string]AntigravityModelQuota)
	distinct := make(map[string]bool)
	for id, q := range byID {
		if name, ok := aliases[q]; ok {
			q.Name = name
			byID[id] = q
		}
		if prev, ok := byName[q.Name]; ok && prev != q {
			distinct[q.Name] = true
		}
		byName[q.Name] = q
	}
	var quotas []AntigravityModelQuota
	for id, q := range byID {
		if distinct[q.Name] {
			q.Name = id
		}
		quotas = append(quotas, q)
	}
	slices.SortFunc(quotas, func(a, b AntigravityModelQuota) int { return strings.Compare(a.Name, b.Name) })
	if len(quotas) == 0 {
		return nil, AntigravityProbeStatusTransientError
	}
	return slices.Compact(quotas), status
}
