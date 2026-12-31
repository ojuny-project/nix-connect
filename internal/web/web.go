package web

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/ojuny-project/nix-connect/internal/httpapi"
	"github.com/ojuny-project/nix-connect/internal/vpn"
)

type Authenticator interface {
	Authenticate(ctx context.Context, username, password string) (bool, error)
}

// HeaderAuthenticator trusts a user header only when RequireLoopback is set
// and the request comes from a loopback home-server proxy.
type HeaderAuthenticator struct {
	Header          string
	RequireLoopback bool
}

func (a *HeaderAuthenticator) Authenticate(ctx context.Context, username, password string) (bool, error) {
	return false, nil
}

func (a *HeaderAuthenticator) User(r *http.Request) (string, bool) {
	if a.RequireLoopback {
		host, _, err := splitHost(r.RemoteAddr)
		if err != nil || (host != "127.0.0.1" && host != "::1" && host != "localhost") {
			return "", false
		}
	}
	name := a.Header
	if name == "" {
		name = "X-Home-Server-User"
	}
	user := strings.TrimSpace(r.Header.Get(name))
	if user == "" {
		return "", false
	}
	return user, true
}

func splitHost(remote string) (string, string, error) {
	if strings.HasPrefix(remote, "[") {
		index := strings.LastIndex(remote, "]")
		if index < 0 || index+2 > len(remote) {
			return "", "", errors.New("web: invalid remote address")
		}
		return remote[1:index], remote[index+2:], nil
	}
	index := strings.LastIndex(remote, ":")
	if index < 0 {
		return remote, "", nil
	}
	return remote[:index], remote[index+1:], nil
}

type session struct {
	User      string
	CSRFToken string
	Expires   time.Time
}

type Handler struct {
	Daemon  *httpapi.Client
	VPN     *vpn.Client
	Auth    Authenticator
	Headers *HeaderAuthenticator
	Title   string

	mutex     sync.Mutex
	sessions  map[string]session
	templates *template.Template
}

func NewHandler(daemon *httpapi.Client, vpnClient *vpn.Client, auth Authenticator, headers *HeaderAuthenticator) *Handler {
	return &Handler{
		Daemon:   daemon,
		VPN:      vpnClient,
		Auth:     auth,
		Headers:  headers,
		Title:    "nix-connect",
		sessions: make(map[string]session),
		templates: template.Must(template.New("page").Parse(`<!doctype html>
<html><head><meta charset="utf-8"><title>{{.Title}}</title></head>
<body><h1>{{.Title}} server</h1><p>Signed in as {{.User}}.</p>
<ul>
<li><a href="/api/status">status</a></li><li><a href="/api/devices">devices</a></li>
<li><a href="/api/vpn/status">vpn</a></li><li><a href="/api/keys">keys</a></li>
<li><a href="/api/managers">managers</a></li><li><a href="/api/targets">targets</a></li>
<li><a href="/api/pair/pending">pending pairings</a></li><li><a href="/api/jobs">jobs</a></li>
</ul></body></html>`)),
	}
}

func (h *Handler) currentSession(r *http.Request) (session, string, bool) {
	if h.Headers != nil {
		if user, ok := h.Headers.User(r); ok {
			return session{User: user, CSRFToken: "header"}, "header", true
		}
	}
	cookie, err := r.Cookie("nixconnect_session")
	if err != nil {
		return session{}, "", false
	}
	h.mutex.Lock()
	defer h.mutex.Unlock()
	value, ok := h.sessions[cookie.Value]
	if !ok || time.Now().After(value.Expires) {
		delete(h.sessions, cookie.Value)
		return session{}, "", false
	}
	return value, cookie.Value, true
}

