package web

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

type allowAuth struct{}

func (allowAuth) Authenticate(ctx context.Context, username, password string) (bool, error) {
	return username == "alice" && password == "secret", nil
}

func TestHeaderAuthAndReducedView(t *testing.T) {
	handler := NewHandler(nil, nil, nil, &HeaderAuthenticator{Header: "X-Home-Server-User", RequireLoopback: true})
	request := httptest.NewRequest(http.MethodGet, "/", nil)
	request.RemoteAddr = "127.0.0.1:9000"
	request.Header.Set("X-Home-Server-User", "alice")
	authorized := httptest.NewRecorder()
	handler.Handler().ServeHTTP(authorized, request)
	if authorized.Code != http.StatusOK || !strings.Contains(authorized.Body.String(), "alice") || !strings.Contains(authorized.Body.String(), "/assets/app.js") {
		t.Fatalf("unexpected page response: %d %s", authorized.Code, authorized.Body.String())
	}
	theme := httptest.NewRequest(http.MethodGet, "/theme.css", nil)
	themeRecorder := httptest.NewRecorder()
	handler.Handler().ServeHTTP(themeRecorder, theme)
	if themeRecorder.Code != http.StatusOK || !strings.Contains(themeRecorder.Body.String(), "--accent") {
		t.Fatalf("unexpected theme response: %d", themeRecorder.Code)
	}
	asset := httptest.NewRequest(http.MethodGet, "/assets/style.css", nil)
	assetRecorder := httptest.NewRecorder()
	handler.Handler().ServeHTTP(assetRecorder, asset)
	if assetRecorder.Code != http.StatusOK || !strings.Contains(assetRecorder.Body.String(), ".sidebar") {
		t.Fatalf("unexpected asset response: %d", assetRecorder.Code)
	}

	untrusted := httptest.NewRequest(http.MethodGet, "/api/status", nil)
	untrusted.RemoteAddr = "192.168.1.20:9000"
	untrusted.Header.Set("X-Home-Server-User", "alice")
	denied := httptest.NewRecorder()
	handler.Handler().ServeHTTP(denied, untrusted)
	if denied.Code != http.StatusUnauthorized {
		t.Fatalf("expected loopback header denial, got %d", denied.Code)
	}
}

func TestPAMFormLoginSessionAndCSRF(t *testing.T) {
	handler := NewHandler(nil, nil, allowAuth{}, nil)
	form := url.Values{}
	form.Set("username", "alice")
	form.Set("password", "secret")
	login := httptest.NewRequest(http.MethodPost, "/login", strings.NewReader(form.Encode()))
	login.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	recorder := httptest.NewRecorder()
	handler.Handler().ServeHTTP(recorder, login)
	if recorder.Code != http.StatusSeeOther {
		t.Fatalf("unexpected login status: %d %s", recorder.Code, recorder.Body.String())
	}
	cookies := recorder.Result().Cookies()
	if len(cookies) == 0 {
		t.Fatal("missing session cookie")
	}
	sessionRequest := httptest.NewRequest(http.MethodGet, "/api/session", nil)
	sessionRequest.AddCookie(cookies[0])
	sessionRecorder := httptest.NewRecorder()
	handler.Handler().ServeHTTP(sessionRecorder, sessionRequest)
	if sessionRecorder.Code != http.StatusOK || !strings.Contains(sessionRecorder.Body.String(), "alice") || !strings.Contains(sessionRecorder.Body.String(), "csrfToken") {
		t.Fatalf("unexpected session response: %d %s", sessionRecorder.Code, sessionRecorder.Body.String())
	}
	mutation := httptest.NewRequest(http.MethodPost, "/api/keys/rotate", nil)
	mutation.AddCookie(cookies[0])
	mutationRecorder := httptest.NewRecorder()
	handler.Handler().ServeHTTP(mutationRecorder, mutation)
	if mutationRecorder.Code != http.StatusForbidden {
		t.Fatalf("expected csrf rejection, got %d %s", mutationRecorder.Code, mutationRecorder.Body.String())
	}
}
