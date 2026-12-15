package assist

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/csv"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Compression modes. The local modes run in-process. llmlingua and omniglyph
// need a model/runtime that is never bundled: they call an optional sidecar
// (WOWROUTER_LLMLINGUA_URL / WOWROUTER_OMNIGLYPH_URL), and llmlingua weights
// can be downloaded on demand into the data dir for that sidecar to load.
// headroom calls the Headroom sidecar (POST /v1/compress, default port 8788)
// and falls back to the local SmartCrusher-style compaction when the sidecar
// is not running and was not explicitly configured.
var Modes = []string{"off", "light", "caveman", "dedup", "headroom", "rtk", "terse", "ultra", "llmlingua", "omniglyph"}

const (
	defaultHeadroomURL = "http://127.0.0.1:8788"
	// LLMLingua-2 TinyBERT ONNX export, the same model OmniRoute registers
	// as its default (57 MB). Downloaded on demand only.
	llmlinguaRepo  = "atjsh/llmlingua-2-js-tinybert-meetingbank"
	llmlinguaLabel = "TinyBERT (57MB, fast — default)"
	sidecarTimeout = 5 * time.Second
)

// DownloadState is the progress of an on-demand model download.
type DownloadState struct {
	Mode    string `json:"mode"`
	State   string `json:"state"` // idle, downloading, done, error
	Bytes   int64  `json:"bytes"`
	Total   int64  `json:"total"`
	Percent int    `json:"percent"`
	Dir     string `json:"dir,omitempty"`
	Error   string `json:"error,omitempty"`
}

// EngineStatus says whether one compression mode can really run right now.
type EngineStatus struct {
	Mode     string         `json:"mode"`
	Ready    bool           `json:"ready"`
	Backend  string         `json:"backend"` // local, sidecar, local-fallback, heuristic-fallback, not-configured
	Detail   string         `json:"detail"`
	HowTo    string         `json:"howTo,omitempty"`
	Download *DownloadState `json:"download,omitempty"`
}

// Compressor runs the sidecar/download-backed modes. The zero value reads
// configuration from the environment on every call.
type Compressor struct {
	DataDir string
	Client  *http.Client
	Env     func(string) string

	mu        sync.Mutex
	downloads map[string]*DownloadState
}

var shared = &Compressor{}

// SetDataDir records where on-demand model weights are downloaded.
// Safe to call while requests are reading engine status.
func SetDataDir(dir string) {
	shared.mu.Lock()
	shared.DataDir = dir
	shared.mu.Unlock()
}

// Shared returns the process-wide compressor.
func Shared() *Compressor { return shared }

func (c *Compressor) env(name string) string {
	if c.Env != nil {
		return strings.TrimSpace(c.Env(name))
	}
	return strings.TrimSpace(os.Getenv(name))
}

func (c *Compressor) client() *http.Client {
	if c.Client != nil {
		return c.Client
	}
	return &http.Client{Timeout: sidecarTimeout}
}

func (c *Compressor) modelDir(mode string) string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.modelDirLocked(mode)
}

// modelDirLocked is modelDir for callers already holding c.mu.
func (c *Compressor) modelDirLocked(mode string) string {
	base := c.DataDir
	if base == "" {
		base = c.env("WOWROUTER_DATA_DIR")
	}
	if base == "" {
		if home, err := os.UserHomeDir(); err == nil {
			base = filepath.Join(home, ".wowrouter")
		}
	}
	return filepath.Join(base, "models", mode)
}

// Statuses reports readiness for every mode, for the panel and CLI.
func (c *Compressor) Statuses() []EngineStatus {
	out := make([]EngineStatus, 0, len(Modes))
	for _, mode := range Modes {
		out = append(out, c.Status(mode))
	}
	return out
}

