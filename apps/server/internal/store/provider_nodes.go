package store

import (
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"airoute/server/internal/catalog"
	"airoute/server/internal/secret"
)

// Custom provider nodes are user-added OpenAI- or Anthropic-compatible
// endpoints (the OmniRoute /api/provider-nodes behaviour, reimplemented).
// The provider_nodes table is the source of truth for a node; every write
// also materializes the node into the providers/models/provider_accounts
// tables, so routing, combos, auto ranking, /v1/models, and the providers
// list all see it through the existing paths with no special cases. A model
// on a node is addressed as "<slug>/<model>".
//
// The API key is sealed with the same secret box as catalog provider keys
// and is never returned: API responses carry only hasApiKey and a masked
// hint. A node may have no key at all (a local server such as Ollama or
// LM Studio), so its provider row is key-optional.

const (
	// NodeProtocolOpenAI is an OpenAI-compatible node (chat completions).
	NodeProtocolOpenAI = "openai"
	// NodeProtocolAnthropic is an Anthropic-compatible node (Messages API).
	NodeProtocolAnthropic = "anthropic"

	maxProviderNodes  = 100
	maxNodeModels     = 500
	maxNodeModelChars = 200
)

// ProviderNode is one user-added provider endpoint. The key itself is
// never included.
type ProviderNode struct {
	ID         string   `json:"id"`
	Name       string   `json:"name"`
	Slug       string   `json:"slug"`
	Protocol   string   `json:"protocol"`
	BaseURL    string   `json:"baseUrl"`
	HasAPIKey  bool     `json:"hasApiKey"`
	APIKeyHint string   `json:"apiKeyHint"`
	Models     []string `json:"models"`
	Enabled    bool     `json:"enabled"`
	CreatedAt  string   `json:"createdAt"`
	UpdatedAt  string   `json:"updatedAt"`
}

// ProviderNodeInput updates the fields that are non-nil. On create, a nil
// Slug is derived from Name, nil Models means none yet, and nil Enabled
// means on. APIKey nil keeps the saved key; a pointer to "" clears it.
type ProviderNodeInput struct {
	Name     *string
	Slug     *string
	Protocol *string
	BaseURL  *string
	APIKey   *string
	Models   *[]string
	Enabled  *bool
}

func (s *Store) migrateProviderNodes() error {
	_, err := s.db.Exec(`
CREATE TABLE IF NOT EXISTS provider_nodes (
  id TEXT PRIMARY KEY,
  slug TEXT NOT NULL UNIQUE,
  name TEXT NOT NULL,
  protocol TEXT NOT NULL,
  base_url TEXT NOT NULL,
  api_key_cipher TEXT NOT NULL DEFAULT '',
  api_key_hint TEXT NOT NULL DEFAULT '',
  models_json TEXT NOT NULL DEFAULT '[]',
  enabled INTEGER NOT NULL DEFAULT 1,
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL
);`)
	return err
}

// nodeCatalogProtocol maps the public node protocol onto the catalog
// protocol the chat dispatcher understands.
func nodeCatalogProtocol(protocol string) string {
	if protocol == NodeProtocolAnthropic {
		return catalog.ProtocolAnthropic
	}
	return catalog.ProtocolOpenAIChat
}

// NormalizeNodeProtocol accepts the public names and the internal catalog
// names, and returns the public name.
func NormalizeNodeProtocol(value string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case NodeProtocolOpenAI, catalog.ProtocolOpenAIChat, "openai-compatible":
		return NodeProtocolOpenAI, nil
	case NodeProtocolAnthropic, catalog.ProtocolAnthropic, "anthropic-compatible":
		return NodeProtocolAnthropic, nil
	default:
		return "", errors.New("protocol must be openai or anthropic")
	}
}

var reservedNodeSlugs = map[string]bool{
	"auto": true, "fallback": true, "wowrouter": true, "custom": true,
	"services": true, "providers": true, "api": true, "v1": true,
	"mcp": true, "health": true, "oauth": true,
}

func validNodeSlug(slug string) bool {
	if len(slug) == 0 || len(slug) > 64 {
		return false
	}
	for i, r := range slug {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
		case (r == '-' || r == '_') && i > 0:
		default:
			return false
		}
	}
	return true
}

