package exec

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"runtime"
	"strings"
	"time"
)

// Zed IDE stores LLM provider API keys in the OS keychain. Import is a
// two-step flow like OmniRoute's: discover returns candidates with a
// fingerprint (never the token), the user confirms, and import re-reads
// the keychain and saves only the confirmed credentials.
//
// Keychain access uses the platform CLI, no shell:
//   macOS:   security find-generic-password -s <service> [-w]
//   Linux:   secret-tool search --all service <service>   (libsecret)
//   Windows: PowerShell Get-StoredCredential when the CredentialManager
//            module is present; cmdkey can list targets but cannot read
//            passwords, so without the module the error says to paste.

type ZedCredential struct {
	Provider string `json:"provider"` // wowrouter slug the key belongs to
	Service  string `json:"service"`
	Account  string `json:"account"`
	Token    string `json:"-"`
}

// Fingerprint identifies a credential without exposing it:
// first 16 hex chars of sha256(service|account|token).
func (c ZedCredential) Fingerprint() string {
	sum := sha256.Sum256([]byte(c.Service + "|" + c.Account + "|" + c.Token))
	return hex.EncodeToString(sum[:])[:16]
}

var zedServicePatterns = []string{
	"zed-openai", "ai.zed.openai", "zed.openai", "Zed-OpenAI",
	"zed-anthropic", "ai.zed.anthropic", "zed.anthropic", "Zed-Anthropic",
	"zed-google", "ai.zed.google", "zed.google", "Zed-Google",
	"zed-mistral", "ai.zed.mistral", "zed.mistral", "Zed-Mistral",
	"zed-xai", "ai.zed.xai", "zed.xai", "Zed-xAI",
	"zed-openrouter", "ai.zed.openrouter", "zed.openrouter", "Zed-OpenRouter",
	"zed-deepseek", "ai.zed.deepseek", "zed.deepseek", "Zed-DeepSeek",
}

// zedProviderSlug maps a keychain service/account to a wowrouter provider.
func zedProviderSlug(service, account string) string {
	lower := strings.ToLower(service + " " + account)
	switch {
	case strings.Contains(lower, "openrouter"):
		return "openrouter"
	case strings.Contains(lower, "anthropic"):
		return "anthropic"
	case strings.Contains(lower, "openai"):
		return "openai"
	case strings.Contains(lower, "google") || strings.Contains(lower, "gemini"):
		return "gemini"
	case strings.Contains(lower, "mistral"):
		return "mistral"
	case strings.Contains(lower, "deepseek"):
		return "deepseek"
	case strings.Contains(lower, "xai") || strings.Contains(lower, "x-ai"):
		return "xai"
	}
	return ""
}

// zedRunCommand is replaced in tests.
var zedRunCommand = func(ctx context.Context, name string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, name, args...).Output()
	return string(out), err
}

func zedInstalled() bool {
	for _, candidate := range []string{
		homeJoin(".config", "zed"),
		homeJoin("Library", "Application Support", "Zed"),
		homeJoin("AppData", "Roaming", "Zed"),
	} {
		if candidate == "" {
			continue
		}
		if info, err := os.Stat(candidate); err == nil && info.IsDir() {
			return true
		}
	}
	if _, found := lookPath("zed"); found {
		return true
	}
	return false
}

// ZedInstalled reports whether Zed looks installed/configured here.
func ZedInstalled() bool { return zedInstalled() }

// ZedInDocker reports whether the host keychain is unreachable.
func ZedInDocker() bool {
	if _, err := os.Stat("/.dockerenv"); err == nil {
		return true
	}
	return os.Getenv("WOWROUTER_IN_DOCKER") == "1"
}

// DiscoverZedCredentials reads Zed's provider keys from the OS keychain.
func DiscoverZedCredentials(ctx context.Context) ([]ZedCredential, error) {
	switch runtime.GOOS {
	case "darwin":
		return discoverZedMacOS(ctx)
	case "windows":
		return discoverZedWindows(ctx)
	default:
		return discoverZedLinux(ctx)
	}
}

func dedupeZedCredentials(in []ZedCredential) []ZedCredential {
	seen := map[string]bool{}
	var out []ZedCredential
	for _, cred := range in {
		if cred.Token == "" || cred.Provider == "" {
			continue
		}
		key := cred.Provider + ":" + cred.Token
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, cred)
	}
	return out
}

