package httpapi

import (
	"context"
	"net/http"
	"strings"
	"time"

	"airoute/server/internal/catalog"
	"airoute/server/internal/oauthflow"
	"airoute/server/internal/provider/copilot"
	"airoute/server/internal/provider/openai"
	"airoute/server/internal/resilience"
	"airoute/server/internal/store"
)

func (s *Server) gates() *resilience.Breaker {
	s.breakersOnce.Do(func() {
		if s.breakers == nil {
			s.breakers = resilience.New()
		}
	})
	return s.breakers
}

func (s *Server) observe(route store.Route, status int, transport bool) {
	if transport {
		s.gates().Failure(route.Model.ProviderSlug, route.Model.ID, status, true, time.Now())
		return
	}
	if status >= 200 && status < 400 {
		s.gates().Success(route.Model.ProviderSlug, route.Model.ID)
		return
	}
	if status >= 400 {
		s.gates().Failure(route.Model.ProviderSlug, route.Model.ID, status, false, time.Now())
	}
}

func (s *Server) prepareOpenAI(ctx context.Context, route store.Route, body []byte) (endpoint string, upstream []byte, header http.Header, stream, responses bool, err error) {
	upstream, stream, err = openai.RewriteChatModel(body, route.Model.UpstreamID)
	if err != nil {
		return "", nil, nil, false, false, err
	}
	wire := catalog.For(route.Model.ProviderSlug)
	path := wire.Path
	if path == "" {
		path = "/chat/completions"
	}
	if route.Model.ProviderSlug == "opencode" && openai.OpencodeFree(route.Model.UpstreamID) {
		upstream, path, err = openai.PrepareOpencode(upstream, route.Model.UpstreamID)
		if err != nil {
			return "", nil, nil, false, false, err
		}
		header = http.Header{}
		for key, value := range openai.OpencodeHeaders(route.APIKey) {
			header.Set(key, value)
		}
		return catalog.ChatURL(route.BaseURL, path), upstream, header, true, path == "/responses", nil
	}
	if wire.Format == catalog.FormatResponses {
		upstream, err = openai.ChatToResponses(upstream)
		if err != nil {
			return "", nil, nil, false, false, err
		}
		responses = true
		path = "/responses"
	}
	secret := route.APIKey
	access := oauthflow.Decode(secret).AccessToken
	if access == "" {
		access = secret
	}
	if route.Model.ProviderSlug == "github-copilot" {
		session, exErr := copilot.Session(ctx, s.OpenAI.HTTP.Do, access)
		if exErr != nil {
			return "", nil, nil, false, false, exErr
		}
		header = copilot.Headers(session)
	} else {
		header = http.Header{}
		switch wire.Auth {
		case "cookie":
			openai.ApplyCredential(header, access, true)
		case "x-api-key":
			header.Set("x-api-key", strings.TrimSpace(access))
		default:
			openai.ApplyCredential(header, access, false)
		}
		header.Set("Content-Type", "application/json")
		header.Set("Accept", "application/json, text/event-stream")
	}
	for key, value := range wire.Headers {
		header.Set(key, value)
	}
	if wire.AccountHeader != "" {
		if id := oauthflow.AccountID(secret); id != "" {
			header.Set(wire.AccountHeader, id)
		}
	}
	for key, value := range route.CustomHeaders {
		header.Set(key, value)
	}
	return catalog.ChatURL(route.BaseURL, path), upstream, header, stream, responses, nil
}
