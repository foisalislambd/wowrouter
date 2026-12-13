package openai

import "encoding/json"

// ChatToResponses converts an OpenAI chat body into a Responses API body.
// Message arrays are sent as input. A leading system message becomes instructions.
func ChatToResponses(body []byte) ([]byte, error) {
	var payload map[string]any
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, err
	}
	messages, _ := payload["messages"].([]any)
	var instructions string
	input := make([]any, 0, len(messages))
	for _, item := range messages {
		message, ok := item.(map[string]any)
		if !ok {
			continue
		}
		role, _ := message["role"].(string)
		if role == "system" && instructions == "" {
			if text, ok := message["content"].(string); ok {
				instructions = text
				continue
			}
		}
		input = append(input, message)
	}
	next := map[string]any{
		"model":  payload["model"],
		"input":  input,
		"stream": payload["stream"] == true,
	}
	if instructions != "" {
		next["instructions"] = instructions
	}
	return json.Marshal(next)
}
