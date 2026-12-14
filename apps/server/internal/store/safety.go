package store

import (
	"encoding/json"
	"net"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
)

// Safety-gated features (MITM proxy, service relay, plugins, shell launch,
// radar) are all off by default. They live in one JSON row in app_settings
// under the key below; a missing row means every feature is off.
const settingSafety = "safety_settings"

// SafetySettings is the Settings contract for the safety-gated features.
// The panel reads and writes exactly this shape via /api/safety/settings.
type SafetySettings struct {
	// MITM / TLS interception proxy + traffic capture.
	MitmEnabled bool   `json:"mitmEnabled"`
	MitmBind    string `json:"mitmBind"` // default "127.0.0.1"
	MitmPort    int    `json:"mitmPort"` // default 8899

	// Embedded service reverse proxy + 1Proxy relay. Only these hosts may
	// be proxied; an empty list proxies nothing. Entries are "host",
	// "host:port", or "*.suffix".
	RelayEnabled    bool     `json:"relayEnabled"`
	RelayAllowHosts []string `json:"relayAllowHosts"`

	// Plugin system. Plugins load only from PluginDir (a local folder the
	// user picks) and run only when named in EnabledPlugins.
	PluginsEnabled bool     `json:"pluginsEnabled"`
	PluginDir      string   `json:"pluginDir"`
	EnabledPlugins []string `json:"enabledPlugins"`

	// Shell launch for CLI/ACP/conductor agents. Only these absolute
	// binary paths may run.
	ShellEnabled       bool     `json:"shellEnabled"`
	ShellAllowBinaries []string `json:"shellAllowBinaries"`

	// Local CLI executors (Auggie, Codex app-server, Devin CLI, ZCode)
	// spawn a binary on a chat request. Off by default. A chat call may
	// launch a binary only when this is on and the resolved path is on
	// LocalCLIAllowBinaries, or on the shell allow-list while shell is on.
	LocalCLIEnabled       bool     `json:"localCliEnabled"`
	LocalCLIAllowBinaries []string `json:"localCliAllowBinaries"`

	// Radar / leaderboard / gamification. Stats are computed locally from
	// usage. Sharing off the machine is a separate opt-in and posts only
	// to RadarShareURL.
	RadarEnabled      bool   `json:"radarEnabled"`
	RadarShareEnabled bool   `json:"radarShareEnabled"`
	RadarShareURL     string `json:"radarShareUrl"`
}

// DefaultSafetySettings returns every feature off, bound to localhost.
func DefaultSafetySettings() SafetySettings {
	return SafetySettings{
		MitmBind:              "127.0.0.1",
		MitmPort:              8899,
		RelayAllowHosts:       []string{},
		EnabledPlugins:        []string{},
		ShellAllowBinaries:    []string{},
		LocalCLIAllowBinaries: []string{},
	}
}

// SafetySettings returns the saved safety settings. Missing rows mean off.
func (s *Store) SafetySettings() (SafetySettings, error) {
	out := DefaultSafetySettings()
	raw, err := s.setting(settingSafety)
	if err != nil || raw == "" {
		return out, err
	}
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		return DefaultSafetySettings(), nil
	}
	return normalizeSafety(out), nil
}

// SaveSafetySettings validates and stores the safety settings.
func (s *Store) SaveSafetySettings(in SafetySettings) (SafetySettings, error) {
	out := normalizeSafety(in)
	if ip := net.ParseIP(out.MitmBind); ip == nil {
		return SafetySettings{}, errString("mitmBind must be an IP address, for example 127.0.0.1")
	}
	if out.MitmPort < 1 || out.MitmPort > 65535 {
		return SafetySettings{}, errString("mitmPort must be from 1 to 65535")
	}
	for _, host := range out.RelayAllowHosts {
		if !validAllowHost(host) {
			return SafetySettings{}, errString("relayAllowHosts entry is not a host, host:port, or *.suffix: " + host)
		}
	}
	if out.PluginDir != "" && !filepath.IsAbs(out.PluginDir) {
		return SafetySettings{}, errString("pluginDir must be an absolute path")
	}
	for _, bin := range out.ShellAllowBinaries {
		if !filepath.IsAbs(bin) {
			return SafetySettings{}, errString("shellAllowBinaries entries must be absolute paths: " + bin)
		}
	}
	if out.RadarShareURL != "" {
		u, err := url.Parse(out.RadarShareURL)
		if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
			return SafetySettings{}, errString("radarShareUrl must be an http(s) URL")
		}
	}
	if out.RadarShareEnabled && out.RadarShareURL == "" {
		return SafetySettings{}, errString("radarShareUrl is required before radar sharing can be enabled")
	}
	for _, bin := range out.LocalCLIAllowBinaries {
		if !filepath.IsAbs(bin) {
			return SafetySettings{}, errString("localCliAllowBinaries entries must be absolute paths: " + bin)
		}
	}
	if safetyFeatureOn(out) {
		locked, err := s.PanelAuthEnabled()
		if err != nil {
			return SafetySettings{}, err
		}
		if !locked {
			return SafetySettings{}, errString("set a panel password before enabling shell, plugins, MITM, relay, radar, or local CLI executors")
		}
	}
	raw, err := json.Marshal(out)
	if err != nil {
		return SafetySettings{}, err
	}
	if err := s.setSetting(settingSafety, string(raw)); err != nil {
		return SafetySettings{}, err
	}
	return out, nil
}

func normalizeSafety(in SafetySettings) SafetySettings {
	if strings.TrimSpace(in.MitmBind) == "" {
		in.MitmBind = "127.0.0.1"
	}
	if in.MitmPort == 0 {
		in.MitmPort = 8899
	}
	in.RelayAllowHosts = cleanList(in.RelayAllowHosts, func(v string) string {
		return strings.ToLower(strings.TrimSpace(v))
	})
	in.EnabledPlugins = cleanList(in.EnabledPlugins, strings.TrimSpace)
	in.ShellAllowBinaries = cleanList(in.ShellAllowBinaries, func(v string) string {
		return filepath.Clean(strings.TrimSpace(v))
	})
	in.LocalCLIAllowBinaries = cleanList(in.LocalCLIAllowBinaries, func(v string) string {
		return filepath.Clean(strings.TrimSpace(v))
	})
	in.PluginDir = strings.TrimSpace(in.PluginDir)
	in.RadarShareURL = strings.TrimSpace(in.RadarShareURL)
	return in
}

func cleanList(in []string, clean func(string) string) []string {
	out := []string{}
	seen := map[string]bool{}
	for _, v := range in {
		v = clean(v)
		if v == "" || v == "." || seen[v] {
			continue
		}
		seen[v] = true
		out = append(out, v)
	}
	return out
}

func safetyFeatureOn(cfg SafetySettings) bool {
	return cfg.MitmEnabled || cfg.RelayEnabled || cfg.PluginsEnabled || cfg.ShellEnabled ||
		cfg.RadarEnabled || cfg.RadarShareEnabled || cfg.LocalCLIEnabled
}

func validAllowHost(host string) bool {
	h := strings.TrimPrefix(host, "*.")
	if h == "" || strings.ContainsAny(h, "/\\@ \t") {
		return false
	}
	if name, port, err := net.SplitHostPort(h); err == nil {
		if name == "" {
			return false
		}
		n, err := strconv.Atoi(port)
		return err == nil && n >= 1 && n <= 65535
	}
	return !strings.Contains(h, ":")
}
