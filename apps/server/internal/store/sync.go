package store

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"
)

// scrubURLCredentials removes userinfo and credential-looking query
// values from a URL before it leaves in a sync bundle. The bundle is
// encrypted, but it is documented secret-free; a webhook URL carrying
// ?token=... is a credential.
func scrubURLCredentials(raw string) string {
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Host == "" {
		return raw
	}
	parsed.User = nil
	query := parsed.Query()
	changed := false
	for name := range query {
		lower := strings.ToLower(name)
		for _, marker := range []string{"token", "secret", "password", "api_key", "apikey", "access_key", "auth", "key", "signature", "sig"} {
			if strings.Contains(lower, marker) {
				query.Set(name, "REDACTED")
				changed = true
				break
			}
		}
	}
	if changed {
		parsed.RawQuery = query.Encode()
	}
	return parsed.String()
}

// SyncConfig is the portable, secret-free configuration document carried by
// an encrypted sync bundle (see internal/remote). Provider API keys, OAuth
// tokens, router keys, panel password and webhook secrets are deliberately
// excluded: they stay on the machine that created them, and the importing
// machine re-enters them. Custom provider headers are excluded too because
// they can carry credentials.
type SyncConfig struct {
	Version   int              `json:"version"`
	CreatedAt string           `json:"createdAt"`
	Features  Features         `json:"features"`
	Guards    GuardSettings    `json:"guards"`
	Combos    []SyncCombo      `json:"combos"`
	Providers []SyncProvider   `json:"providers"`
	Skills    []SyncSkill      `json:"skills"`
	Bookmarks []SyncBookmark   `json:"bookmarks"`
	Webhooks  []SyncWebhookURL `json:"webhooks"`
}

type SyncCombo struct {
	Name     string      `json:"name"`
	Strategy string      `json:"strategy"`
	Models   []string    `json:"models"`
	Weights  []int       `json:"weights,omitempty"`
	Config   ComboConfig `json:"config"`
}

type SyncProvider struct {
	Slug            string `json:"slug"`
	Enabled         bool   `json:"enabled"`
	BaseURL         string `json:"baseUrl,omitempty"`
	AccountStrategy string `json:"accountStrategy,omitempty"`
}

type SyncSkill struct {
	Name        string `json:"name"`
	Instruction string `json:"instruction"`
}

type SyncBookmark struct {
	Name string `json:"name"`
	URL  string `json:"url"`
}

// SyncWebhookURL carries only the URL; the signing secret is not synced.
type SyncWebhookURL struct {
	URL string `json:"url"`
}

// ExportConfig builds the secret-free sync document. Only providers the
// user actually touched (has an account, or is disabled) are included, so
// a fresh catalog is not pinned by stale defaults.
func (s *Store) ExportConfig() (SyncConfig, error) {
	out := SyncConfig{Version: 1, CreatedAt: time.Now().UTC().Format(time.RFC3339)}
	var err error
	if out.Features, err = s.Features(); err != nil {
		return out, err
	}
	if out.Guards, err = s.Guards(); err != nil {
		return out, err
	}
	// The upstream proxy URL can embed credentials; never sync it.
	out.Guards.UpstreamProxy = ""
	combos, err := s.ListFallbacks()
	if err != nil {
		return out, err
	}
	for _, combo := range combos {
		out.Combos = append(out.Combos, SyncCombo{
			Name: combo.Name, Strategy: combo.Strategy, Models: combo.Models,
			Weights: combo.Weights, Config: combo.Config,
		})
	}
	providers, err := s.ListProviders()
	if err != nil {
		return out, err
	}
	for _, provider := range providers {
		if provider.AccountCount == 0 && provider.Enabled {
			continue
		}
		out.Providers = append(out.Providers, SyncProvider{
			Slug: provider.Slug, Enabled: provider.Enabled,
			BaseURL: scrubURLCredentials(provider.BaseURL), AccountStrategy: provider.AccountStrategy,
		})
	}
	skills, err := s.ListSkills()
	if err != nil {
		return out, err
	}
	for _, skill := range skills {
		out.Skills = append(out.Skills, SyncSkill{Name: skill.Name, Instruction: skill.Instruction})
	}
	bookmarks, err := s.ListBookmarks()
	if err != nil {
		return out, err
	}
	for _, bookmark := range bookmarks {
		out.Bookmarks = append(out.Bookmarks, SyncBookmark{Name: bookmark.Name, URL: scrubURLCredentials(bookmark.URL)})
	}
	webhooks, err := s.ListWebhooks()
	if err != nil {
		return out, err
	}
	for _, webhook := range webhooks {
		out.Webhooks = append(out.Webhooks, SyncWebhookURL{URL: scrubURLCredentials(webhook.URL)})
	}
	if out.Combos == nil {
		out.Combos = []SyncCombo{}
	}
	if out.Providers == nil {
		out.Providers = []SyncProvider{}
	}
	if out.Skills == nil {
		out.Skills = []SyncSkill{}
	}
	if out.Bookmarks == nil {
		out.Bookmarks = []SyncBookmark{}
	}
	if out.Webhooks == nil {
		out.Webhooks = []SyncWebhookURL{}
	}
	return out, nil
}

