package safety

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// ShellResult is the captured output of one allow-listed command.
type ShellResult struct {
	Command    string `json:"command"`
	ExitCode   int    `json:"exitCode"`
	Stdout     string `json:"stdout"`
	Stderr     string `json:"stderr"`
	Truncated  bool   `json:"truncated"`
	DurationMS int    `json:"durationMs"`
}

const (
	defaultShellTimeout = 120 * time.Second
	maxShellTimeout     = 600 * time.Second
	maxShellOutput      = 256 << 10
)

// ShellAllowed reports whether binary is on the allow-list. Matching is
// exact on the cleaned absolute path; PATH lookup is never used, so a
// same-named binary elsewhere cannot slip in.
func ShellAllowed(allow []string, binary string) bool {
	if !filepath.IsAbs(binary) {
		return false
	}
	binary = filepath.Clean(binary)
	for _, entry := range allow {
		if filepath.Clean(entry) == binary {
			return true
		}
	}
	return false
}

// ShellPreview renders the exact command line for user confirmation
// before the first run. Arguments are quoted, never shell-interpreted.
func ShellPreview(binary string, args []string) string {
	parts := make([]string, 0, len(args)+1)
	parts = append(parts, quoteArg(binary))
	for _, arg := range args {
		parts = append(parts, quoteArg(arg))
	}
	return strings.Join(parts, " ")
}

func quoteArg(arg string) string {
	if arg != "" && !strings.ContainsAny(arg, " \t\"'\\$`!&|;<>()") {
		return arg
	}
	return "'" + strings.ReplaceAll(arg, "'", `'\''`) + "'"
}

// RunShell runs one allow-listed binary directly (no shell), capturing
// capped output with a timeout. Callers must have shown ShellPreview and
// received confirmation before the first run of a command.
func RunShell(ctx context.Context, allow []string, binary string, args []string, timeoutSec int) (ShellResult, error) {
	if !ShellAllowed(allow, binary) {
		return ShellResult{}, fmt.Errorf("binary %q is not on the shell allow-list; add it in Settings first", binary)
	}
	info, err := os.Stat(binary)
	if err != nil {
		return ShellResult{}, fmt.Errorf("binary %q cannot be run: %w", binary, err)
	}
	if info.IsDir() {
		return ShellResult{}, fmt.Errorf("binary %q is a directory", binary)
	}
	timeout := defaultShellTimeout
	if timeoutSec > 0 {
		timeout = time.Duration(timeoutSec) * time.Second
		if timeout > maxShellTimeout {
			timeout = maxShellTimeout
		}
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	start := time.Now()
	cmd := exec.CommandContext(ctx, filepath.Clean(binary), args...)
	cmd.Env = shellEnv()
	var stdout, stderr cappedBuffer
	stdout.cap = maxShellOutput
	stderr.cap = maxShellOutput
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	runErr := cmd.Run()
	result := ShellResult{
		Command:    ShellPreview(binary, args),
		Stdout:     stdout.String(),
		Stderr:     stderr.String(),
		Truncated:  stdout.overflow || stderr.overflow,
		DurationMS: int(time.Since(start).Milliseconds()),
	}
	if ctx.Err() == context.DeadlineExceeded {
		result.ExitCode = -1
		return result, fmt.Errorf("command timed out after %s", timeout)
	}
	if runErr != nil {
		if exitErr, ok := runErr.(*exec.ExitError); ok {
			result.ExitCode = exitErr.ExitCode()
			return result, nil
		}
		return result, runErr
	}
	return result, nil
}

// shellEnv is the environment for an allow-listed shell command: the
// process environment minus anything credential-shaped, so running
// e.g. /usr/bin/env cannot print API keys the server was started with.
func shellEnv() []string {
	out := []string{}
	for _, entry := range os.Environ() {
		name, _, _ := strings.Cut(entry, "=")
		upper := strings.ToUpper(name)
		secret := false
		for _, marker := range []string{"KEY", "TOKEN", "SECRET", "PASSWORD", "PASSWD", "CREDENTIAL", "AUTH", "COOKIE", "SESSION"} {
			if strings.Contains(upper, marker) {
				secret = true
				break
			}
		}
		if !secret {
			out = append(out, entry)
		}
	}
	return out
}