func (h *Handler) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /login", h.loginPage)
	mux.HandleFunc("POST /login", h.login)
	mux.HandleFunc("POST /logout", h.logout)
	mux.HandleFunc("GET /", h.page)
	mux.HandleFunc("GET /api/session", h.apiSession)
	mux.HandleFunc("GET /api/status", h.read(func(r *http.Request) (any, error) {
		return h.Daemon.Status(r.Context())
	}))
	mux.HandleFunc("GET /api/devices", h.read(func(r *http.Request) (any, error) {
		return h.Daemon.Devices(r.Context())
	}))
	mux.HandleFunc("GET /api/vpn/status", h.read(func(r *http.Request) (any, error) {
		if h.VPN == nil {
			return vpn.Status{}, nil
		}
		return h.VPN.Status(r.Context())
	}))
	mux.HandleFunc("GET /api/keys", h.read(func(r *http.Request) (any, error) {
		return h.Daemon.Keys(r.Context())
	}))
	mux.HandleFunc("GET /api/managers", h.read(func(r *http.Request) (any, error) {
		return h.Daemon.Managers(r.Context())
	}))
	mux.HandleFunc("GET /api/targets", h.read(func(r *http.Request) (any, error) {
		return h.Daemon.Targets(r.Context())
	}))
	mux.HandleFunc("GET /api/pair/pending", h.read(func(r *http.Request) (any, error) {
		return h.Daemon.PairPending(r.Context())
	}))
	mux.HandleFunc("GET /api/jobs", h.read(func(r *http.Request) (any, error) {
		return h.Daemon.Jobs(r.Context())
	}))
	mux.HandleFunc("POST /api/pair/confirm", h.mutate(func(r *http.Request) error {
		var request httpapi.PairConfirmRequest
		if err := decode(r, &request); err != nil {
			return err
		}
		return h.Daemon.PairConfirm(r.Context(), request)
	}))
	mux.HandleFunc("POST /api/keys/{id}/select", h.mutate(func(r *http.Request) error {
		return h.Daemon.SelectKey(r.Context(), r.PathValue("id"))
	}))
	mux.HandleFunc("POST /api/keys/rotate", h.mutate(func(r *http.Request) error {
		_, err := h.Daemon.RotateKey(r.Context())
		return err
	}))
	mux.HandleFunc("POST /api/keys/share/start", h.mutateJSON(func(r *http.Request) (any, error) {
		return h.Daemon.ShareStart(r.Context())
	}))
	mux.HandleFunc("POST /api/keys/share/receive", h.mutateJSON(func(r *http.Request) (any, error) {
		var request httpapi.KeyReceiveRequest
		if err := decode(r, &request); err != nil {
			return nil, err
		}
		return h.Daemon.ReceiveKey(r.Context(), request)
	}))
	mux.HandleFunc("POST /api/managers/{id}/remove", h.mutate(func(r *http.Request) error {
		return h.Daemon.RemoveManager(r.Context(), r.PathValue("id"))
	}))
	mux.HandleFunc("POST /api/targets/{id}/remove", h.mutate(func(r *http.Request) error {
		return h.Daemon.RemoveTarget(r.Context(), r.PathValue("id"))
	}))
	mux.HandleFunc("POST /api/devices/{id}/deploy", h.mutateJSON(func(r *http.Request) (any, error) {
		var request httpapi.DeployRequest
		if err := decode(r, &request); err != nil {
			return nil, err
		}
		job, err := h.Daemon.Deploy(r.Context(), r.PathValue("id"), request)
		return map[string]string{"job": job}, err
	}))
	mux.HandleFunc("POST /api/devices/{id}/update", h.mutateJSON(func(r *http.Request) (any, error) {
		var request httpapi.UpdateRequest
		if err := decode(r, &request); err != nil {
			return nil, err
		}
		job, err := h.Daemon.Update(r.Context(), r.PathValue("id"), request)
		return map[string]string{"job": job}, err
	}))
	return mux
}

func decode(r *http.Request, out any) error {
	if r.Body == nil {
		return errors.New("web: missing body")
	}
	return json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(out)
}