// SyncImportReport counts what an import applied or skipped.
type SyncImportReport struct {
	Combos    int      `json:"combos"`
	Providers int      `json:"providers"`
	Skills    int      `json:"skills"`
	Bookmarks int      `json:"bookmarks"`
	Webhooks  int      `json:"webhooks"`
	Skipped   []string `json:"skipped,omitempty"`
}

// ImportConfig applies a sync document. Existing items with the same name
// are updated in place (combos) or skipped when an identical entry exists
// (skills, bookmarks, webhook URLs). Unknown provider slugs are skipped
// and reported, never created silently. Secrets are untouched.
func (s *Store) ImportConfig(in SyncConfig) (SyncImportReport, error) {
	var report SyncImportReport
	if in.Version != 1 {
		return report, fmt.Errorf("unsupported sync config version %d", in.Version)
	}
	if _, err := s.SaveFeatures(in.Features); err != nil {
		return report, err
	}
	guards, err := s.Guards()
	if err != nil {
		return report, err
	}
	in.Guards.UpstreamProxy = guards.UpstreamProxy // keep local proxy
	if _, err := s.SaveGuards(in.Guards); err != nil {
		return report, err
	}
	for _, combo := range in.Combos {
		config := combo.Config
		if _, err := s.SaveFallbackConfig(combo.Name, combo.Models, combo.Strategy, combo.Weights, &config); err != nil {
			report.Skipped = append(report.Skipped, "combo "+combo.Name+": "+err.Error())
			continue
		}
		report.Combos++
	}
	for _, provider := range in.Providers {
		enabled := provider.Enabled
		update := ProviderUpdate{Enabled: &enabled}
		if provider.BaseURL != "" {
			base := provider.BaseURL
			update.BaseURL = &base
		}
		if provider.AccountStrategy != "" {
			strategy := provider.AccountStrategy
			update.AccountStrategy = &strategy
		}
		if _, err := s.UpdateProvider(provider.Slug, update); err != nil {
			report.Skipped = append(report.Skipped, "provider "+provider.Slug+": "+err.Error())
			continue
		}
		report.Providers++
	}
	existingSkills, err := s.ListSkills()
	if err != nil {
		return report, err
	}
	skillNames := map[string]bool{}
	for _, skill := range existingSkills {
		skillNames[skill.Name] = true
	}
	for _, skill := range in.Skills {
		if skillNames[skill.Name] {
			continue
		}
		if _, err := s.AddSkill(skill.Name, skill.Instruction); err != nil {
			report.Skipped = append(report.Skipped, "skill "+skill.Name+": "+err.Error())
			continue
		}
		report.Skills++
	}
	existingBookmarks, err := s.ListBookmarks()
	if err != nil {
		return report, err
	}
	bookmarkURLs := map[string]bool{}
	for _, bookmark := range existingBookmarks {
		bookmarkURLs[bookmark.URL] = true
	}
	for _, bookmark := range in.Bookmarks {
		if bookmarkURLs[bookmark.URL] {
			continue
		}
		if _, err := s.AddBookmark(bookmark.Name, bookmark.URL); err != nil {
			report.Skipped = append(report.Skipped, "bookmark "+bookmark.Name+": "+err.Error())
			continue
		}
		report.Bookmarks++
	}
	existingWebhooks, err := s.ListWebhooks()
	if err != nil {
		return report, err
	}
	webhookURLs := map[string]bool{}
	for _, webhook := range existingWebhooks {
		webhookURLs[webhook.URL] = true
	}
	for _, webhook := range in.Webhooks {
		if webhookURLs[webhook.URL] {
			continue
		}
		if _, err := s.AddWebhook(webhook.URL, ""); err != nil {
			report.Skipped = append(report.Skipped, "webhook "+webhook.URL+": "+err.Error())
			continue
		}
		report.Webhooks++
	}
	return report, nil
}

// MarshalSyncConfig is ExportConfig as JSON, for the encrypted bundle.
func (s *Store) MarshalSyncConfig() ([]byte, error) {
	config, err := s.ExportConfig()
	if err != nil {
		return nil, err
	}
	return json.Marshal(config)
}

// UnmarshalSyncConfig parses and validates bundle plaintext.
func UnmarshalSyncConfig(data []byte) (SyncConfig, error) {
	var config SyncConfig
	if err := json.Unmarshal(data, &config); err != nil {
		return config, errors.New("sync bundle does not contain a valid config")
	}
	if config.Version != 1 {
		return config, fmt.Errorf("unsupported sync config version %d", config.Version)
	}
	return config, nil
}