// Status reports readiness for one mode without calling any sidecar.
func (c *Compressor) Status(mode string) EngineStatus {
	mode = strings.TrimSpace(mode)
	switch mode {
	case "headroom":
		if url := c.env("WOWROUTER_HEADROOM_URL"); url != "" {
			return EngineStatus{Mode: mode, Ready: true, Backend: "sidecar",
				Detail: "Headroom sidecar at " + url + " (POST /v1/compress). A sidecar error is reported, not hidden."}
		}
		return EngineStatus{Mode: mode, Ready: true, Backend: "local-fallback",
			Detail: "No WOWROUTER_HEADROOM_URL set: tries " + defaultHeadroomURL + "/v1/compress, otherwise local SmartCrusher tabular compaction plus sentence pruning.",
			HowTo:  "Run the Headroom sidecar on port 8788 or set WOWROUTER_HEADROOM_URL."}
	case "llmlingua":
		st := EngineStatus{Mode: mode, Download: c.Download(mode)}
		if url := c.env("WOWROUTER_LLMLINGUA_URL"); url != "" {
			st.Ready, st.Backend = true, "sidecar"
			st.Detail = "LLMLingua sidecar at " + url + " (POST /v1/compress)."
			return st
		}
		st.Backend = "heuristic-fallback"
		st.Detail = "Neural LLMLingua is not running: no sidecar configured, so a local token-pruning heuristic (not the BERT model) is used. Weights are never bundled."
		st.HowTo = "Set WOWROUTER_LLMLINGUA_URL to an LLMLingua sidecar, or download the " + llmlinguaLabel + " weights (POST /api/compression/models/llmlingua/download) into " + c.modelDir(mode) + " for the sidecar to load."
		if st.Download != nil && st.Download.State == "done" {
			st.Detail += " Weights are downloaded; a sidecar/ONNX runtime is still required to execute them."
		}
		return st
	case "omniglyph":
		if url := c.env("WOWROUTER_OMNIGLYPH_URL"); url != "" {
			return EngineStatus{Mode: mode, Ready: true, Backend: "sidecar",
				Detail: "OmniGlyph sidecar at " + url + " (POST /v1/compress). Only vision models on the measured allowlist should receive context-as-image."}
		}
		return EngineStatus{Mode: mode, Ready: false, Backend: "not-configured",
			Detail: "OmniGlyph renders context as an image for vision models; that renderer is not bundled and there is no text-only equivalent, so this mode does nothing until a sidecar is configured.",
			HowTo:  "Run an omniglyph sidecar and set WOWROUTER_OMNIGLYPH_URL."}
	default:
		if KnownMode(mode) {
			return EngineStatus{Mode: mode, Ready: true, Backend: "local", Detail: "Runs locally in the router."}
		}
		return EngineStatus{Mode: mode, Ready: false, Backend: "not-configured", Detail: "Unknown compression mode."}
	}
}

// RewriteE compresses text and reports which backend really ran. A configured
// sidecar that fails is an error; an unconfigured one degrades exactly as
// Status describes (local fallback, heuristic fallback, or a setup error for
// omniglyph, which has no honest text fallback).
func (c *Compressor) RewriteE(ctx context.Context, text, mode string, rate float64) (string, EngineStatus, error) {
	mode = strings.TrimSpace(mode)
	status := c.Status(mode)
	switch mode {
	case "headroom":
		url := c.env("WOWROUTER_HEADROOM_URL")
		configured := url != ""
		if !configured {
			url = defaultHeadroomURL
		}
		out, err := c.sidecar(ctx, url, map[string]any{"text": text, "mode": "headroom"})
		if err == nil {
			status.Backend, status.Ready = "sidecar", true
			status.Detail = "Compressed by the Headroom sidecar at " + url + "."
			return out, status, nil
		}
		if configured {
			return "", status, fmt.Errorf("headroom sidecar at %s failed: %w", url, err)
		}
		status.Detail = "Headroom sidecar not reachable at " + url + " (" + err.Error() + "); used local SmartCrusher tabular compaction plus sentence pruning."
		return headroomLocal(text), status, nil
	case "llmlingua":
		if rate <= 0 || rate >= 1 {
			rate = 0.5
		}
		if url := c.env("WOWROUTER_LLMLINGUA_URL"); url != "" {
			out, err := c.sidecar(ctx, url, map[string]any{"text": text, "mode": "llmlingua", "rate": rate, "model": "tinybert"})
			if err != nil {
				return "", status, fmt.Errorf("llmlingua sidecar at %s failed: %w", url, err)
			}
			return out, status, nil
		}
		return pruneTokens(text, rate), status, nil
	case "omniglyph":
		if url := c.env("WOWROUTER_OMNIGLYPH_URL"); url != "" {
			out, err := c.sidecar(ctx, url, map[string]any{"text": text, "mode": "omniglyph"})
			if err != nil {
				return "", status, fmt.Errorf("omniglyph sidecar at %s failed: %w", url, err)
			}
			return out, status, nil
		}
		return "", status, fmt.Errorf("omniglyph is not configured: %s", status.HowTo)
	default:
		return Rewrite(text, mode), status, nil
	}
}

