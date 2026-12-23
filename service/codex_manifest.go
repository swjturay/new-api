package service

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/MoeForge/moego/ojson"
	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/samber/hot"
	"golang.org/x/sync/singleflight"
)

type manifestModels map[string]common.RawMessage

var manifestCache = hot.NewHotCache[string, manifestModels](hot.LRU, 512).WithTTL(5 * time.Minute).Build()

type AdvancedCustomModelListRequest func(*model.Channel, string, string) (string, http.Header, error)

const (
	codexManifestTotalTimeout   = 3 * time.Second
	codexManifestRequestTimeout = 1500 * time.Millisecond
)

var manifestSlots = make(chan struct{}, 8)
var manifestFetches singleflight.Group

// CodexManifest only accepts names already authorized by ListModels. Raw entries
// retain unknown fields and numeric precision across gateway serialization.
func CodexManifest(ctx context.Context, groups, visible []string, version string, customRequest AdvancedCustomModelListRequest) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, codexManifestTotalTimeout)
	defer cancel()
	if version == "" {
		version = "0.150.0"
	}
	entries, caps := visibleCodexMetadata(ctx, groups, visible, version, customRequest)
	ordered := make([]common.RawMessage, 0, len(visible))
	for _, slug := range slices.Sorted(slices.Values(visible)) {
		if strings.Contains(slug, "*") {
			continue
		}
		entry := entries[slug]
		if entry == nil {
			var err error
			entry, err = common.Marshal(map[string]any{
				"slug":                                 slug,
				"display_name":                         slug,
				"description":                          slug,
				"visibility":                           "list",
				"supported_in_api":                     true,
				"input_modalities":                     []string{"text"},
				"context_window":                       32768,
				"priority":                             100,
				"default_reasoning_level":              "medium",
				"supported_reasoning_levels":           []map[string]string{{"effort": "medium", "description": "Default reasoning effort"}},
				"shell_type":                           "shell_command",
				"base_instructions":                    "",
				"supports_reasoning_summaries":         false,
				"supports_reasoning_summary_parameter": false,
				"support_verbosity":                    false,
				"supports_parallel_tool_calls":         false,
				"truncation_policy":                    map[string]any{"mode": "tokens", "limit": 10000},
				"experimental_supported_tools":         []string{},
			})
			if err != nil {
				return nil, err
			}
		}
		if cap := caps[slug]; cap != "" {
			// Decode only the two policy fields. All other metadata, including
			// large integers and provider extensions, retains its wire representation.
			var levels []any
			field := ojson.GetBytes(entry, "supported_reasoning_levels")
			if field.IsArray() && common.Unmarshal([]byte(field.Raw), &levels) == nil {
				metadata := map[string]any{"supported_reasoning_levels": levels, "default_reasoning_level": ojson.GetBytes(entry, "default_reasoning_level").String()}
				ClampCodexManifestReasoningLevels(metadata, cap)
				raw, err := common.Marshal(metadata["supported_reasoning_levels"])
				if err != nil {
					return nil, err
				}
				entry, err = ojson.SetRawBytes(entry, "supported_reasoning_levels", raw)
				if err != nil {
					return nil, err
				}
				if d, ok := metadata["default_reasoning_level"]; ok {
					entry, err = ojson.SetBytes(entry, "default_reasoning_level", d)
				} else {
					entry, err = ojson.DeleteBytes(entry, "default_reasoning_level")
				}
				if err != nil {
					return nil, err
				}
			}
		}
		ordered = append(ordered, entry)
	}
	return common.Marshal(struct {
		Models []common.RawMessage `json:"models"`
	}{ordered})
}

