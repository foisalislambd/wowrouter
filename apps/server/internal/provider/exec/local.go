package exec

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// LocalInfo describes a provider that runs a program on this machine, so the
// panel can show install and login steps and a Test connection result.
// Auth is "local-cli" (the program owns its login), "keychain-import",
// "oauth", "token-paste", or "media".
type LocalInfo struct {
	Slug    string   `json:"slug"`
	Auth    string   `json:"auth"`
	Binary  string   `json:"binary,omitempty"`
	Install string   `json:"install"`
	Login   string   `json:"login"`
	Models  []string `json:"models,omitempty"`
}

// LocalProviders lists the local and media providers this package speaks.
// The lead wires these slugs to ProtocolExecutor (chat) or ProtocolMedia
// (renderhour, adobe-firefly) in the catalog; zed is import-only.
func LocalProviders() []LocalInfo {
	return []LocalInfo{
		{Slug: "auggie", Auth: "local-cli", Binary: "auggie",
			Install: "Install the Augment CLI from https://augmentcode.com (binary: auggie), or set AUGGIE_BIN to its path.",
			Login:   "Run `auggie login` once. WowRouter stores no Augment credential.",
			Models:  auggieModels},
		{Slug: "codex-app-server", Auth: "local-cli", Binary: "codex",
			Install: "Install the Codex CLI (binary: codex), or set CODEX_BIN. Or point WOWROUTER_CODEX_APPSERVER_WS at a running `codex app-server --listen ws://... --ws-auth capability-token` and set WOWROUTER_CODEX_APPSERVER_WS_TOKEN (or _TOKEN_FILE).",
			Login:   "Run `codex login` once; the app-server owns and refreshes ~/.codex/auth.json.",
			Models:  []string{"gpt-5.6-sol", "gpt-5.6-terra", "gpt-5.6-luna", "gpt-5.5", "gpt-5.4", "gpt-5.4-mini"}},
		{Slug: "devin-cli", Auth: "local-cli", Binary: "devin",
			Install: "Install the Devin CLI from https://cli.devin.ai (binary: devin), or set CLI_DEVIN_BIN.",
			Login:   "Run `devin auth login`, or paste a WINDSURF_API_KEY as the account key.",
			Models:  devinModels},
		{Slug: "devin-cli-agentic", Auth: "local-cli", Binary: "devin",
			Install: "Install the Devin CLI from https://cli.devin.ai (binary: devin), or set CLI_DEVIN_AGENTIC_BIN. Set DEVIN_AGENTIC_HOME to an absolute path inside a .sandbox directory (the isolated bridge home).",
			Login:   "Log in inside the isolated home: HOME=$DEVIN_AGENTIC_HOME devin auth login. Host credentials are never imported.",
			Models:  devinModels},
		{Slug: "zcode", Auth: "local-cli", Binary: "zcode",
			Install: "Install ZCode from https://zcode.z.ai (its app-server runtime in ~/.zcode/server is used when present), or set ZCODE_BIN / ZCODE_ARGS.",
			Login:   "Sign in inside ZCode with the GLM Coding Plan (builtin:zai-coding-plan). WowRouter stores no Z.ai credential.",
			Models:  zcodeModels},
		{Slug: "zed", Auth: "keychain-import",
			Install: "Install Zed from https://zed.dev and add provider API keys in Zed's AI settings; Zed stores them in the OS keychain.",
			Login:   "Use Import on this page: POST /api/providers/zed/discover lists keychain credentials (fingerprints only), then POST /api/providers/zed/import with the confirmed list saves them as accounts on their own providers. In Docker the host keychain is unreachable; paste keys manually instead."},
		{Slug: "qwenwork-enterprise", Auth: "oauth",
			Install: "No local program. Set the enterprise host in the saved credential JSON (enterpriseHost) or QWENWORK_ENTERPRISE_HOST.",
			Login:   "Sign in with QwenWork, or paste an access token. The credential JSON may carry userId, machineId and email from the device sign-in.",
			Models:  []string{"flash", "pro", "qwen3.8-max-preview"}},
		{Slug: "renderhour", Auth: "media",
			Install: "No local program. Image, video and speech generation only; there is no chat model.",
			Login:   "Sign in with RenderHour (OAuth) or paste an rh_ API key. Call POST /v1/images/generations or /v1/videos/generations.",
			Models:  renderhourImageModels},
		{Slug: "adobe-firefly", Auth: "media",
			Install: "No local program. Image generation only; there is no chat model.",
			Login:   "On firefly.adobe.com (signed in) open DevTools > Network, click a firefly-3p.ff.adobe.io request, and paste the Authorization token after 'Bearer ' (starts with eyJ). A second line with the x-arp-session-id value or the full Cookie header helps when Adobe answers 408. Call POST /v1/images/generations.",
			Models:  fireflyImageModels},
		{Slug: "kilocode", Auth: "oauth",
			Install: "No local program and no OAuth client id: Kilo's device sign-in needs none (OmniRoute ships none either).",
			Login:   "Use Sign in (device code), or paste a Kilo API key from app.kilo.ai as the account key. KILOCODE_OAUTH_CLIENT_ID is not required."},
	}
}