func (h *Handler) loginPage(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = io.WriteString(w, `<!doctype html><html><body><form method="post" action="/login"><input name="username" autocomplete="username"><input name="password" type="password" autocomplete="current-password"><button>Login</button></form></body></html>`)
}

func (h *Handler) login(w http.ResponseWriter, r *http.Request) {
	if h.Auth == nil {
		http.Error(w, "web: no authenticator configured", http.StatusNotImplemented)
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	username := strings.TrimSpace(r.FormValue("username"))
	password := r.FormValue("password")
	allowed, err := h.Auth.Authenticate(r.Context(), username, password)
	if err != nil {
		http.Error(w, "authentication failed", http.StatusUnauthorized)
		return
	}
	if !allowed {
		http.Error(w, "authentication failed", http.StatusUnauthorized)
		return
	}
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	token := hex.EncodeToString(raw)
	csrfRaw := make([]byte, 16)
	_, _ = rand.Read(csrfRaw)
	csrf := hex.EncodeToString(csrfRaw)
	h.mutex.Lock()
	h.sessions[token] = session{User: username, CSRFToken: csrf, Expires: time.Now().Add(12 * time.Hour)}
	h.mutex.Unlock()
	http.SetCookie(w, &http.Cookie{Name: "nixconnect_session", Value: token, Path: "/", HttpOnly: true, SameSite: http.SameSiteStrictMode})
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

func (h *Handler) logout(w http.ResponseWriter, r *http.Request) {
	if cookie, err := r.Cookie("nixconnect_session"); err == nil {
		h.mutex.Lock()
		delete(h.sessions, cookie.Value)
		h.mutex.Unlock()
	}
	http.SetCookie(w, &http.Cookie{Name: "nixconnect_session", Value: "", Path: "/", MaxAge: -1, HttpOnly: true})
	http.Redirect(w, r, "/login", http.StatusSeeOther)
}

func (h *Handler) page(w http.ResponseWriter, r *http.Request) {
	value, _, ok := h.currentSession(r)
	if !ok {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_ = h.templates.Execute(w, map[string]string{"Title": h.Title, "User": value.User})
}

func (h *Handler) apiSession(w http.ResponseWriter, r *http.Request) {
	value, _, ok := h.currentSession(r)
	if !ok {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	writeJSON(w, map[string]string{"user": value.User, "csrfToken": value.CSRFToken})
}

func (h *Handler) require(w http.ResponseWriter, r *http.Request) (session, bool) {
	value, _, ok := h.currentSession(r)
	if !ok {
		writeError(w, http.StatusUnauthorized, errors.New("web: authentication is required"))
		return session{}, false
	}
	return value, true
}

func (h *Handler) read(fn func(*http.Request) (any, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if _, ok := h.require(w, r); !ok {
			return
		}
		value, err := fn(r)
		if err != nil {
			writeError(w, http.StatusBadRequest, err)
			return
		}
		writeJSON(w, value)
	}
}

func (h *Handler) mutate(fn func(*http.Request) error) http.HandlerFunc {
	return h.mutateJSON(func(r *http.Request) (any, error) {
		if err := fn(r); err != nil {
			return nil, err
		}
		return map[string]bool{"ok": true}, nil
	})
}

func (h *Handler) mutateJSON(fn func(*http.Request) (any, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		value, ok := h.require(w, r)
		if !ok {
			return
		}
		if value.CSRFToken != "header" && r.Header.Get("X-CSRF-Token") != value.CSRFToken {
			writeError(w, http.StatusForbidden, errors.New("web: invalid CSRF token"))
			return
		}
		result, err := fn(r)
		if err != nil {
			writeError(w, http.StatusBadRequest, err)
			return
		}
		writeJSON(w, result)
	}
}

func writeJSON(w http.ResponseWriter, value any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(value)
}

func writeError(w http.ResponseWriter, status int, err error) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": err.Error()})
}

var _ = fmt.Sprintf