func visibleCodexMetadata(ctx context.Context, groups, visible []string, version string, customRequest AdvancedCustomModelListRequest) (manifestModels, map[string]string) {
	caps := make(map[string]string)
	entries := make(manifestModels)
	if len(visible) == 0 || len(groups) == 0 {
		return entries, caps
	}
	db := model.DB.WithContext(ctx)
	names := make(map[string]bool)
	for _, slug := range visible {
		names[slug] = true
		names[ratio_setting.RoutingMatchModelName(slug)] = true
	}
	var abilities []model.Ability
	if err := db.Select("channel_id", "model", "group").Where(map[string]any{"group": groups, "enabled": true}).Where("model IN ? OR model LIKE ?", slices.Collect(maps.Keys(names)), "%*").Find(&abilities).Error; err != nil {
		return entries, caps
	}
	byName := make(map[string][]model.Ability)
	channelIDs := make(map[int]bool)
	for _, ability := range abilities {
		byName[ability.Model] = append(byName[ability.Model], ability)
		channelIDs[ability.ChannelId] = true
	}
	var channels []model.Channel
	if err := db.Where("id IN ? AND status = ?", slices.Collect(maps.Keys(channelIDs)), common.ChannelStatusEnabled).Order("priority DESC, id ASC").Find(&channels).Error; err != nil {
		return entries, caps
	}
	channelCaps := make(map[int]string, len(channels))
	for i := range channels {
		channelCaps[channels[i].Id] = channels[i].GetSetting().MaxReasoningEffort
	}
	// List only effort levels supported on every eligible route for the slug.
	eligible := make(map[int]map[string]bool)
	for _, slug := range visible {
		if strings.Contains(slug, "*") {
			continue
		}
		for name := range model.AbilityModelNames(slug) {
			for _, ability := range byName[name] {
				cap := ratio_setting.StricterReasoningCap(ratio_setting.GroupReasoningCap(ability.Group), channelCaps[ability.ChannelId])
				caps[slug] = ratio_setting.StricterReasoningCap(caps[slug], cap)
				if eligible[ability.ChannelId] == nil {
					eligible[ability.ChannelId] = make(map[string]bool)
				}
				eligible[ability.ChannelId][slug] = true
			}
		}
	}
	covered := make(map[string]bool)
	for i := range channels {
		ch := &channels[i]
		if len(eligible[ch.Id]) == 0 {
			continue
		}
		if ch.Type != constant.ChannelTypeAdvancedCustom && ch.Type != constant.ChannelTypeOpenAI && ch.Type != constant.ChannelTypeCodex {
			continue
		}
		needsProbe := false
		for slug := range eligible[ch.Id] {
			if entries[slug] == nil && !covered[slug] {
				needsProbe = true
				break
			}
		}
		if !needsProbe {
			continue
		}
		endpoints, headers := codexManifestEndpoints(ch, version, customRequest)
		for _, endpoint := range endpoints {
			if ctx.Err() != nil {
				return entries, caps
			}
			found, err := channelManifest(ctx, ch, endpoint, version, headers)
			if err != nil {
				continue
			}
			for slug := range eligible[ch.Id] {
				covered[slug] = true
				if entries[slug] == nil && found[slug] != nil {
					entries[slug] = found[slug]
				}
			}
			break
		}
		if len(entries) == len(visible) {
			break
		}
	}
	return entries, caps
}

func codexManifestEndpoints(ch *model.Channel, version string, customRequest AdvancedCustomModelListRequest) ([]string, http.Header) {
	key, _, keyErr := ch.GetNextEnabledKey()
	if keyErr != nil {
		return nil, nil
	}
	if ch.Type == constant.ChannelTypeAdvancedCustom {
		endpoint, headers, err := customRequest(ch, ch.GetBaseURL(), strings.TrimSpace(key))
		if err != nil {
			return nil, nil
		}
		u, err := url.Parse(endpoint)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil || u.Fragment != "" {
			return nil, nil
		}
		q := u.Query()
		if !q.Has("client_version") {
			q.Set("client_version", version)
		}
		u.RawQuery = q.Encode()
		return []string{u.String()}, headers
	}
	headers := make(http.Header)
	baseURL := ""
	if ch.BaseURL != nil {
		baseURL = strings.TrimSpace(*ch.BaseURL)
	}
	if baseURL == "" && ch.Type == constant.ChannelTypeCodex {
		baseURL = constant.GetChannelBaseURL(ch.Type)
	}
	base, err := url.Parse(baseURL)
	if err != nil || (base.Scheme != "http" && base.Scheme != "https") || base.Hostname() == "" || base.User != nil || base.RawQuery != "" || base.Fragment != "" {
		return nil, nil
	}
	paths := []string{"models", "backend-api/codex/models"}
	if ch.Type == constant.ChannelTypeCodex {
		oauth, err := parseCodexOAuthKey(key)
		if err != nil || oauth.AccountID == "" || oauth.AccessToken == "" {
			return nil, nil
		}
		key = oauth.AccessToken
		headers.Set("ChatGPT-Account-Id", oauth.AccountID)
		paths = []string{"backend-api/codex/models", "models"}
	} else if base.Path == "" || base.Path == "/" {
		paths = append(paths, "v1/models")
	}
	if key != "" {
		headers.Set("Authorization", "Bearer "+key)
	}
	urls := make([]string, 0, len(paths))
	for _, path := range paths {
		endpoint := base.JoinPath(path)
		endpoint.RawQuery = url.Values{"client_version": {version}}.Encode()
		urls = append(urls, endpoint.String())
	}
	return urls, headers
}