// DetectLocal reports whether a local provider binary is present.
func DetectLocal(slug string) (path string, found bool) {
	switch slug {
	case "auggie":
		path, found = resolveAuggieBin()
	case "codex-app-server":
		if os.Getenv("WOWROUTER_CODEX_APPSERVER_WS") != "" || os.Getenv("OMNIROUTE_CODEX_APPSERVER_WS") != "" {
			return "websocket app-server", true
		}
		path, found = resolveCodexBin()
	case "devin-cli", "devin-cli-agentic":
		path, found = resolveDevinBin(slug == "devin-cli-agentic")
	case "zcode":
		cmd, _ := zcodeCommand()
		path, found = lookPath(cmd)
	case "zed":
		return "", zedInstalled()
	}
	return path, found
}

func lookPath(name string) (string, bool) {
	if strings.ContainsRune(name, os.PathSeparator) {
		if info, err := os.Stat(name); err == nil && !info.IsDir() {
			return name, true
		}
		return name, false
	}
	path, err := exec.LookPath(name)
	if err != nil {
		return name, false
	}
	return path, true
}

// firstExisting returns the first candidate file that exists.
func firstExisting(candidates ...string) string {
	for _, candidate := range candidates {
		if candidate == "" {
			continue
		}
		if info, err := os.Stat(candidate); err == nil && !info.IsDir() {
			return candidate
		}
	}
	return ""
}

func homeJoin(parts ...string) string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return ""
	}
	return filepath.Join(append([]string{home}, parts...)...)
}

// missingBinary is the clear, actionable error for an absent local program.
func missingBinary(name, install, login string) (int, error) {
	return http.StatusServiceUnavailable, fmt.Errorf(
		"%s binary not found on this machine. %s %s", name, install, login)
}

// flattenPrompt renders the whole conversation as one prompt, the way the
// local CLI executors in OmniRoute do.
func flattenPrompt(body []byte) string {
	var doc struct {
		Messages []struct {
			Role    string          `json:"role"`
			Content json.RawMessage `json:"content"`
		} `json:"messages"`
	}
	if json.Unmarshal(body, &doc) != nil {
		return "(empty)"
	}
	var lines []string
	for _, message := range doc.Messages {
		text := messageText(message.Content)
		if strings.TrimSpace(text) == "" {
			continue
		}
		label := "User"
		switch message.Role {
		case "system", "developer":
			label = "System"
		case "assistant":
			label = "Assistant"
		case "tool":
			label = "Tool"
		}
		lines = append(lines, "["+label+"]\n"+text)
	}
	if len(lines) == 0 {
		return "(empty)"
	}
	return strings.Join(lines, "\n\n")
}

func envDuration(name string, fallback time.Duration) time.Duration {
	if raw := strings.TrimSpace(os.Getenv(name)); raw != "" {
		var ms int64
		if _, err := fmt.Sscan(raw, &ms); err == nil && ms > 0 {
			return time.Duration(ms) * time.Millisecond
		}
	}
	return fallback
}

// runTextPipe runs a one-shot CLI that reads the prompt on stdin and prints
// the answer on stdout. No shell: argv is a fixed list.
func runTextPipe(ctx context.Context, bin string, args []string, env []string, prompt string) (string, string, error) {
	if err := PermitLocalCLI(ctx, bin); err != nil {
		return "", "", err
	}
	cmd := exec.CommandContext(ctx, bin, args...)
	if env != nil {
		cmd.Env = env
	}
	cmd.Stdin = strings.NewReader(prompt)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	return stdout.String(), tail(stderr.String(), 2000), err
}

func tail(text string, limit int) string {
	text = strings.TrimSpace(text)
	if len(text) > limit {
		return text[len(text)-limit:]
	}
	return text
}

func isNotFound(err error, stderr string) bool {
	if err == nil {
		return false
	}
	lower := strings.ToLower(err.Error() + " " + stderr)
	return strings.Contains(lower, "executable file not found") ||
		strings.Contains(lower, "no such file") ||
		strings.Contains(lower, "command not found") ||
		strings.Contains(lower, "is not recognized as an internal or external command")
}

func isWindows() bool { return runtime.GOOS == "windows" }
