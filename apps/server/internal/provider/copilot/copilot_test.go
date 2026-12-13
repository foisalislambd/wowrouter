package copilot

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestExchangeUsesEditorHeadersAndCaches(t *testing.T) {
	var calls int
	session, err := Session(context.Background(), func(req *http.Request) (*http.Response, error) {
		calls++
		if req.URL.String() != tokenURL {
			t.Fatalf("url %s", req.URL)
		}
		if req.Header.Get("Editor-Version") != "copilot/"+cliVersion {
			t.Fatalf("editor header %s", req.Header.Get("Editor-Version"))
		}
		if !strings.HasPrefix(req.Header.Get("Authorization"), "token gho_") {
			t.Fatalf("auth %s", req.Header.Get("Authorization"))
		}
		return &http.Response{
			StatusCode: http.StatusOK,
			Body:       io.NopCloser(strings.NewReader(`{"token":"tid=abc;exp=9999999999","expires_at":9999999999}`)),
			Header:     http.Header{},
		}, nil
	}, "gho_test")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(session, "tid=") {
		t.Fatalf("session %s", session)
	}
	again, err := Session(context.Background(), func(req *http.Request) (*http.Response, error) {
		t.Fatal("cached token should not exchange again")
		return nil, nil
	}, "gho_test")
	if err != nil || again != session || calls != 1 {
		t.Fatalf("again %s calls %d err %v", again, calls, err)
	}
	header := Headers(session)
	if header.Get("copilot-integration-id") != "copilot-developer-cli" {
		t.Fatal(header.Get("copilot-integration-id"))
	}
}

func TestPastedCopilotTokenSkipsExchange(t *testing.T) {
	session, err := Session(context.Background(), func(req *http.Request) (*http.Response, error) {
		t.Fatal("pasted session should not be exchanged")
		return nil, nil
	}, "tid=already")
	if err != nil || session != "tid=already" {
		t.Fatalf("%s %v", session, err)
	}
}
