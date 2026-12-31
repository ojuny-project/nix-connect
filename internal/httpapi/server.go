package httpapi

import (
	"context"
	"crypto/ed25519"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/ojuny-project/nix-connect/internal/identity"
	"github.com/ojuny-project/nix-connect/internal/remote"
	"github.com/ojuny-project/nix-connect/internal/vpn"
)

const (
	SignatureHeader = "X-Nix-Connect-Signatures"
	TimestampHeader = "X-Nix-Connect-Timestamp"
	NonceHeader     = "X-Nix-Connect-Nonce"
	SignatureScope  = "nix-connect-management-v1"
	SignatureWindow = 2 * time.Minute
)

type peerAddressKey struct{}

func WithPeerAddress(ctx context.Context, address string) context.Context {
	return context.WithValue(ctx, peerAddressKey{}, address)
}

func PeerAddress(ctx context.Context) string {
	value, _ := ctx.Value(peerAddressKey{}).(string)
	return value
}

type peerKey struct{}

func WithPeer(ctx context.Context, fingerprint string) context.Context {
	return context.WithValue(ctx, peerKey{}, fingerprint)
}

func Peer(ctx context.Context) string {
	value, _ := ctx.Value(peerKey{}).(string)
	return value
}

type managerKey struct{}

func WithManager(ctx context.Context, fingerprint string) context.Context {
	return context.WithValue(ctx, managerKey{}, fingerprint)
}

func Manager(ctx context.Context) string {
	value, _ := ctx.Value(managerKey{}).(string)
	return value
}

type owner struct {
	uid int
	gid int
	pid int
}

type ownerKey struct{}

func WithOwner(ctx context.Context, uid, gid, pid int) context.Context {
	return context.WithValue(ctx, ownerKey{}, owner{uid: uid, gid: gid, pid: pid})
}

func Owner(ctx context.Context) (int, int, int, bool) {
	value, ok := ctx.Value(ownerKey{}).(owner)
	return value.uid, value.gid, value.pid, ok
}

type Server struct {
	service Service
	logger  *slog.Logger

	mutex  sync.Mutex
	nonces map[string]time.Time
}

type discoveryScanner interface {
	ScanDiscovery(context.Context) int
}