// sidecar POSTs {url}/v1/compress and accepts {text|compressed|output|result}
// or a transformed chat body under {body}.
func (c *Compressor) sidecar(ctx context.Context, base string, payload map[string]any) (string, error) {
	raw, _ := json.Marshal(payload)
	ctx, cancel := context.WithTimeout(ctx, sidecarTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(base, "/")+"/v1/compress", bytes.NewReader(raw))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.client().Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return "", err
	}
	if resp.StatusCode >= 300 {
		return "", fmt.Errorf("HTTP %d: %s", resp.StatusCode, clipRunes(strings.TrimSpace(string(body)), 200))
	}
	var out struct {
		Text       string          `json:"text"`
		Compressed string          `json:"compressed"`
		Output     string          `json:"output"`
		Result     string          `json:"result"`
		Body       json.RawMessage `json:"body"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		return "", fmt.Errorf("sidecar returned non-JSON: %w", err)
	}
	for _, candidate := range []string{out.Text, out.Compressed, out.Output, out.Result} {
		if candidate != "" {
			return candidate, nil
		}
	}
	if len(out.Body) > 0 {
		return string(out.Body), nil
	}
	return "", fmt.Errorf("sidecar returned no compressed text")
}

// Download returns the current download state for a mode (idle if none).
func (c *Compressor) Download(mode string) *DownloadState {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.downloads == nil {
		c.downloads = map[string]*DownloadState{}
	}
	if state, ok := c.downloads[mode]; ok {
		copy := *state
		return &copy
	}
	dir := c.modelDirLocked(mode)
	state := &DownloadState{Mode: mode, State: "idle", Dir: dir}
	if _, err := os.Stat(filepath.Join(dir, ".complete")); err == nil {
		state.State, state.Percent = "done", 100
	}
	return state
}

// StartDownload begins an on-demand model download in the background and
// returns its state. Only llmlingua has downloadable weights.
func (c *Compressor) StartDownload(mode string) (*DownloadState, error) {
	if mode != "llmlingua" {
		return nil, fmt.Errorf("mode %q has no downloadable model; llmlingua is the only one", mode)
	}
	c.mu.Lock()
	if c.downloads == nil {
		c.downloads = map[string]*DownloadState{}
	}
	if current, ok := c.downloads[mode]; ok && current.State == "downloading" {
		copy := *current
		c.mu.Unlock()
		return &copy, nil
	}
	state := &DownloadState{Mode: mode, State: "downloading", Dir: c.modelDirLocked(mode)}
	c.downloads[mode] = state
	// Snapshot under the lock, before the goroutine starts mutating
	// state (Total/Bytes/Percent); copying after launch raced with it.
	snapshot := *state
	c.mu.Unlock()
	go func() {
		err := c.downloadLLMLingua(state)
		c.mu.Lock()
		defer c.mu.Unlock()
		if err != nil {
			state.State, state.Error = "error", err.Error()
		} else {
			state.State, state.Percent = "done", 100
		}
	}()
	return &snapshot, nil
}

func (c *Compressor) downloadLLMLingua(state *DownloadState) error {
	base := c.env("WOWROUTER_LLMLINGUA_MODEL_URL")
	if base == "" {
		base = "https://huggingface.co"
	}
	base = strings.TrimRight(base, "/")
	// List the repo files first so we fetch exactly what the model ships.
	listURL := base + "/api/models/" + llmlinguaRepo + "?blobs=true"
	resp, err := c.client().Get(listURL)
	if err != nil {
		return fmt.Errorf("list model files: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return fmt.Errorf("list model files: HTTP %d", resp.StatusCode)
	}
	var listing struct {
		Siblings []struct {
			Name string `json:"rfilename"`
			Size int64  `json:"size"`
			LFS  struct {
				OID    string `json:"oid"`
				SHA256 string `json:"sha256"`
				Size   int64  `json:"size"`
			} `json:"lfs"`
		} `json:"siblings"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&listing); err != nil {
		return fmt.Errorf("list model files: %w", err)
	}
	var files []struct {
		Name   string
		Size   int64
		SHA256 string
	}
	var total int64
	for _, sibling := range listing.Siblings {
		if sibling.Name == "" || sibling.Name == ".gitattributes" || strings.HasSuffix(sibling.Name, ".md") {
			continue
		}
		sum := sibling.LFS.SHA256
		if sum == "" {
			sum = strings.TrimPrefix(sibling.LFS.OID, "sha256:")
		}
		sum = strings.ToLower(strings.TrimSpace(sum))
		if len(sum) != 64 {
			return fmt.Errorf("model file %q has no SHA-256 checksum in the Hugging Face listing", sibling.Name)
		}
		size := sibling.Size
		if sibling.LFS.Size > 0 {
			size = sibling.LFS.Size
		}
		files = append(files, struct {
			Name   string
			Size   int64
			SHA256 string
		}{sibling.Name, size, sum})
		total += size
	}
	if len(files) == 0 {
		return fmt.Errorf("model repo %s listed no downloadable files", llmlinguaRepo)
	}
	c.mu.Lock()
	state.Total = total
	c.mu.Unlock()
	if err := os.MkdirAll(state.Dir, 0o755); err != nil {
		return err
	}
	downloadClient := &http.Client{Timeout: 30 * time.Minute} // weights are large, but a stalled peer must not leak the goroutine forever
	for _, file := range files {
		target := filepath.Join(state.Dir, filepath.FromSlash(file.Name))
		if !strings.HasPrefix(target, filepath.Clean(state.Dir)+string(os.PathSeparator)) {
			return fmt.Errorf("model file %q escapes the model dir", file.Name)
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		url := base + "/" + llmlinguaRepo + "/resolve/main/" + file.Name
		if err := c.downloadFile(downloadClient, url, target, file.SHA256, state); err != nil {
			return err
		}
	}
	return os.WriteFile(filepath.Join(state.Dir, ".complete"), []byte(llmlinguaRepo+"\n"), 0o644)
}

