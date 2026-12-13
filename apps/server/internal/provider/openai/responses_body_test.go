package openai

import (
	"encoding/json"
	"testing"
)

func TestChatToResponsesLiftsSystem(t *testing.T) {
	raw := []byte(`{"model":"gpt-6","stream":false,"messages":[{"role":"system","content":"be brief"},{"role":"user","content":"hi"}]}`)
	out, err := ChatToResponses(raw)
	if err != nil {
		t.Fatal(err)
	}
	var parsed struct {
		Model        string `json:"model"`
		Instructions string `json:"instructions"`
		Input        []struct {
			Role string `json:"role"`
		} `json:"input"`
	}
	if err := json.Unmarshal(out, &parsed); err != nil {
		t.Fatal(err)
	}
	if parsed.Model != "gpt-6" || parsed.Instructions != "be brief" || len(parsed.Input) != 1 || parsed.Input[0].Role != "user" {
		t.Fatalf("%+v", parsed)
	}
}
