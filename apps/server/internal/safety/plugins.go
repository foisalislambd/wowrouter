package safety

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// Manifest is a plugin's manifest.json. Plugins are external processes
// speaking JSON over stdio; no plugin code is loaded in-process.
type Manifest struct {
	Name        string   `json:"name"`
	Version     string   `json:"version"`
	Description string   `json:"description,omitempty"`
	Permissions []string `json:"permissions"`
	// Command is the argv to run, relative to the plugin folder. The
	// first element must stay inside the plugin folder.
	Command []string `json:"command"`
	// TimeoutSec bounds one run; 0 means the default, capped at 60.
	TimeoutSec int `json:"timeoutSec,omitempty"`
}

// Plugin is one discovered plugin folder plus its enable state.
type Plugin struct {
	Manifest Manifest `json:"manifest"`
	Dir      string   `json:"dir"`
	Enabled  bool     `json:"enabled"`
	Error    string   `json:"error,omitempty"`
}

const (
	defaultPluginTimeout = 10 * time.Second
	maxPluginTimeout     = 60 * time.Second
	maxPluginOutput      = 1 << 20
)

// DiscoverPlugins scans dir (a local folder the user chose in Settings)
// for plugin subfolders containing manifest.json. A missing folder is an
// error the panel can show; malformed manifests are listed with Error set
// instead of being silently dropped.
func DiscoverPlugins(dir string, enabled []string) ([]Plugin, error) {
	if strings.TrimSpace(dir) == "" {
		return []Plugin{}, nil
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, fmt.Errorf("plugin folder cannot be read: %w", err)
	}
	on := map[string]bool{}
	for _, name := range enabled {
		on[name] = true
	}
	out := []Plugin{}
	root, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return nil, fmt.Errorf("plugin folder cannot be resolved: %w", err)
	}
	for _, entry := range entries {
		pluginDir := filepath.Join(dir, entry.Name())
		info, statErr := os.Stat(pluginDir)
		if statErr != nil || !info.IsDir() {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(pluginDir, "manifest.json"))
		if err != nil {
			continue // not a plugin folder
		}
		plugin := Plugin{Dir: pluginDir}
		if err := withinDir(root, pluginDir); err != nil {
			plugin.Manifest.Name = entry.Name()
			plugin.Error = err.Error()
		} else if err := json.Unmarshal(raw, &plugin.Manifest); err != nil {
			plugin.Manifest.Name = entry.Name()
			plugin.Error = "manifest.json is not valid JSON: " + err.Error()
		} else if err := validateManifest(plugin.Manifest); err != nil {
			plugin.Error = err.Error()
		}
		if plugin.Manifest.Permissions == nil {
			plugin.Manifest.Permissions = []string{}
		}
		plugin.Enabled = plugin.Error == "" && on[plugin.Manifest.Name]
		out = append(out, plugin)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Manifest.Name < out[j].Manifest.Name })
	return out, nil
}

// withinDir reports whether target stays inside root after symlink resolution.
func withinDir(root, target string) error {
	resolvedRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return fmt.Errorf("plugin folder cannot be resolved: %w", err)
	}
	resolved, err := filepath.EvalSymlinks(target)
	if err != nil {
		return fmt.Errorf("path cannot be resolved: %w", err)
	}
	rel, err := filepath.Rel(resolvedRoot, resolved)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return fmt.Errorf("plugin path escapes the plugin folder")
	}
	return nil
}

func validateManifest(m Manifest) error {
	if strings.TrimSpace(m.Name) == "" {
		return fmt.Errorf("manifest name is required")
	}
	if strings.TrimSpace(m.Version) == "" {
		return fmt.Errorf("manifest version is required")
	}
	if len(m.Command) == 0 || strings.TrimSpace(m.Command[0]) == "" {
		return fmt.Errorf("manifest command is required")
	}
	if filepath.IsAbs(m.Command[0]) {
		return fmt.Errorf("manifest command must be relative to the plugin folder")
	}
	clean := filepath.Clean(m.Command[0])
	if clean == ".." || strings.HasPrefix(clean, ".."+string(filepath.Separator)) {
		return fmt.Errorf("manifest command must stay inside the plugin folder")
	}
	return nil
}

// RunPlugin runs one enabled plugin: JSON {"input": ...} on stdin, one
// JSON value on stdout. Disabled, unknown, or broken plugins never run.
func RunPlugin(ctx context.Context, dir string, enabled []string, name string, input json.RawMessage) (json.RawMessage, error) {
	plugins, err := DiscoverPlugins(dir, enabled)
	if err != nil {
		return nil, err
	}
	var found *Plugin
	for i := range plugins {
		if plugins[i].Manifest.Name == name {
			found = &plugins[i]
			break
		}
	}
	if found == nil {
		return nil, fmt.Errorf("plugin %q was not found in the plugin folder", name)
	}
	if found.Error != "" {
		return nil, fmt.Errorf("plugin %q cannot run: %s", name, found.Error)
	}
	if !found.Enabled {
		return nil, fmt.Errorf("plugin %q is not enabled; enable it in Settings first", name)
	}
	timeout := defaultPluginTimeout
	if found.Manifest.TimeoutSec > 0 {
		timeout = time.Duration(found.Manifest.TimeoutSec) * time.Second
		if timeout > maxPluginTimeout {
			timeout = maxPluginTimeout
		}
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	if len(input) == 0 {
		input = json.RawMessage("null")
	}
	payload, err := json.Marshal(map[string]json.RawMessage{"input": input})
	if err != nil {
		return nil, err
	}
	argv := append([]string{filepath.Join(found.Dir, found.Manifest.Command[0])}, found.Manifest.Command[1:]...)
	root, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return nil, fmt.Errorf("plugin folder cannot be resolved: %w", err)
	}
	if err := withinDir(root, found.Dir); err != nil {
		return nil, err
	}
	if err := withinDir(root, argv[0]); err != nil {
		return nil, fmt.Errorf("plugin %q command escapes the plugin folder", name)
	}
	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
	cmd.Dir = found.Dir
	cmd.Stdin = bytes.NewReader(payload)
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "WOWROUTER_PLUGIN=" + found.Manifest.Name}
	var stdout, stderr cappedBuffer
	stdout.cap = maxPluginOutput
	stderr.cap = 64 << 10
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		if ctx.Err() == context.DeadlineExceeded {
			return nil, fmt.Errorf("plugin %q timed out after %s", name, timeout)
		}
		return nil, fmt.Errorf("plugin %q failed: %v: %s", name, err, strings.TrimSpace(stderr.String()))
	}
	if stdout.overflow {
		return nil, fmt.Errorf("plugin %q output exceeded %d bytes", name, maxPluginOutput)
	}
	out := bytes.TrimSpace(stdout.Bytes())
	if len(out) == 0 {
		return json.RawMessage("null"), nil
	}
	if !json.Valid(out) {
		return nil, fmt.Errorf("plugin %q did not return JSON on stdout", name)
	}
	return json.RawMessage(out), nil
}

// cappedBuffer keeps at most cap bytes and remembers overflow.
type cappedBuffer struct {
	buf      bytes.Buffer
	cap      int
	overflow bool
}

func (b *cappedBuffer) Write(p []byte) (int, error) {
	if b.buf.Len()+len(p) > b.cap {
		b.overflow = true
		keep := b.cap - b.buf.Len()
		if keep > 0 {
			b.buf.Write(p[:keep])
		}
		return len(p), nil
	}
	return b.buf.Write(p)
}

func (b *cappedBuffer) Bytes() []byte  { return b.buf.Bytes() }
func (b *cappedBuffer) String() string { return b.buf.String() }