func channelManifest(ctx context.Context, ch *model.Channel, endpoint, version string, headers http.Header) (manifestModels, error) {
	// Channel credentials may grant different metadata even at the same endpoint.
	digest := sha256.New()
	fmt.Fprintf(digest, "%d %s %q\n", ch.Id, endpoint, version)
	headers.Write(digest)
	cacheKey := string(digest.Sum(nil))
	result := manifestFetches.DoChan(cacheKey, func() (any, error) {
		if cached, ok := manifestCache.MustGet(cacheKey); ok {
			if cached == nil {
				return nil, errors.New("upstream does not serve a manifest")
			}
			return cached, nil
		}
		reqCtx, reqCancel := context.WithTimeout(ctx, codexManifestRequestTimeout)
		defer reqCancel()
		req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, endpoint, nil)
		if err != nil {
			return nil, err
		}
		select {
		case manifestSlots <- struct{}{}:
			defer func() { <-manifestSlots }()
		default:
			return nil, errors.New("manifest discovery busy")
		}
		req.Header.Set("User-Agent", "codex-cli/"+version)
		req.Header.Set("Accept", "application/json")
		maps.Copy(req.Header, headers)
		settings := ch.GetSetting()
		client, err := GetHttpClientWithProxySettings(settings.Proxy, settings)
		if err != nil {
			return nil, err
		}
		// Never forward channel credentials via an upstream redirect.
		direct := *client
		direct.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
		resp, err := direct.Do(req)
		if err != nil {
			return nil, err
		}
		defer resp.Body.Close()
		if resp.StatusCode == http.StatusNotFound {
			manifestCache.Set(cacheKey, nil)
		}
		if resp.StatusCode != http.StatusOK {
			return nil, fmt.Errorf("manifest upstream status %d", resp.StatusCode)
		}
		const maxSize = 4 << 20
		body, err := io.ReadAll(io.LimitReader(resp.Body, maxSize+1))
		if err != nil {
			return nil, err
		}
		if len(body) > maxSize {
			return nil, errors.New("manifest exceeds size limit")
		}
		var manifest struct {
			Models []common.RawMessage `json:"models"`
		}
		if err := common.Unmarshal(body, &manifest); err != nil || manifest.Models == nil {
			manifestCache.Set(cacheKey, nil)
			return nil, errors.New("invalid upstream manifest")
		}
		entries := make(manifestModels, len(manifest.Models))
		for _, raw := range manifest.Models {
			var model struct {
				Slug string `json:"slug"`
			}
			if common.Unmarshal(raw, &model) == nil && strings.TrimSpace(model.Slug) != "" {
				entries[model.Slug] = raw
			}
		}
		if len(manifest.Models) > 0 && len(entries) == 0 {
			manifestCache.Set(cacheKey, nil)
			return nil, errors.New("no Codex manifest entries")
		}
		manifestCache.Set(cacheKey, entries)
		return entries, nil
	})
	select {
	case r := <-result:
		if r.Err != nil {
			return nil, r.Err
		}
		return r.Val.(manifestModels), nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// ClampCodexManifestReasoningLevels edits a caller-owned JSON object. If no
// supported preset survives the cap, leave the default unspecified.
func ClampCodexManifestReasoningLevels(entry map[string]any, maxEffort string) {
	capRank := ratio_setting.ReasoningEffortRank(maxEffort)
	if capRank < 0 {
		return
	}
	presets, ok := entry["supported_reasoning_levels"].([]any)
	if !ok {
		return
	}
	allowed := make([]any, 0, len(presets))
	best := ""
	defaultAllowed := false
	for _, preset := range presets {
		p, _ := preset.(map[string]any)
		effort, _ := p["effort"].(string)
		rank := ratio_setting.ReasoningEffortRank(effort)
		if rank >= 0 && rank <= capRank {
			allowed = append(allowed, preset)
			if rank > ratio_setting.ReasoningEffortRank(best) {
				best = effort
			}
			defaultAllowed = defaultAllowed || effort == entry["default_reasoning_level"]
		}
	}
	entry["supported_reasoning_levels"] = allowed
	if !defaultAllowed {
		if best == "" {
			delete(entry, "default_reasoning_level")
		} else {
			entry["default_reasoning_level"] = best
		}
	}
}