func NewServer(service Service, logger *slog.Logger) *Server {
	if logger == nil {
		logger = slog.Default()
	}
	return &Server{service: service, logger: logger, nonces: make(map[string]time.Time)}
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()

	mux.HandleFunc("GET /v1/status", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, s.service.Status(r.Context()))
	})
	mux.HandleFunc("GET /v1/devices", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, s.service.Devices(r.Context()))
	})
	mux.HandleFunc("GET /v1/server/descriptor", func(w http.ResponseWriter, r *http.Request) {
		service, ok := s.service.(ServerService)
		if !ok {
			writeError(w, http.StatusNotImplemented, errors.New("httpapi: server mode is not available"))
			return
		}
		descriptor, err := service.ServerDescriptor(r.Context())
		if err != nil {
			writeError(w, http.StatusBadRequest, err)
			return
		}
		writeJSON(w, http.StatusOK, descriptor)
	})
	mux.HandleFunc("POST /v1/server/join", func(w http.ResponseWriter, r *http.Request) {
		service, ok := s.service.(ServerService)
		if !ok {
			writeError(w, http.StatusNotImplemented, errors.New("httpapi: server mode is not available"))
			return
		}
		var request vpn.JoinRequest
		if !decode(w, r, &request) {
			return
		}
		response, err := service.ServerJoin(r.Context(), request)
		if err != nil {
			writeError(w, http.StatusBadRequest, err)
			return
		}
		writeJSON(w, http.StatusOK, response)
	})
	mux.HandleFunc("POST /v1/server/enroll", func(w http.ResponseWriter, r *http.Request) {
		service, ok := s.service.(ServerService)
		if !ok {
			writeError(w, http.StatusNotImplemented, errors.New("httpapi: server mode is not available"))
			return
		}
		var request vpn.EnrollRequest
		if !decode(w, r, &request) {
			return
		}
		response, err := service.ServerEnroll(r.Context(), request)
		if err != nil {
			writeError(w, http.StatusBadRequest, err)
			return
		}
		writeJSON(w, http.StatusOK, response)
	})
	mux.HandleFunc("POST /v1/server/revoke", func(w http.ResponseWriter, r *http.Request) {
		service, ok := s.service.(ServerService)
		if !ok {
			writeError(w, http.StatusNotImplemented, errors.New("httpapi: server mode is not available"))
			return
		}
		var request vpn.RevokeRequest
		if !decode(w, r, &request) {
			return
		}
		if err := service.ServerRevoke(r.Context(), request); err != nil {
			writeError(w, http.StatusBadRequest, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	})
	mux.HandleFunc("POST /v1/discovery/scan", func(w http.ResponseWriter, r *http.Request) {
		scanner, ok := s.service.(discoveryScanner)
		if !ok {
			writeError(w, http.StatusNotImplemented, errors.New("httpapi: discovery scan is not available"))
			return
		}
		writeJSON(w, http.StatusOK, map[string]int{"found": scanner.ScanDiscovery(r.Context())})
	})
	mux.HandleFunc("POST /v1/flake/inspect", func(w http.ResponseWriter, r *http.Request) {
		var request FlakeInspectRequest
		if !decode(w, r, &request) {
			return
		}
		info, err := s.service.InspectFlake(r.Context(), request)
		if err != nil {
			writeError(w, http.StatusBadRequest, err)
			return
		}
		writeJSON(w, http.StatusOK, info)
	})
	mux.HandleFunc("POST /v1/devices/{id}/register", func(w http.ResponseWriter, r *http.Request) {
		var request RegisterRequest
		if !decode(w, r, &request) {
			return
		}
		if err := s.service.Register(r.Context(), r.PathValue("id"), request); err != nil {
			writeError(w, http.StatusBadRequest, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	})
	mux.HandleFunc("POST /v1/devices/{id}/unregister", func(w http.ResponseWriter, r *http.Request) {
		var request UnregisterRequest
		if !decodeOptional(w, r, &request) {
			return
		}
		if err := s.service.Unregister(r.Context(), r.PathValue("id"), request.Password); err != nil {
			writeError(w, http.StatusBadRequest, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	})
	mux.HandleFunc("POST /v1/devices/{id}/deploy", func(w http.ResponseWriter, r *http.Request) {
		var request DeployRequest
		if !decode(w, r, &request) {
			return
		}
		id, err := s.service.Deploy(r.Context(), r.PathValue("id"), request)
		if err != nil {
			writeError(w, http.StatusBadRequest, err)
			return
		}
		writeJSON(w, http.StatusAccepted, map[string]string{"job": id})
	})
	mux.HandleFunc("POST /v1/devices/{id}/update", func(w http.ResponseWriter, r *http.Request) {
		var request UpdateRequest
		if !decode(w, r, &request) {
			return
		}
		id, err := s.service.Update(r.Context(), r.PathValue("id"), request)
		if err != nil {
			writeError(w, http.StatusBadRequest, err)
			return
		}
		writeJSON(w, http.StatusAccepted, map[string]string{"job": id})
	})
	mux.HandleFunc("POST /v1/devices/{id}/push", func(w http.ResponseWriter, r *http.Request) {
		var request PushRequest
		if !decode(w, r, &request) {
			return
		}
		id, err := s.service.Push(r.Context(), r.PathValue("id"), request)
		if err != nil {
			writeError(w, http.StatusBadRequest, err)
			return
		}
		writeJSON(w, http.StatusAccepted, map[string]string{"job": id})
	})
	mux.HandleFunc("POST /v1/devices/{id}/ssh", func(w http.ResponseWriter, r *http.Request) {
		info, err := s.service.SSH(r.Context(), r.PathValue("id"))
		if err != nil {
			writeError(w, http.StatusBadRequest, err)
			return
		}
		writeJSON(w, http.StatusOK, info)
	})
	mux.HandleFunc("POST /v1/devices/{id}/remote-in", func(w http.ResponseWriter, r *http.Request) {
		service, ok := s.service.(RemoteService)
		if !ok {
			writeError(w, http.StatusNotImplemented, errors.New("httpapi: remote sessions are not available"))
			return
		}
		var request remote.Request
		if !decode(w, r, &request) {
			return
		}
		session, err := service.RemoteIn(r.Context(), r.PathValue("id"), request)
		if err != nil {
			writeError(w, http.StatusBadRequest, err)
			return
		}
		writeJSON(w, http.StatusOK, session)
	})
	mux.HandleFunc("POST /v1/devices/{id}/cast", func(w http.ResponseWriter, r *http.Request) {
		service, ok := s.service.(RemoteService)
		if !ok {
			writeError(w, http.StatusNotImplemented, errors.New("httpapi: remote sessions are not available"))
			return
		}
		var request remote.CastRequest
		if !decode(w, r, &request) {
			return
		}
		session, err := service.Cast(r.Context(), r.PathValue("id"), request)
		if err != nil {
			writeError(w, http.StatusBadRequest, err)
			return
		}
		writeJSON(w, http.StatusOK, session)
	})
	mux.HandleFunc("POST /v1/devices/{id}/remote/stop", func(w http.ResponseWriter, r *http.Request) {
		service, ok := s.service.(RemoteService)
		if !ok {
			writeError(w, http.StatusNotImplemented, errors.New("httpapi: remote sessions are not available"))
			return
		}
		if err := service.RemoteStop(r.Context(), r.PathValue("id")); err != nil {
			writeError(w, http.StatusBadRequest, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	})
	mux.HandleFunc("GET /v1/devices/{id}/remote", func(w http.ResponseWriter, r *http.Request) {
		service, ok := s.service.(RemoteService)
		if !ok {
			writeError(w, http.StatusNotImplemented, errors.New("httpapi: remote sessions are not available"))
			return
		}
		session, err := service.RemoteStatus(r.Context(), r.PathValue("id"))
		if err != nil {
			writeError(w, http.StatusBadRequest, err)
			return
		}
		writeJSON(w, http.StatusOK, session)
	})
	mux.HandleFunc("GET /v1/devices/{id}/remote/clipboard", func(w http.ResponseWriter, r *http.Request) {
		service, ok := s.service.(RemoteService)
		if !ok {
			writeError(w, http.StatusNotImplemented, errors.New("httpapi: remote sessions are not available"))
			return
		}
		clipboard, err := service.RemoteClipboardGet(r.Context(), r.PathValue("id"))
		if err != nil {
			writeError(w, http.StatusBadRequest, err)
			return
		}
		writeJSON(w, http.StatusOK, clipboard)
	})
	mux.HandleFunc("POST /v1/devices/{id}/remote/clipboard", func(w http.ResponseWriter, r *http.Request) {
		service, ok := s.service.(RemoteService)
		if !ok {
			writeError(w, http.StatusNotImplemented, errors.New("httpapi: remote sessions are not available"))
			return
		}
		var clipboard remote.Clipboard
		if !decode(w, r, &clipboard) {
			return
		}
		if err := service.RemoteClipboardSet(r.Context(), r.PathValue("id"), clipboard); err != nil {
			writeError(w, http.StatusBadRequest, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	})
	mux.HandleFunc("GET /v1/remote/clipboard", func(w http.ResponseWriter, r *http.Request) {
		service, ok := s.service.(RemoteService)
		if !ok {
			writeError(w, http.StatusNotImplemented, errors.New("httpapi: remote sessions are not available"))
			return
		}
		clipboard, err := service.LocalClipboardGet(r.Context())
		if err != nil {
			writeError(w, http.StatusBadRequest, err)
			return
		}
		writeJSON(w, http.StatusOK, clipboard)
	})
	mux.HandleFunc("POST /v1/remote/clipboard", func(w http.ResponseWriter, r *http.Request) {
		service, ok := s.service.(RemoteService)
		if !ok {
			writeError(w, http.StatusNotImplemented, errors.New("httpapi: remote sessions are not available"))
			return
		}
		var clipboard remote.Clipboard
		if !decode(w, r, &clipboard) {
			return
		}
		if err := service.LocalClipboardSet(r.Context(), clipboard); err != nil {
			writeError(w, http.StatusBadRequest, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	})
	mux.HandleFunc("GET /v1/remote/cast/pending", func(w http.ResponseWriter, r *http.Request) {
		service, ok := s.service.(CastApprovalService)
		if !ok {
			writeJSON(w, http.StatusOK, []PendingCast{})
			return
		}
		writeJSON(w, http.StatusOK, service.PendingCasts(r.Context()))
	})
	mux.HandleFunc("POST /v1/remote/cast/decision", func(w http.ResponseWriter, r *http.Request) {
		service, ok := s.service.(CastApprovalService)
		if !ok {
			writeError(w, http.StatusNotImplemented, errors.New("httpapi: cast approval is not available"))
			return
		}
		var request CastDecisionRequest
		if !decode(w, r, &request) {
			return
		}
		if err := service.CastDecision(r.Context(), request); err != nil {
			writeError(w, http.StatusBadRequest, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	})
	mux.HandleFunc("GET /v1/devices/{id}/target", func(w http.ResponseWriter, r *http.Request) {
		info, err := s.service.Target(r.Context(), r.PathValue("id"))
		if err != nil {
			writeError(w, http.StatusBadRequest, err)
			return
		}
		writeJSON(w, http.StatusOK, info)
	})
	mux.HandleFunc("POST /v1/devices/{id}/keys", func(w http.ResponseWriter, r *http.Request) {
		var request RedeployRequest
		if !decodeOptional(w, r, &request) {
			return
		}
		if err := s.service.RedeployKeys(r.Context(), r.PathValue("id"), request); err != nil {
			writeError(w, http.StatusBadRequest, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	})
	mux.HandleFunc("POST /v1/panic", func(w http.ResponseWriter, r *http.Request) {
		if err := s.service.Panic(r.Context()); err != nil {
			writeError(w, http.StatusBadRequest, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	})
	mux.HandleFunc("GET /v1/keys", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, s.service.Keys(r.Context()))
	})
	mux.HandleFunc("POST /v1/keys/{id}/select", func(w http.ResponseWriter, r *http.Request) {
		if err := s.service.SelectKey(r.Context(), r.PathValue("id")); err != nil {
			writeError(w, http.StatusBadRequest, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	})
	mux.HandleFunc("POST /v1/keys/rotate", func(w http.ResponseWriter, r *http.Request) {
		fingerprint, err := s.service.RotateKey(r.Context())
		if err != nil {
			writeError(w, http.StatusBadRequest, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{"fingerprint": fingerprint})
	})
	mux.HandleFunc("POST /v1/keys/share/start", func(w http.ResponseWriter, r *http.Request) {
		response, err := s.service.ShareStart(r.Context())
		if err != nil {
			writeError(w, http.StatusBadRequest, err)
			return
		}
		writeJSON(w, http.StatusOK, response)
	})
	mux.HandleFunc("POST /v1/pair/check", func(w http.ResponseWriter, r *http.Request) {
		var request PairCheckRequest
		if !decode(w, r, &request) {
			return
		}
		response, err := s.service.PairCheck(r.Context(), request)
		if err != nil {
			writeError(w, http.StatusBadRequest, err)
			return
		}
		writeJSON(w, http.StatusOK, response)
	})
	mux.HandleFunc("POST /v1/keys/share/claim", func(w http.ResponseWriter, r *http.Request) {
		var request KeyShareClaimRequest
		if !decode(w, r, &request) {
			return
		}
		response, err := s.service.ShareClaim(r.Context(), request)
		if err != nil {
			writeError(w, http.StatusBadRequest, err)
			return
		}
		writeJSON(w, http.StatusOK, response)
	})
	mux.HandleFunc("POST /v1/keys/receive", func(w http.ResponseWriter, r *http.Request) {
		var request KeyReceiveRequest
		if !decode(w, r, &request) {
			return
		}
		response, err := s.service.ShareReceive(r.Context(), request)
		if err != nil {
			writeError(w, http.StatusBadRequest, err)
			return
		}
		writeJSON(w, http.StatusOK, response)
	})
	mux.HandleFunc("GET /v1/managers", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, s.service.Managers(r.Context()))
	})
	mux.HandleFunc("GET /v1/targets", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, s.service.Targets(r.Context()))
	})
	mux.HandleFunc("POST /v1/managers/{id}/remove", func(w http.ResponseWriter, r *http.Request) {
		if err := s.service.RemoveManager(r.Context(), r.PathValue("id")); err != nil {
			writeError(w, http.StatusBadRequest, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	})
	mux.HandleFunc("POST /v1/targets/{id}/remove", func(w http.ResponseWriter, r *http.Request) {
		if err := s.service.RemoveTarget(r.Context(), r.PathValue("id")); err != nil {
			writeError(w, http.StatusBadRequest, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	})
	mux.HandleFunc("POST /v1/registration/reset", func(w http.ResponseWriter, r *http.Request) {
		if err := s.service.ResetRegistration(r.Context()); err != nil {
			writeError(w, http.StatusBadRequest, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	})
	mux.HandleFunc("GET /v1/jobs", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, s.service.Jobs(r.Context()))
	})
	mux.HandleFunc("GET /v1/jobs/local", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, s.service.LocalJobs(r.Context()))
	})
	mux.HandleFunc("GET /v1/jobs/{id}", func(w http.ResponseWriter, r *http.Request) {
		job, err := s.service.Job(r.Context(), r.PathValue("id"))
		if err != nil {
			writeError(w, http.StatusNotFound, err)
			return
		}
		writeJSON(w, http.StatusOK, job)
	})
	mux.HandleFunc("GET /v1/jobs/{id}/events", s.events)
	mux.HandleFunc("POST /v1/jobs/{id}/cancel", func(w http.ResponseWriter, r *http.Request) {
		if err := s.service.Cancel(r.Context(), r.PathValue("id")); err != nil {
			writeError(w, http.StatusBadRequest, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	})
	mux.HandleFunc("POST /v1/jobs/{id}/confirm", func(w http.ResponseWriter, r *http.Request) {
		confirmer := Manager(r.Context())
		if confirmer == "" {
			confirmer = "local"
		}
		if err := s.service.Confirm(r.Context(), r.PathValue("id"), confirmer); err != nil {
			writeError(w, http.StatusBadRequest, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	})
	mux.HandleFunc("POST /v1/pair/start", func(w http.ResponseWriter, r *http.Request) {
		var request PairRequest
		if !decode(w, r, &request) {
			return
		}
		response, err := s.service.PairStart(r.Context(), request)
		if err != nil {
			writeError(w, http.StatusBadRequest, err)
			return
		}
		writeJSON(w, http.StatusOK, response)
	})
	mux.HandleFunc("POST /v1/pair/confirm", func(w http.ResponseWriter, r *http.Request) {
		var request PairConfirmRequest
		if !decode(w, r, &request) {
			return
		}
		if err := s.service.PairConfirm(r.Context(), request); err != nil {
			writeError(w, http.StatusBadRequest, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	})
	mux.HandleFunc("GET /v1/pair/pending", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, s.service.PairPending(r.Context()))
	})
	mux.HandleFunc("GET /v1/iso/source", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, ISOSourceRequest{Source: s.service.ISOSource(r.Context())})
	})
	mux.HandleFunc("POST /v1/iso/source", func(w http.ResponseWriter, r *http.Request) {
		var request ISOSourceRequest
		if !decode(w, r, &request) {
			return
		}
		if err := s.service.SetISOSource(r.Context(), request.Source); err != nil {
			writeError(w, http.StatusBadRequest, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	})
	mux.HandleFunc("POST /v1/iso/deploytarget", func(w http.ResponseWriter, r *http.Request) {
		var request ISORequest
		if !decode(w, r, &request) {
			return
		}
		job, err := s.service.BuildISO(r.Context(), request)
		if err != nil {
			writeError(w, http.StatusBadRequest, err)
			return
		}
		writeJSON(w, http.StatusAccepted, map[string]string{"job": job})
	})
	mux.HandleFunc("POST /v1/publish", func(w http.ResponseWriter, r *http.Request) {
		var request PublishRequest
		if !decode(w, r, &request) {
			return
		}
		job, err := s.service.Publish(r.Context(), request)
		if err != nil {
			writeError(w, http.StatusBadRequest, err)
			return
		}
		writeJSON(w, http.StatusAccepted, map[string]string{"job": job})
	})

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if Peer(r.Context()) != "local" && !publicRequest(r) {
			fingerprint, err := s.authenticate(r)
			if err != nil {
				writeError(w, http.StatusUnauthorized, err)
				return
			}
			r = r.WithContext(WithManager(r.Context(), fingerprint))
		}
		mux.ServeHTTP(w, r)
	})
}

func publicRequest(r *http.Request) bool {
	switch r.Method + " " + r.URL.Path {
	case "GET /v1/status", "GET /v1/devices", "GET /v1/server/descriptor", "POST /v1/server/enroll", "POST /v1/pair/start", "POST /v1/keys/share/claim":
		return true
	}
	return false
}

func (s *Server) authenticate(r *http.Request) (string, error) {
	timestampText := r.Header.Get(TimestampHeader)
	nonce := r.Header.Get(NonceHeader)
	encoded := r.Header.Get(SignatureHeader)
	if timestampText == "" || nonce == "" || encoded == "" {
		return "", errors.New("httpapi: management signature is missing")
	}
	seconds, err := strconv.ParseInt(timestampText, 10, 64)
	if err != nil {
		return "", errors.New("httpapi: invalid request timestamp")
	}
	issued := time.Unix(seconds, 0)
	if drift := time.Since(issued); drift > SignatureWindow || drift < -SignatureWindow {
		return "", errors.New("httpapi: request timestamp is outside the accepted window")
	}
	if len(nonce) < 16 {
		return "", errors.New("httpapi: request nonce is too short")
	}
	raw, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		return "", errors.New("httpapi: invalid signature header")
	}
	var signatures []ManagementSignature
	if err := json.Unmarshal(raw, &signatures); err != nil {
		return "", errors.New("httpapi: invalid signature header")
	}
	if len(signatures) == 0 {
		return "", errors.New("httpapi: no management signature was supplied")
	}
	base := signatureBase(r.Method, r.URL.Path, seconds, nonce)
	authorized := ""
	for _, signature := range signatures {
		decoded, err := base64.StdEncoding.DecodeString(signature.Signature)
		if err != nil {
			continue
		}
		payload := base + "\n" + signature.Key
		fingerprint, err := s.service.AuthenticateManagement(r.Context(), signature.Key, []byte(payload), decoded)
		if err == nil {
			authorized = fingerprint
			break
		}
	}
	if authorized == "" {
		return "", errors.New("httpapi: no authorized management key signed the request")
	}
	if !s.consumeNonce(nonce, issued) {
		return "", errors.New("httpapi: request nonce was already used")
	}
	return authorized, nil
}

func signatureBase(method, path string, timestamp int64, nonce string) string {
	return fmt.Sprintf("%s\n%s\n%s\n%d\n%s", SignatureScope, method, path, timestamp, nonce)
}

func (s *Server) consumeNonce(nonce string, issued time.Time) bool {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	cutoff := time.Now().Add(-4 * SignatureWindow)
	for key, seen := range s.nonces {
		if seen.Before(cutoff) {
			delete(s.nonces, key)
		}
	}
	if _, ok := s.nonces[nonce]; ok {
		return false
	}
	s.nonces[nonce] = issued
	return true
}

func (s *Server) ServeLocal(ctx context.Context, socketPath string) error {
	_ = os.Remove(socketPath)
	if err := os.MkdirAll(filepathDir(socketPath), 0o750); err != nil {
		return err
	}
	listener, err := net.Listen("unix", socketPath)
	if err != nil {
		return err
	}
	if err := os.Chmod(socketPath, 0o660); err != nil {
		listener.Close()
		return err
	}
	server := &http.Server{
		ConnContext: func(ctx context.Context, connection net.Conn) context.Context {
			if uid, gid, pid, ok := peerOwner(connection); ok {
				return WithOwner(ctx, uid, gid, pid)
			}
			return ctx
		},
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			s.Handler().ServeHTTP(w, r.WithContext(WithPeer(r.Context(), "local")))
		}),
	}
	go func() {
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = server.Shutdown(shutdownCtx)
	}()
	err = server.Serve(listener)
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}

func (s *Server) ServeTLS(ctx context.Context, address string, certificate tls.Certificate, verify func(*x509.Certificate) error) error {
	listener, err := net.Listen("tcp", address)
	if err != nil {
		return err
	}
	return s.ServeTLSListener(ctx, listener, certificate, verify)
}

func (s *Server) ServeTLSListener(ctx context.Context, listener net.Listener, certificate tls.Certificate, verify func(*x509.Certificate) error) error {
	tlsConfig := &tls.Config{
		Certificates: []tls.Certificate{certificate},
		ClientAuth:   tls.RequireAnyClientCert,
		MinVersion:   tls.VersionTLS13,
		VerifyPeerCertificate: func(rawCerts [][]byte, _ [][]*x509.Certificate) error {
			if len(rawCerts) == 0 {
				return errors.New("httpapi: missing client certificate")
			}
			cert, err := x509.ParseCertificate(rawCerts[0])
			if err != nil {
				return err
			}
			if verify != nil {
				return verify(cert)
			}
			return nil
		},
	}
	server := &http.Server{
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			peer := ""
			if r.TLS != nil && len(r.TLS.PeerCertificates) > 0 {
				if public, ok := r.TLS.PeerCertificates[0].PublicKey.(ed25519.PublicKey); ok {
					peer = identity.Fingerprint(public)
				}
			}
			address := ""
			if host, _, err := net.SplitHostPort(r.RemoteAddr); err == nil {
				address = strings.Trim(host, "[]")
			} else {
				address = strings.Trim(r.RemoteAddr, "[]")
			}
			ctx := WithPeerAddress(WithPeer(r.Context(), peer), address)
			s.Handler().ServeHTTP(w, r.WithContext(ctx))
		}),
	}
	go func() {
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = server.Shutdown(shutdownCtx)
	}()
	err := server.Serve(tls.NewListener(listener, tlsConfig))
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}

func (s *Server) events(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeError(w, http.StatusInternalServerError, errors.New("httpapi: streaming unsupported"))
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")

	var last time.Time
	send := func() bool {
		job, err := s.service.Job(r.Context(), id)
		if err != nil {
			return false
		}
		if !job.Updated.Equal(last) {
			last = job.Updated
			data, _ := json.Marshal(job)
			_, _ = fmt.Fprintf(w, "data: %s\n\n", data)
			flusher.Flush()
		}
		return true
	}
	if !send() {
		return
	}
	ticker := time.NewTicker(500 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-ticker.C:
			if !send() {
				return
			}
		}
	}
}

func decode(w http.ResponseWriter, r *http.Request, value any) bool {
	if r.Body == nil {
		writeError(w, http.StatusBadRequest, errors.New("httpapi: missing body"))
		return false
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20))
	if err := decoder.Decode(value); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return false
	}
	return true
}

func decodeOptional(w http.ResponseWriter, r *http.Request, value any) bool {
	if r.Body == nil {
		return true
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20))
	if err := decoder.Decode(value); err != nil {
		if errors.Is(err, io.EOF) {
			return true
		}
		writeError(w, http.StatusBadRequest, err)
		return false
	}
	return true
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

func writeError(w http.ResponseWriter, status int, err error) {
	writeJSON(w, status, map[string]string{"error": err.Error()})
}

func filepathDir(path string) string {
	for index := len(path) - 1; index >= 0; index-- {
		if path[index] == '/' {
			return path[:index]
		}
	}
	return "."
}
