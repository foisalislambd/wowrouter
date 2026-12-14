package assist

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func testCompressor(env map[string]string) *Compressor {
	return &Compressor{Env: func(name string) string { return env[name] }}
}

func TestHeadroomSidecarAndFallback(t *testing.T) {
	var gotPath string
	sidecar := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		_ = json.NewEncoder(w).Encode(map[string]string{"compressed": "sidecar output"})
	}))
	defer sidecar.Close()

	c := testCompressor(map[string]string{"WOWROUTER_HEADROOM_URL": sidecar.URL})
	out, status, err := c.RewriteE(context.Background(), "long text", "headroom", 0)
	if err != nil || out != "sidecar output" || status.Backend != "sidecar" || gotPath != "/v1/compress" {
		t.Fatalf("out=%q status=%+v err=%v path=%s", out, status, err, gotPath)
	}

	// Configured but dead sidecar is an error, not a silent fallback.
	dead := testCompressor(map[string]string{"WOWROUTER_HEADROOM_URL": "http://127.0.0.1:1"})
	if _, _, err := dead.RewriteE(context.Background(), "text", "headroom", 0); err == nil {
		t.Fatal("configured dead headroom sidecar should error")
	}

	// Unconfigured: local fallback still compresses and says so.
	local := testCompressor(map[string]string{})
	// Point the default probe at a dead port via a client that refuses fast
	// is not possible (default URL is fixed); localhost:8788 refusing is the
	// normal case in CI. If a real sidecar runs there, backend=sidecar is
	// also acceptable.
	out, status, err = local.RewriteE(context.Background(), "Intro stays. "+strings.Repeat("filler sentence here. ", 40)+"Closing stays.", "headroom", 0)
	if err != nil || out == "" || (status.Backend != "local-fallback" && status.Backend != "sidecar") {
		t.Fatalf("out=%q status=%+v err=%v", out, status, err)
	}
}

func TestSmartCrusherTabularRoundTrip(t *testing.T) {
	var rows []string
	for i := 0; i < 12; i++ {
		rows = append(rows, fmt.Sprintf(`{"id":%d,"name":"item-%d","price":%d,"ok":true}`, i, i, i*10))
	}
	raw := "[" + strings.Join(rows, ",") + "]"
	out := headroomLocal(raw)
	if !strings.Contains(out, "[12 rows]") || len(out) >= len(raw) {
		t.Fatalf("not crushed: %s", out)
	}
	decoded, err := DecodeTabular(out)
	if err != nil || len(decoded) != 12 || decoded[3]["name"] != "item-3" || decoded[3]["price"] != "30" {
		t.Fatalf("decoded=%v err=%v", decoded, err)
	}
}

func TestLLMLinguaFallbackAndSidecar(t *testing.T) {
	local := testCompressor(map[string]string{})
	status := local.Status("llmlingua")
	if status.Ready || status.Backend != "heuristic-fallback" || !strings.Contains(status.HowTo, "WOWROUTER_LLMLINGUA_URL") {
		t.Fatalf("status=%+v", status)
	}
	text := "Please just basically explain the the the distributed consensus protocol raft leader election timeout randomization in detail for the exam tomorrow morning"
	out, _, err := local.RewriteE(context.Background(), text, "llmlingua", 0.5)
	if err != nil || len(strings.Fields(out)) >= len(strings.Fields(text)) || !strings.Contains(out, "consensus") {
		t.Fatalf("out=%q err=%v", out, err)
	}

	sidecar := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		if body["rate"] != 0.5 {
			t.Errorf("rate=%v", body["rate"])
		}
		_ = json.NewEncoder(w).Encode(map[string]string{"text": "neural output"})
	}))
	defer sidecar.Close()
	c := testCompressor(map[string]string{"WOWROUTER_LLMLINGUA_URL": sidecar.URL})
	out, status, err = c.RewriteE(context.Background(), text, "llmlingua", 0)
	if err != nil || out != "neural output" || !status.Ready {
		t.Fatalf("out=%q status=%+v err=%v", out, status, err)
	}
}

