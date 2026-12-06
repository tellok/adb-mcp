package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

const testHTTPToken = "0123456789abcdef0123456789abcdef01234567"

func newHTTPRequest(body, token, origin string) *http.Request {
	req := httptest.NewRequest("POST", "/mcp", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if origin != "" {
		req.Header.Set("Origin", origin)
	}
	return req
}

func TestHTTPRequiresToken(t *testing.T) {
	bin := stubADB(t)
	h, err := newHTTP(bin, testHTTPToken, "")
	if err != nil {
		t.Fatal(err)
	}
	recorder := httptest.NewRecorder()
	h.ServeHTTP(recorder, newHTTPRequest(`{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{}}`, "", ""))
	if recorder.Code != 401 {
		t.Fatalf("expected 401 without token, got %d", recorder.Code)
	}
}

func TestHTTPRejectsUnknownOrigin(t *testing.T) {
	bin := stubADB(t)
	h, err := newHTTP(bin, testHTTPToken, "https://allowed.invalid")
	if err != nil {
		t.Fatal(err)
	}
	recorder := httptest.NewRecorder()
	h.ServeHTTP(recorder, newHTTPRequest(`{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{}}`, testHTTPToken, "https://other.invalid"))
	if recorder.Code != 403 {
		t.Fatalf("expected 403 for unknown origin, got %d", recorder.Code)
	}
}

func TestHTTPAuthorizedList(t *testing.T) {
	bin := stubADB(t)
	h, err := newHTTP(bin, testHTTPToken, "https://allowed.invalid")
	if err != nil {
		t.Fatal(err)
	}
	recorder := httptest.NewRecorder()
	h.ServeHTTP(recorder, newHTTPRequest(`{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{}}`, testHTTPToken, "https://allowed.invalid"))
	if recorder.Code != 200 {
		t.Fatalf("expected 200, got %d: %s", recorder.Code, recorder.Body.String())
	}
	if !strings.Contains(recorder.Body.String(), `"name":"adb"`) {
		t.Fatalf("raw tool missing from HTTP tools/list: %s", recorder.Body.String())
	}
}

func TestHTTPRejectsWeakToken(t *testing.T) {
	bin := stubADB(t)
	if _, err := newHTTP(bin, "too-short", ""); err == nil {
		t.Fatal("weak HTTP token was accepted")
	}
}
