package httpapi

import (
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"time"

	"airoute/server/internal/store"
)

// Kilo Code device sign-in needs no OAuth client id at all (OmniRoute ships
// none): POST https://api.kilo.ai/api/device-auth/codes returns
// {code, verificationUrl, expiresIn}, and GET .../codes/{code} answers
// 202 while pending, then {status:"approved", token, userEmail}.
// KILOCODE_OAUTH_CLIENT_ID is not required; pasting a Kilo API key from
// app.kilo.ai as the account key also works.

const kilocodeDeviceURL = "https://api.kilo.ai/api/device-auth/codes"

func (s *Server) kilocodeDevice(w http.ResponseWriter, r *http.Request) {
	header := http.Header{}
	header.Set("Content-Type", "application/json")
	header.Set("Accept", "application/json")
	resp, err := s.OpenAI.Send(r.Context(), http.MethodPost, kilocodeDeviceURL, []byte("{}"), header)
	if err != nil {
		writeAPIError(w, http.StatusBadGateway, err.Error())
		return
	}
	defer resp.Body.Close()
	payload, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode == http.StatusTooManyRequests {
		writeAPIError(w, http.StatusTooManyRequests,
			"too many pending Kilo authorization requests; try again later, or paste a Kilo API key from app.kilo.ai")
		return
	}
	if resp.StatusCode >= 400 {
		writeAPIError(w, http.StatusBadGateway, upstreamErrorMessage(payload))
		return
	}
	var doc struct {
		Code            string `json:"code"`
		VerificationURL string `json:"verificationUrl"`
		ExpiresIn       int    `json:"expiresIn"`
	}
	if json.Unmarshal(payload, &doc) != nil || doc.Code == "" || doc.VerificationURL == "" {
		writeAPIError(w, http.StatusBadGateway, "kilo device sign-in returned no code")
		return
	}
	s.oauthMu.Lock()
	if s.oauthPending == nil {
		s.oauthPending = map[string]oauthPending{}
	}
	s.oauthPending["kilocode"] = oauthPending{
		Slug: "kilocode", DeviceCode: doc.Code,
		TokenURL: kilocodeDeviceURL, Interval: 3 * time.Second,
	}
	s.oauthMu.Unlock()
	writeJSON(w, http.StatusOK, map[string]any{
		"userCode": doc.Code, "verificationUri": doc.VerificationURL, "interval": 3,
	})
}

func (s *Server) kilocodePoll(w http.ResponseWriter, r *http.Request, pending oauthPending) {
	header := http.Header{}
	header.Set("Accept", "application/json")
	endpoint := kilocodeDeviceURL + "/" + url.PathEscape(pending.DeviceCode)
	resp, err := s.OpenAI.Send(r.Context(), http.MethodGet, endpoint, nil, header)
	if err != nil {
		writeAPIError(w, http.StatusBadGateway, err.Error())
		return
	}
	defer resp.Body.Close()
	payload, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	switch resp.StatusCode {
	case http.StatusAccepted:
		writeJSON(w, http.StatusAccepted, map[string]any{"pending": true})
		return
	case http.StatusForbidden:
		writeAPIError(w, http.StatusBadGateway, "kilo authorization denied by user")
		return
	case http.StatusGone:
		writeAPIError(w, http.StatusBadGateway, "kilo authorization code expired; start sign-in again")
		return
	}
	if resp.StatusCode >= 400 {
		writeAPIError(w, http.StatusBadGateway, upstreamErrorMessage(payload))
		return
	}
	var doc struct {
		Status    string `json:"status"`
		Token     string `json:"token"`
		UserEmail string `json:"userEmail"`
	}
	if json.Unmarshal(payload, &doc) != nil || doc.Status != "approved" || doc.Token == "" {
		writeJSON(w, http.StatusAccepted, map[string]any{"pending": true})
		return
	}
	saved := doc.Token
	if _, err := s.Store.UpdateProvider("kilocode", store.ProviderUpdate{APIKey: &saved}); err != nil {
		writeAPIError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.oauthMu.Lock()
	delete(s.oauthPending, "kilocode")
	s.oauthMu.Unlock()
	writeJSON(w, http.StatusOK, map[string]any{
		"pending": false, "saved": true, "email": doc.UserEmail,
	})
}