func deriveNodeSlug(name string) string {
	var b strings.Builder
	lastDash := true // also trims a leading dash
	for _, r := range strings.ToLower(name) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
			lastDash = false
		} else if !lastDash {
			b.WriteByte('-')
			lastDash = true
		}
	}
	slug := strings.TrimRight(b.String(), "-")
	if len(slug) > 64 {
		slug = strings.TrimRight(slug[:64], "-")
	}
	if slug == "" {
		slug = "custom"
	}
	return slug
}

// slugTaken reports whether a slug may not be used by a node other than
// exceptID: reserved words, catalog providers, other nodes, and any
// provider row that is not this node's own materialization.
func (s *Store) slugTaken(slug, exceptID string) (bool, error) {
	if reservedNodeSlugs[slug] {
		return true, nil
	}
	if _, ok := catalog.BySlug(slug); ok {
		return true, nil
	}
	var owner string
	err := s.db.QueryRow(`SELECT id FROM provider_nodes WHERE slug = ?`, slug).Scan(&owner)
	if err == nil {
		return owner != exceptID, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return false, err
	}
	var exists int
	err = s.db.QueryRow(`SELECT COUNT(*) FROM providers WHERE slug = ?`, slug).Scan(&exists)
	if err != nil {
		return false, err
	}
	return exists > 0, nil
}

func (s *Store) checkNodeSlug(slug, exceptID string) error {
	if !validNodeSlug(slug) {
		return errors.New("slug must be 1-64 characters of lowercase letters, digits, - or _, starting with a letter or digit")
	}
	taken, err := s.slugTaken(slug, exceptID)
	if err != nil {
		return err
	}
	if taken {
		return errors.New("slug \"" + slug + "\" is already used by another provider; pick a different slug")
	}
	return nil
}

// metadataHosts are cloud metadata endpoints. They are never a model
// provider, so they are refused even though the user typed the URL.
var metadataHosts = map[string]bool{
	"169.254.169.254":          true,
	"169.254.170.2":            true,
	"100.100.100.200":          true,
	"fd00:ec2::254":            true,
	"metadata.google.internal": true,
	"metadata.goog":            true,
}

// ValidateNodeBaseURL checks a user-entered node base URL and returns it
// normalized (trailing slash and a pasted chat/messages suffix removed).
//
// SSRF posture: the URL is entered by the panel user, who already controls
// this machine's router, and pointing a node at a loopback or LAN server
// (Ollama, LM Studio, a box on the home network) is the main use case, so
// private and loopback hosts are allowed exactly as entered. What is
// refused: non-http(s) schemes, embedded credentials, fragments, query
// strings, placeholder hosts, cloud metadata endpoints, and plain http to
// a public host (the API key would travel in clear text). Hostnames are
// not resolved, so a public name that resolves to a private address is
// the user's explicit choice, same as editing a catalog provider's base
// URL.
func ValidateNodeBaseURL(raw, protocol string) (string, error) {
	trimmed := strings.TrimRight(strings.TrimSpace(raw), "/")
	if trimmed == "" {
		return "", errors.New("base URL is required")
	}
	if strings.ContainsAny(trimmed, "<> \t\r\n") {
		return "", errors.New("base URL must be a real URL, not a placeholder")
	}
	parsed, err := url.Parse(trimmed)
	if err != nil || parsed.Host == "" || parsed.Hostname() == "" {
		return "", errors.New("base URL must be an absolute URL like https://api.example.com/v1")
	}
	if parsed.Scheme != "https" && parsed.Scheme != "http" {
		return "", errors.New("base URL must use https, or http for a local or LAN server")
	}
	if parsed.User != nil {
		return "", errors.New("base URL must not contain a username or password; put the key in the API key field")
	}
	if parsed.Fragment != "" || parsed.RawQuery != "" {
		return "", errors.New("base URL must not contain a query string or fragment")
	}
	host := strings.TrimSuffix(strings.ToLower(parsed.Hostname()), ".")
	if isMetadataHost(host) {
		return "", errors.New("base URL points at a cloud metadata endpoint, not a model provider")
	}
	if parsed.Scheme == "http" && !localOrPrivateHost(host) {
		return "", errors.New("base URL must use https, or http only for localhost, a private/LAN address, or a .local name")
	}
	// A pasted full endpoint is trimmed back to the API root the router
	// appends paths to.
	switch protocol {
	case NodeProtocolAnthropic:
		trimmed = strings.TrimSuffix(trimmed, "/messages")
	default:
		trimmed = strings.TrimSuffix(trimmed, "/chat/completions")
	}
	return strings.TrimRight(trimmed, "/"), nil
}