func (c *Compressor) downloadFile(client *http.Client, url, target, wantSHA string, state *DownloadState) error {
	resp, err := client.Get(url)
	if err != nil {
		return fmt.Errorf("download %s: %w", filepath.Base(target), err)
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return fmt.Errorf("download %s: HTTP %d", filepath.Base(target), resp.StatusCode)
	}
	tmp := target + ".part"
	out, err := os.Create(tmp)
	if err != nil {
		return err
	}
	sum := sha256.New()
	buf := make([]byte, 64<<10)
	for {
		n, readErr := resp.Body.Read(buf)
		if n > 0 {
			if _, err := out.Write(buf[:n]); err != nil {
				out.Close()
				return err
			}
			_, _ = sum.Write(buf[:n])
			c.mu.Lock()
			state.Bytes += int64(n)
			if state.Total > 0 {
				state.Percent = int(state.Bytes * 100 / state.Total)
				if state.Percent > 100 {
					state.Percent = 100
				}
			}
			c.mu.Unlock()
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			out.Close()
			return readErr
		}
	}
	if err := out.Close(); err != nil {
		return err
	}
	got := hex.EncodeToString(sum.Sum(nil))
	if got != strings.ToLower(wantSHA) {
		_ = os.Remove(tmp)
		return fmt.Errorf("checksum mismatch for %s: got %s, listing says %s", filepath.Base(target), got, wantSHA)
	}
	return os.Rename(tmp, target)
}

// headroomLocal is the in-process fallback: lossless tabular compaction of
// homogeneous JSON arrays (SmartCrusher), then the sentence pruning above.
func headroomLocal(text string) string {
	if crushed, ok := crushJSONArrays(text); ok {
		return crushed
	}
	return headroom(text)
}

const tabularFence = "```omni-tabular"

// crushJSONArrays replaces a homogeneous JSON array of objects (whole text or
// a ```json fence, at least 8 rows) with a columnar block when smaller.
func crushJSONArrays(text string) (string, bool) {
	trimmed := strings.TrimSpace(text)
	if block, ok := encodeTabular(trimmed); ok {
		return block, true
	}
	fences, _ := liftFences(text)
	changed := false
	out := text
	for _, fence := range fences {
		inner := strings.TrimSpace(strings.TrimSuffix(strings.TrimPrefix(fence, "```json"), "```"))
		if inner == strings.TrimSpace(strings.Trim(fence, "`")) {
			continue
		}
		if block, ok := encodeTabular(inner); ok {
			out = strings.Replace(out, fence, block, 1)
			changed = true
		}
	}
	return out, changed
}