func TestOmniglyphNeedsSidecar(t *testing.T) {
	local := testCompressor(map[string]string{})
	status := local.Status("omniglyph")
	if status.Ready || status.Backend != "not-configured" || status.HowTo == "" {
		t.Fatalf("status=%+v", status)
	}
	if _, _, err := local.RewriteE(context.Background(), "text", "omniglyph", 0); err == nil {
		t.Fatal("omniglyph without sidecar should be a setup error")
	}
	// Chat path fails open: body unchanged.
	body := []byte(`{"messages":[{"role":"user","content":"keep me"}]}`)
	if got := Apply(body, "omniglyph"); !strings.Contains(string(got), "keep me") {
		t.Fatalf("apply changed body: %s", got)
	}
}

func sha256Hex(body string) string {
	sum := sha256.Sum256([]byte(body))
	return hex.EncodeToString(sum[:])
}

func TestLLMLinguaDownloadProgress(t *testing.T) {
	configBody := "0123456789"
	weightBody := strings.Repeat("w", 100)
	mux := http.NewServeMux()
	mux.HandleFunc("/api/models/atjsh/llmlingua-2-js-tinybert-meetingbank", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"siblings": []map[string]any{
			{"rfilename": "config.json", "size": len(configBody), "lfs": map[string]any{"sha256": sha256Hex(configBody), "size": len(configBody)}},
			{"rfilename": "onnx/model.onnx", "size": len(weightBody), "lfs": map[string]any{"oid": "sha256:" + sha256Hex(weightBody), "size": len(weightBody)}},
			{"rfilename": "README.md", "size": 5},
		}})
	})
	mux.HandleFunc("/atjsh/llmlingua-2-js-tinybert-meetingbank/resolve/main/config.json", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(configBody))
	})
	mux.HandleFunc("/atjsh/llmlingua-2-js-tinybert-meetingbank/resolve/main/onnx/model.onnx", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(weightBody))
	})
	server := httptest.NewServer(mux)
	defer server.Close()

	c := &Compressor{
		DataDir: t.TempDir(),
		Env:     func(name string) string { return map[string]string{"WOWROUTER_LLMLINGUA_MODEL_URL": server.URL}[name] },
	}
	state, err := c.StartDownload("llmlingua")
	if err != nil || state.State != "downloading" {
		t.Fatalf("state=%+v err=%v", state, err)
	}
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		state = c.Download("llmlingua")
		if state.State == "done" || state.State == "error" {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if state.State != "done" || state.Percent != 100 || state.Bytes != 110 {
		t.Fatalf("state=%+v", state)
	}
	if _, err := os.Stat(filepath.Join(c.DataDir, "models", "llmlingua", "onnx", "model.onnx")); err != nil {
		t.Fatal(err)
	}
	if _, err := c.StartDownload("omniglyph"); err == nil {
		t.Fatal("omniglyph has no downloadable model")
	}
}

func TestLLMLinguaDownloadRejectsBadChecksum(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/models/atjsh/llmlingua-2-js-tinybert-meetingbank", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"siblings": []map[string]any{
			{"rfilename": "config.json", "size": 4, "lfs": map[string]any{"sha256": strings.Repeat("ab", 32), "size": 4}},
		}})
	})
	mux.HandleFunc("/atjsh/llmlingua-2-js-tinybert-meetingbank/resolve/main/config.json", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("nope"))
	})
	server := httptest.NewServer(mux)
	defer server.Close()
	c := &Compressor{
		DataDir: t.TempDir(),
		Env:     func(name string) string { return map[string]string{"WOWROUTER_LLMLINGUA_MODEL_URL": server.URL}[name] },
	}
	if _, err := c.StartDownload("llmlingua"); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	var state *DownloadState
	for time.Now().Before(deadline) {
		state = c.Download("llmlingua")
		if state.State == "error" || state.State == "done" {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if state == nil || state.State != "error" || !strings.Contains(state.Error, "checksum mismatch") {
		t.Fatalf("state=%+v", state)
	}
}

func TestKnownModes(t *testing.T) {
	for _, mode := range Modes {
		if !KnownMode(mode) {
			t.Fatalf("mode %s not known", mode)
		}
	}
	if KnownMode("nope") {
		t.Fatal("unknown mode accepted")
	}
}
