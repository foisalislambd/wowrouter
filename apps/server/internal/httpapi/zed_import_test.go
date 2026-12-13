package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	"airoute/server/internal/provider/exec"
	"airoute/server/internal/secret"
	"airoute/server/internal/store"
)

func TestZedDiscoverAndImport(t *testing.T) {
	dir := t.TempDir()
	key, err := secret.LoadKey(dir)
	if err != nil {
		t.Fatal(err)
	}
	db, err := store.Open(filepath.Join(dir, "airoute.db"), key)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	server := New(db, "", "127.0.0.1:8787", dir)

	original := zedDiscover
	zedDiscover = func(context.Context) ([]exec.ZedCredential, error) {
		return []exec.ZedCredential{
			{Provider: "openai", Service: "zed-openai", Account: "api-key", Token: "sk-zed-test"},
			{Provider: "anthropic", Service: "zed-anthropic", Account: "token", Token: "sk-ant-zed-test"},
		}, nil
	}
	defer func() { zedDiscover = original }()

	discover := postJSON(t, server, "/api/providers/zed/discover", `{}`)
	if discover.Code != http.StatusOK {
		t.Fatalf("discover %d %s", discover.Code, discover.Body.String())
	}
	if strings.Contains(discover.Body.String(), "sk-zed-test") {
		t.Fatal("discover leaked the raw token")
	}
	var found struct {
		Count      int            `json:"count"`
		Candidates []zedCandidate `json:"candidates"`
	}
	if err := json.Unmarshal(discover.Body.Bytes(), &found); err != nil || found.Count != 2 {
		t.Fatalf("discover body %s err %v", discover.Body.String(), err)
	}

	// Import without confirmation is refused.
	refused := postJSON(t, server, "/api/providers/zed/import", `{}`)
	if refused.Code != http.StatusBadRequest {
		t.Fatalf("unconfirmed import %d %s", refused.Code, refused.Body.String())
	}

	// Confirm only the OpenAI credential.
	confirm, _ := json.Marshal(map[string]any{
		"confirmedAccounts": []zedCandidate{found.Candidates[0]},
	})
	imported := postJSON(t, server, "/api/providers/zed/import", string(confirm))
	if imported.Code != http.StatusOK || !strings.Contains(imported.Body.String(), `"count":1`) {
		t.Fatalf("import %d %s", imported.Code, imported.Body.String())
	}
	accounts, err := db.ListAccounts("openai")
	if err != nil || len(accounts) != 1 || !accounts[0].HasAPIKey {
		t.Fatalf("openai accounts %+v err %v", accounts, err)
	}
	anthropic, err := db.ListAccounts("anthropic")
	if err != nil || len(anthropic) != 0 {
		t.Fatalf("anthropic should stay empty %+v err %v", anthropic, err)
	}
}