func encodeTabular(raw string) (string, bool) {
	var rows []map[string]any
	dec := json.NewDecoder(strings.NewReader(raw))
	dec.UseNumber()
	if err := dec.Decode(&rows); err != nil || len(rows) < 8 {
		return "", false
	}
	columns := []string{}
	seen := map[string]bool{}
	for _, row := range rows {
		if len(row) != len(rows[0]) {
			return "", false
		}
		for key := range row {
			if !seen[key] {
				seen[key] = true
				columns = append(columns, key)
			}
		}
	}
	sort.Strings(columns)
	for _, row := range rows {
		for _, column := range columns {
			if _, ok := row[column]; !ok {
				return "", false
			}
		}
	}
	var b strings.Builder
	b.WriteString(tabularFence + "\n[" + strconv.Itoa(len(rows)) + " rows]\n")
	writer := csv.NewWriter(&b)
	_ = writer.Write(columns)
	for _, row := range rows {
		cells := make([]string, len(columns))
		for i, column := range columns {
			cells[i] = tabularCell(row[column])
		}
		_ = writer.Write(cells)
	}
	writer.Flush()
	b.WriteString("```")
	block := b.String()
	if len(block) >= len(raw) {
		return "", false
	}
	return block, true
}

func tabularCell(value any) string {
	switch v := value.(type) {
	case string:
		return v
	case json.Number:
		return v.String()
	case bool:
		return strconv.FormatBool(v)
	case nil:
		return ""
	default:
		raw, _ := json.Marshal(v)
		return string(raw)
	}
}

// DecodeTabular reverses encodeTabular (lossless for string/number/bool/null
// cells; nested values come back as their JSON text).
func DecodeTabular(block string) ([]map[string]string, error) {
	inner := strings.TrimSpace(block)
	inner = strings.TrimPrefix(inner, tabularFence)
	inner = strings.TrimSuffix(strings.TrimSpace(inner), "```")
	lines := strings.SplitN(strings.TrimSpace(inner), "\n", 2)
	if len(lines) != 2 || !strings.HasSuffix(lines[0], "rows]") {
		return nil, fmt.Errorf("not an omni-tabular block")
	}
	records, err := csv.NewReader(strings.NewReader(lines[1])).ReadAll()
	if err != nil || len(records) < 1 {
		return nil, fmt.Errorf("tabular block is not CSV: %v", err)
	}
	out := []map[string]string{}
	for _, record := range records[1:] {
		row := map[string]string{}
		for i, column := range records[0] {
			if i < len(record) {
				row[column] = record[i]
			}
		}
		out = append(out, row)
	}
	return out, nil
}

var pruneStopwords = map[string]bool{
	"a": true, "an": true, "the": true, "is": true, "are": true, "was": true, "were": true,
	"be": true, "been": true, "to": true, "of": true, "in": true, "on": true, "for": true,
	"and": true, "or": true, "but": true, "with": true, "as": true, "at": true, "by": true,
	"it": true, "this": true, "that": true, "these": true, "those": true, "i": true,
	"you": true, "we": true, "they": true, "he": true, "she": true, "please": true,
	"just": true, "really": true, "very": true, "basically": true, "actually": true,
	"so": true, "if": true, "then": true, "than": true, "into": true, "from": true,
}

// pruneTokens is the local LLMLingua fallback: keep roughly rate of the words,
// scoring rare, numeric, and code-like tokens highest and stopwords lowest.
// It is a heuristic, not the BERT keep/drop classifier; Status says so.
// Code fences are kept whole.
func pruneTokens(text string, rate float64) string {
	fences, stripped := liftFences(text)
	words := strings.Fields(stripped)
	if len(words) == 0 {
		return text
	}
	freq := map[string]int{}
	for _, word := range words {
		freq[strings.ToLower(strings.Trim(word, ".,;:!?\"'`()[]"))]++
	}
	type scored struct {
		index int
		score float64
	}
	ranks := make([]scored, len(words))
	for i, word := range words {
		key := strings.ToLower(strings.Trim(word, ".,;:!?\"'`()[]"))
		score := 1.0 / float64(freq[key])
		if pruneStopwords[key] {
			score -= 2
		}
		if strings.ContainsAny(word, "0123456789/_.-") {
			score += 1
		}
		if len([]rune(key)) >= 8 {
			score += 0.5
		}
		// Keep the opening instruction intact.
		if i < 8 {
			score += 3
		}
		ranks[i] = scored{index: i, score: score}
	}
	keep := int(float64(len(words)) * rate)
	if keep < 1 {
		keep = 1
	}
	sort.SliceStable(ranks, func(i, j int) bool { return ranks[i].score > ranks[j].score })
	kept := map[int]bool{}
	for _, rank := range ranks[:keep] {
		kept[rank.index] = true
	}
	parts := make([]string, 0, keep)
	for i, word := range words {
		if kept[i] {
			parts = append(parts, word)
		}
	}
	out := strings.Join(parts, " ")
	if len(fences) > 0 {
		out = strings.TrimSpace(out + "\n" + strings.Join(fences, "\n"))
	}
	return out
}
