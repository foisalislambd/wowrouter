package oauthflow

import "encoding/json"

// AccountID reads a ChatGPT account id saved next to an OAuth token.
func AccountID(saved string) string {
	if !json.Valid([]byte(saved)) {
		return ""
	}
	var extra struct {
		AccountID         string `json:"account_id"`
		ChatGPTAccountID  string `json:"chatgpt_account_id"`
		ChatgptAccountID2 string `json:"chatgptAccountId"`
	}
	if json.Unmarshal([]byte(saved), &extra) != nil {
		return ""
	}
	if extra.AccountID != "" {
		return extra.AccountID
	}
	if extra.ChatGPTAccountID != "" {
		return extra.ChatGPTAccountID
	}
	return extra.ChatgptAccountID2
}
