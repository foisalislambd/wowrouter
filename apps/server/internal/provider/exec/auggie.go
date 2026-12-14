package exec

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
)

// Auggie (Augment CLI) is a one-shot stdin/stdout text pipe:
// `auggie --print --model <model> --` with the flattened prompt on stdin.
// Auth belongs to `auggie login`; no credential is stored here.

var auggieModels = []string{
	"sonnet4.6", "fable-5", "haiku4.5", "sonnet4.5", "sonnet4.6-500k",
	"sonnet5-high", "sonnet5-500k", "opus4.5", "opus4.6", "opus4.6-500k",
	"opus4.7", "opus4.7-500k", "opus4.8", "gemini-3.1-pro-preview",
	"gpt5", "gpt5.1", "gpt5.2", "gpt5.4", "gpt5.4-mini", "gpt5.5",
	"gpt5.6-luna", "gpt5.6-sol", "gpt5.6-terra",
	"glm-5.2", "kimi-k2.6", "kimi-k2.7", "prism-a", "prism-b",
}

var auggieAliases = map[string]string{
	"claude-sonnet-4.6":          "sonnet4.6",
	"claude-sonnet-4.6-thinking": "sonnet4.6",
	"claude-opus-4.6":            "opus4.6",
	"claude-haiku-4.5":           "haiku4.5",
	"gemini-3.1-pro":             "gemini-3.1-pro-preview",
	"gemini-3.0-flash":           "gemini-3.1-pro-preview",
	"gpt-5.5-high":               "gpt5.5",
	"gpt-5.5-medium":             "gpt5.5",
	"gpt-5.4-high":               "gpt5.4",
	"gpt-5.4-medium":             "gpt5.4",
}

var auggieQuotaPatterns = []*regexp.Regexp{
	regexp.MustCompile(`(?i)you have run out of usage`),
	regexp.MustCompile(`(?i)run out of usage for`),
	regexp.MustCompile(`(?i)usage limit exceeded`),
}

func resolveAuggieBin() (string, bool) {
	if env := strings.TrimSpace(os.Getenv("AUGGIE_BIN")); env != "" {
		return lookPath(env)
	}
	if env := strings.TrimSpace(os.Getenv("CLI_AUGGIE_BIN")); env != "" {
		return lookPath(env)
	}
	if isWindows() {
		local := os.Getenv("LOCALAPPDATA")
		if local == "" {
			local = homeJoin("AppData", "Local")
		}
		if found := firstExisting(filepath.Join(local, "auggie", "bin", "auggie.exe")); found != "" {
			return found, true
		}
		return lookPath("auggie.cmd")
	}
	if found := firstExisting(
		homeJoin(".local", "share", "auggie", "bin", "auggie"),
		homeJoin(".auggie", "bin", "auggie"),
	); found != "" {
		return found, true
	}
	return lookPath("auggie")
}

var (
	auggieLiveMu     sync.Mutex
	auggieLiveModels map[string]bool
)

// auggieLiveModelList asks the installed CLI which models it knows, once.
// `auggie model list` prints entries like "[sonnet4.6] Claude Sonnet 4.6".
func auggieLiveModelList(ctx context.Context, bin string) map[string]bool {
	auggieLiveMu.Lock()
	defer auggieLiveMu.Unlock()
	if auggieLiveModels != nil {
		return auggieLiveModels
	}
	auggieLiveModels = map[string]bool{}
	probeCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	stdout, _, err := runTextPipe(probeCtx, bin, []string{"model", "list"}, nil, "")
	if err != nil {
		return auggieLiveModels
	}
	for _, line := range strings.Split(stdout, "\n") {
		if start := strings.Index(line, "["); start >= 0 {
			if end := strings.Index(line[start:], "]"); end > 1 {
				auggieLiveModels[line[start+1:start+end]] = true
			}
		}
	}
	return auggieLiveModels
}

// resolveAuggieModel validates the model before it reaches argv: a leading
// "-" would be flag smuggling, and unknown ids are refused.
func resolveAuggieModel(ctx context.Context, bin, model string) (string, error) {
	requested := strings.TrimSpace(model)
	if requested == "" {
		return auggieModels[0], nil
	}
	if strings.HasPrefix(requested, "-") {
		return "", fmt.Errorf("invalid Auggie model %q: model must not start with \"-\"", requested)
	}
	if alias, ok := auggieAliases[requested]; ok {
		return alias, nil
	}
	for _, known := range auggieModels {
		if known == requested {
			return requested, nil
		}
	}
	if auggieLiveModelList(ctx, bin)[requested] {
		return requested, nil
	}
	return "", fmt.Errorf("unknown Auggie model %q. Supported models: %s",
		requested, strings.Join(auggieModels, ", "))
}

func auggieChat(ctx context.Context, model, _ string, body []byte) (int, string, error) {
	bin, found := resolveAuggieBin()
	if !found {
		status, err := missingBinary("auggie",
			"Install the Augment CLI from https://augmentcode.com, or set AUGGIE_BIN to its absolute path.",
			"Then run `auggie login`.")
		return status, "", err
	}
	safeModel, err := resolveAuggieModel(ctx, bin, model)
	if err != nil {
		return http.StatusBadRequest, "", err
	}
	ctx, cancel := context.WithTimeout(ctx, envDuration("AUGGIE_TIMEOUT_MS", 10*time.Minute))
	defer cancel()
	stdout, stderr, err := runTextPipe(ctx, bin,
		[]string{"--print", "--model", safeModel, "--"}, nil, flattenPrompt(body))
	if err != nil {
		if isNotFound(err, stderr) {
			status, missErr := missingBinary("auggie",
				"Install the Augment CLI from https://augmentcode.com, or set AUGGIE_BIN to its absolute path.",
				"Then run `auggie login`.")
			return status, "", missErr
		}
		return http.StatusBadGateway, "", fmt.Errorf("auggie CLI failed: %v%s", err, stderrSuffix(stderr))
	}
	text := strings.TrimSpace(stdout)
	// A quota-exhausted auggie exits 0 and prints the warning as its answer.
	for _, pattern := range auggieQuotaPatterns {
		if pattern.MatchString(text) {
			return http.StatusTooManyRequests, "", fmt.Errorf("auggie quota exhausted: %s", clip([]byte(text)))
		}
	}
	if text == "" {
		return http.StatusBadGateway, "", fmt.Errorf(
			"auggie CLI returned no output; check `auggie login`%s", stderrSuffix(stderr))
	}
	return http.StatusOK, text, nil
}

func stderrSuffix(stderr string) string {
	if stderr == "" {
		return ""
	}
	return ": " + clip([]byte(stderr))
}