var macAccountPattern = regexp.MustCompile(`"acct"<blob>="([^"]*)"`)

func discoverZedMacOS(ctx context.Context) ([]ZedCredential, error) {
	bin := os.Getenv("WOWROUTER_SECURITY_BIN")
	if bin == "" {
		bin = "security"
	}
	var out []ZedCredential
	for _, service := range zedServicePatterns {
		attrs, err := zedRunCommand(ctx, bin, "find-generic-password", "-s", service)
		if err != nil {
			continue
		}
		account := ""
		if match := macAccountPattern.FindStringSubmatch(attrs); match != nil {
			account = match[1]
		}
		password, err := zedRunCommand(ctx, bin, "find-generic-password", "-s", service, "-w")
		if err != nil {
			continue
		}
		token := strings.TrimSpace(password)
		if token == "" {
			continue
		}
		out = append(out, ZedCredential{
			Provider: zedProviderSlug(service, account),
			Service:  service, Account: account, Token: token,
		})
	}
	return dedupeZedCredentials(out), nil
}

// parseSecretToolSearch parses `secret-tool search --all` output blocks:
// label, secret, created, modified, schema, attribute.service/account.
func parseSecretToolSearch(output, service string) []ZedCredential {
	var out []ZedCredential
	var secret, account, svc string
	flush := func() {
		if secret != "" {
			name := svc
			if name == "" {
				name = service
			}
			out = append(out, ZedCredential{
				Provider: zedProviderSlug(name, account),
				Service:  name, Account: account, Token: secret,
			})
		}
		secret, account, svc = "", "", ""
	}
	for _, line := range strings.Split(output, "\n") {
		line = strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(line, "label ="):
			flush()
		case strings.HasPrefix(line, "secret ="):
			secret = strings.TrimSpace(strings.TrimPrefix(line, "secret ="))
		case strings.HasPrefix(line, "attribute.account ="):
			account = strings.TrimSpace(strings.TrimPrefix(line, "attribute.account ="))
		case strings.HasPrefix(line, "attribute.service ="):
			svc = strings.TrimSpace(strings.TrimPrefix(line, "attribute.service ="))
		}
	}
	flush()
	return out
}

func discoverZedLinux(ctx context.Context) ([]ZedCredential, error) {
	bin := os.Getenv("WOWROUTER_SECRET_TOOL_BIN")
	if bin == "" {
		bin = "secret-tool"
	}
	if _, found := lookPath(bin); !found {
		return nil, fmt.Errorf(
			"secret-tool is not installed, so the GNOME keyring cannot be read; install libsecret-tools or paste the provider keys manually")
	}
	var out []ZedCredential
	for _, service := range zedServicePatterns {
		output, err := zedRunCommand(ctx, bin, "search", "--all", "service", service)
		if err != nil || strings.TrimSpace(output) == "" {
			continue
		}
		out = append(out, parseSecretToolSearch(output, service)...)
	}
	return dedupeZedCredentials(out), nil
}

func discoverZedWindows(ctx context.Context) ([]ZedCredential, error) {
	// Get-StoredCredential (CredentialManager module) can read passwords;
	// cmdkey cannot. Try the module first, per service pattern.
	var out []ZedCredential
	moduleWorked := false
	for _, service := range zedServicePatterns {
		script := fmt.Sprintf(
			"$c = Get-StoredCredential -Target '%s' -ErrorAction Stop; "+
				"if ($c) { Write-Output $c.UserName; Write-Output $c.GetNetworkCredential().Password }",
			service)
		output, err := zedRunCommand(ctx, "powershell", "-NoProfile", "-NonInteractive", "-Command", script)
		if err != nil {
			continue
		}
		moduleWorked = true
		lines := strings.Split(strings.TrimSpace(output), "\n")
		if len(lines) >= 2 {
			account := strings.TrimSpace(lines[0])
			token := strings.TrimSpace(lines[1])
			if token != "" {
				out = append(out, ZedCredential{
					Provider: zedProviderSlug(service, account),
					Service:  service, Account: account, Token: token,
				})
			}
		}
	}
	if !moduleWorked && len(out) == 0 {
		return nil, fmt.Errorf(
			"Windows Credential Manager passwords cannot be read with cmdkey; install the CredentialManager PowerShell module (Install-Module CredentialManager) or paste the provider keys manually")
	}
	return dedupeZedCredentials(out), nil
}