// parseIPLoose parses an IP in any form the system resolver accepts:
// dotted quad, IPv6 (including v4-mapped), and inet_aton forms such as
// a single decimal/hex/octal number (2852039166) or octal parts
// (0251.0376.0251.0376). net.ParseIP rejects those, which would let a
// metadata address slip past a literal string check.
func parseIPLoose(host string) (netip.Addr, bool) {
	host = strings.TrimSuffix(strings.TrimSpace(host), ".")
	if addr, err := netip.ParseAddr(host); err == nil {
		return addr.Unmap(), true
	}
	parts := strings.Split(host, ".")
	if len(parts) > 4 {
		return netip.Addr{}, false
	}
	values := make([]uint64, len(parts))
	for i, part := range parts {
		if part == "" {
			return netip.Addr{}, false
		}
		v, err := strconv.ParseUint(part, 0, 64)
		if err != nil {
			// ParseUint base 0 rejects a leading zero on "08"/"09";
			// inet_aton treats those as octal too and fails, so this
			// is not an IP form.
			return netip.Addr{}, false
		}
		values[i] = v
	}
	// inet_aton: all but the last part are single bytes; the last part
	// fills the remaining bytes.
	for _, v := range values[:len(values)-1] {
		if v > 255 {
			return netip.Addr{}, false
		}
	}
	lastBits := uint(8 * (5 - len(values)))
	if values[len(values)-1] >= uint64(1)<<lastBits {
		return netip.Addr{}, false
	}
	var ip uint32
	for i, v := range values[:len(values)-1] {
		ip |= uint32(v) << uint(24-8*i)
	}
	ip |= uint32(values[len(values)-1])
	return netip.AddrFrom4([4]byte{byte(ip >> 24), byte(ip >> 16), byte(ip >> 8), byte(ip)}), true
}

var metadataIPs = map[string]bool{
	"169.254.169.254": true,
	"169.254.170.2":   true,
	"100.100.100.200": true,
	"fd00:ec2::254":   true,
}

func isMetadataHost(host string) bool {
	host = strings.TrimSuffix(strings.ToLower(strings.TrimSpace(host)), ".")
	if metadataHosts[host] {
		return true
	}
	if ip, ok := parseIPLoose(host); ok {
		return metadataIPs[ip.String()]
	}
	return false
}

func localOrPrivateHost(host string) bool {
	host = strings.TrimSuffix(strings.ToLower(host), ".")
	if host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return true
	}
	if addr, ok := parseIPLoose(host); ok {
		ip := net.IP(addr.AsSlice())
		return ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast()
	}
	if !strings.Contains(host, ".") {
		return true // a bare LAN/container name, e.g. "ollama"
	}
	for _, suffix := range []string{".local", ".lan", ".home", ".internal", ".intranet"} {
		if strings.HasSuffix(host, suffix) {
			return true
		}
	}
	return false
}

func cleanNodeModels(models []string) ([]string, error) {
	if len(models) > maxNodeModels {
		return nil, errors.New("a custom provider can list at most 500 models")
	}
	out := []string{}
	seen := map[string]bool{}
	for _, model := range models {
		model = strings.TrimSpace(model)
		if model == "" {
			continue
		}
		if len(model) > maxNodeModelChars || strings.ContainsAny(model, " \t\r\n") {
			return nil, errors.New("model ids must be one token of at most 200 characters: " + model)
		}
		if seen[model] {
			continue
		}
		seen[model] = true
		out = append(out, model)
	}
	return out, nil
}

func cleanNodeName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return "", errors.New("name is required")
	}
	if utf8.RuneCountInString(name) > 80 {
		return "", errors.New("name must be at most 80 characters")
	}
	return name, nil
}

type nodeRow struct {
	node   ProviderNode
	cipher string
}

func scanNode(row scanner) (nodeRow, error) {
	var item nodeRow
	var modelsJSON string
	var enabled int
	err := row.Scan(&item.node.ID, &item.node.Slug, &item.node.Name, &item.node.Protocol,
		&item.node.BaseURL, &item.cipher, &item.node.APIKeyHint, &modelsJSON, &enabled,
		&item.node.CreatedAt, &item.node.UpdatedAt)
	if err != nil {
		return nodeRow{}, err
	}
	item.node.HasAPIKey = item.cipher != ""
	item.node.Enabled = enabled == 1
	item.node.Models = []string{}
	_ = json.Unmarshal([]byte(modelsJSON), &item.node.Models)
	if item.node.Models == nil {
		item.node.Models = []string{}
	}
	return item, nil
}

const nodeColumns = `id, slug, name, protocol, base_url, api_key_cipher, api_key_hint, models_json, enabled, created_at, updated_at`

func (s *Store) ListProviderNodes() ([]ProviderNode, error) {
	rows, err := s.db.Query(`SELECT ` + nodeColumns + ` FROM provider_nodes ORDER BY name COLLATE NOCASE, slug`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ProviderNode{}
	for rows.Next() {
		item, err := scanNode(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, item.node)
	}
	return out, rows.Err()
}

func (s *Store) getNodeRow(id string) (nodeRow, error) {
	item, err := scanNode(s.db.QueryRow(`SELECT `+nodeColumns+` FROM provider_nodes WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nodeRow{}, ErrNotFound
	}
	return item, err
}

func (s *Store) GetProviderNode(id string) (ProviderNode, error) {
	item, err := s.getNodeRow(id)
	return item.node, err
}

// ProviderNodeSecret returns the node and its decrypted key, for the
// test/discover calls. It is never exposed through the API.
func (s *Store) ProviderNodeSecret(id string) (ProviderNode, string, error) {
	item, err := s.getNodeRow(id)
	if err != nil {
		return ProviderNode{}, "", err
	}
	key, err := secret.Open(s.key, item.cipher)
	return item.node, key, err
}

func newNodeID() (string, error) {
	raw := make([]byte, 8)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	return "node-" + hex.EncodeToString(raw), nil
}

func (s *Store) CreateProviderNode(input ProviderNodeInput) (ProviderNode, error) {
	var count int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM provider_nodes`).Scan(&count); err != nil {
		return ProviderNode{}, err
	}
	if count >= maxProviderNodes {
		return ProviderNode{}, errors.New("this router already has 100 custom providers")
	}
	node := ProviderNode{Models: []string{}, Enabled: true}
	if input.Name == nil {
		return ProviderNode{}, errors.New("name is required")
	}
	name, err := cleanNodeName(*input.Name)
	if err != nil {
		return ProviderNode{}, err
	}
	node.Name = name
	if input.Protocol == nil {
		node.Protocol = NodeProtocolOpenAI
	} else if node.Protocol, err = NormalizeNodeProtocol(*input.Protocol); err != nil {
		return ProviderNode{}, err
	}
	if input.BaseURL == nil {
		return ProviderNode{}, errors.New("base URL is required")
	}
	if node.BaseURL, err = ValidateNodeBaseURL(*input.BaseURL, node.Protocol); err != nil {
		return ProviderNode{}, err
	}
	if input.Slug != nil && strings.TrimSpace(*input.Slug) != "" {
		node.Slug = strings.ToLower(strings.TrimSpace(*input.Slug))
		if err := s.checkNodeSlug(node.Slug, ""); err != nil {
			return ProviderNode{}, err
		}
	} else {
		base := deriveNodeSlug(node.Name)
		node.Slug = base
		for n := 2; ; n++ {
			taken, err := s.slugTaken(node.Slug, "")
			if err != nil {
				return ProviderNode{}, err
			}
			if !taken {
				break
			}
			node.Slug = base + "-" + itoa(n)
		}
	}
	if input.Models != nil {
		if node.Models, err = cleanNodeModels(*input.Models); err != nil {
			return ProviderNode{}, err
		}
	}
	if input.Enabled != nil {
		node.Enabled = *input.Enabled
	}
	apiKey := ""
	if input.APIKey != nil {
		apiKey = strings.TrimSpace(*input.APIKey)
	}
	if node.ID, err = newNodeID(); err != nil {
		return ProviderNode{}, err
	}
	now := time.Now().UTC().Format(time.RFC3339)
	node.CreatedAt, node.UpdatedAt = now, now
	if err := s.saveNode(node, apiKey, ""); err != nil {
		return ProviderNode{}, err
	}
	return s.GetProviderNode(node.ID)
}

func (s *Store) UpdateProviderNode(id string, input ProviderNodeInput) (ProviderNode, error) {
	current, err := s.getNodeRow(id)
	if err != nil {
		return ProviderNode{}, err
	}
	node := current.node
	oldSlug := node.Slug
	if input.Name != nil {
		if node.Name, err = cleanNodeName(*input.Name); err != nil {
			return ProviderNode{}, err
		}
	}
	if input.Protocol != nil {
		if node.Protocol, err = NormalizeNodeProtocol(*input.Protocol); err != nil {
			return ProviderNode{}, err
		}
	}
	if input.BaseURL != nil {
		if node.BaseURL, err = ValidateNodeBaseURL(*input.BaseURL, node.Protocol); err != nil {
			return ProviderNode{}, err
		}
	} else if input.Protocol != nil {
		// Re-normalize a pasted endpoint suffix for the new protocol.
		if node.BaseURL, err = ValidateNodeBaseURL(node.BaseURL, node.Protocol); err != nil {
			return ProviderNode{}, err
		}
	}
	if input.Slug != nil {
		slug := strings.ToLower(strings.TrimSpace(*input.Slug))
		if slug != node.Slug {
			if err := s.checkNodeSlug(slug, id); err != nil {
				return ProviderNode{}, err
			}
			node.Slug = slug
		}
	}
	if input.Models != nil {
		if node.Models, err = cleanNodeModels(*input.Models); err != nil {
			return ProviderNode{}, err
		}
	}
	if input.Enabled != nil {
		node.Enabled = *input.Enabled
	}
	apiKey, err := secret.Open(s.key, current.cipher)
	if err != nil {
		return ProviderNode{}, err
	}
	if input.APIKey != nil {
		apiKey = strings.TrimSpace(*input.APIKey)
	}
	node.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	if err := s.saveNode(node, apiKey, oldSlug); err != nil {
		return ProviderNode{}, err
	}
	return s.GetProviderNode(id)
}

// MergeProviderNodeModels adds discovered model ids to a node's list,
// keeping the ones already there, and returns the saved node.
func (s *Store) MergeProviderNodeModels(id string, discovered []string) (ProviderNode, error) {
	current, err := s.GetProviderNode(id)
	if err != nil {
		return ProviderNode{}, err
	}
	merged := append(append([]string{}, current.Models...), discovered...)
	return s.UpdateProviderNode(id, ProviderNodeInput{Models: &merged})
}

func (s *Store) DeleteProviderNode(id string) error {
	current, err := s.getNodeRow(id)
	if err != nil {
		return err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, stmt := range []struct {
		query string
		arg   string
	}{
		{`DELETE FROM models WHERE provider_slug = ?`, current.node.Slug},
		{`DELETE FROM provider_accounts WHERE provider_slug = ?`, current.node.Slug},
		{`DELETE FROM providers WHERE slug = ?`, current.node.Slug},
		{`DELETE FROM provider_nodes WHERE id = ?`, id},
	} {
		if _, err := tx.Exec(stmt.query, stmt.arg); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// saveNode writes the node row and its materialized provider/models/
// account rows in one transaction. oldSlug is the slug before a rename
// ("" on create, or the same slug when unchanged).
func (s *Store) saveNode(node ProviderNode, apiKey, oldSlug string) error {
	cipher, hint := "", ""
	if apiKey != "" {
		sealed, err := secret.Seal(s.key, apiKey)
		if err != nil {
			return err
		}
		cipher, hint = sealed, keyHint(apiKey)
	}
	modelsJSON, err := json.Marshal(node.Models)
	if err != nil {
		return err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	// Remember which models the user switched off on the provider page so
	// editing the node does not silently switch them back on.
	active := map[string]int{}
	lookupSlug := node.Slug
	if oldSlug != "" {
		lookupSlug = oldSlug
	}
	rows, err := tx.Query(`SELECT upstream_id, active FROM models WHERE provider_slug = ?`, lookupSlug)
	if err != nil {
		return err
	}
	for rows.Next() {
		var upstream string
		var on int
		if err := rows.Scan(&upstream, &on); err != nil {
			rows.Close()
			return err
		}
		active[upstream] = on
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()

	if oldSlug != "" && oldSlug != node.Slug {
		if _, err := tx.Exec(`DELETE FROM models WHERE provider_slug = ?`, oldSlug); err != nil {
			return err
		}
		if _, err := tx.Exec(`UPDATE provider_accounts SET provider_slug = ? WHERE provider_slug = ?`, node.Slug, oldSlug); err != nil {
			return err
		}
		if _, err := tx.Exec(`DELETE FROM providers WHERE slug = ?`, oldSlug); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(`
INSERT INTO provider_nodes (id, slug, name, protocol, base_url, api_key_cipher, api_key_hint, models_json, enabled, created_at, updated_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT(id) DO UPDATE SET
  slug = excluded.slug, name = excluded.name, protocol = excluded.protocol,
  base_url = excluded.base_url, api_key_cipher = excluded.api_key_cipher,
  api_key_hint = excluded.api_key_hint, models_json = excluded.models_json,
  enabled = excluded.enabled, updated_at = excluded.updated_at`,
		node.ID, node.Slug, node.Name, node.Protocol, node.BaseURL, cipher, hint,
		string(modelsJSON), boolInt(node.Enabled), node.CreatedAt, node.UpdatedAt); err != nil {
		return err
	}
	if _, err := tx.Exec(`
INSERT INTO providers (slug, display_name, protocol, base_url, api_key_cipher, api_key_hint,
  enabled, key_optional, models_from_upstream, account_strategy, updated_at)
VALUES (?, ?, ?, ?, ?, ?, ?, 1, 1, 'fill-first', ?)
ON CONFLICT(slug) DO UPDATE SET
  display_name = excluded.display_name, protocol = excluded.protocol,
  base_url = excluded.base_url, api_key_cipher = excluded.api_key_cipher,
  api_key_hint = excluded.api_key_hint, enabled = excluded.enabled,
  key_optional = 1, models_from_upstream = 1, updated_at = excluded.updated_at`,
		node.Slug, node.Name, nodeCatalogProtocol(node.Protocol), node.BaseURL, cipher, hint,
		boolInt(node.Enabled), node.UpdatedAt); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM models WHERE provider_slug = ?`, node.Slug); err != nil {
		return err
	}
	for _, upstreamID := range node.Models {
		kind := catalog.KindFromID(upstreamID)
		inputs, outputs := catalog.Modalities(upstreamID, kind)
		facts := catalog.LookupFacts(upstreamID)
		on, known := active[upstreamID]
		if !known {
			on = 1
		}
		if _, err := tx.Exec(`
INSERT INTO models (id, provider_slug, upstream_id, display_name, description,
  context_window, max_output_tokens, input_usd_per_million, output_usd_per_million,
  knowledge_cutoff, reasoning, kind, inputs, outputs, active)
VALUES (?, ?, ?, ?, 'Custom provider model.', ?, ?, ?, ?, '', 0, ?, ?, ?, ?)`,
			node.Slug+"/"+upstreamID, node.Slug, upstreamID, upstreamID,
			facts.ContextWindow, facts.MaxOutput, facts.InputUSDPerMillion, facts.OutputUSDPerMillion,
			kind, inputs, outputs, on); err != nil {
			return err
		}
	}
	if err := syncNodeAccount(tx, node, cipher, hint); err != nil {
		return err
	}
	return tx.Commit()
}

// syncNodeAccount keeps the node's primary provider account in step with
// the node key, so account expansion and the providers list agree. Extra
// accounts added through the accounts API are left alone.
func syncNodeAccount(tx *sql.Tx, node ProviderNode, cipher, hint string) error {
	var id string
	err := tx.QueryRow(`
SELECT id FROM provider_accounts WHERE provider_slug = ? ORDER BY priority, created_at, id LIMIT 1`,
		node.Slug).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		if cipher == "" {
			return nil
		}
		accountID, err := newAccountID()
		if err != nil {
			return err
		}
		_, err = tx.Exec(`
INSERT INTO provider_accounts (id, provider_slug, name, api_key_cipher, api_key_hint, priority, enabled, created_at, updated_at)
VALUES (?, ?, ?, ?, ?, 0, 1, ?, ?)`,
			accountID, node.Slug, node.Name, cipher, hint, node.CreatedAt, node.UpdatedAt)
		return err
	}
	if err != nil {
		return err
	}
	_, err = tx.Exec(`
UPDATE provider_accounts SET name = ?, api_key_cipher = ?, api_key_hint = ?, enabled = 1, updated_at = ?
WHERE id = ?`, node.Name, cipher, hint, node.UpdatedAt, id)
	return err
}

// customNodeSlugs is the set of provider slugs owned by custom nodes.
func (s *Store) customNodeSlugs() (map[string]bool, error) {
	rows, err := s.db.Query(`SELECT slug FROM provider_nodes`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]bool{}
	for rows.Next() {
		var slug string
		if err := rows.Scan(&slug); err != nil {
			return nil, err
		}
		out[slug] = true
	}
	return out, rows.Err()
}
