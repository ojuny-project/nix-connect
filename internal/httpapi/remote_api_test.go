package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/ojuny-project/nix-connect/internal/remote"
)

type remoteFakeService struct {
	*fakeService
	session    remote.Session
	clipboard  remote.Clipboard
	stopped    bool
	castQueue  []PendingCast
	castChoice *CastDecisionRequest
}

func (s *remoteFakeService) PendingCasts(context.Context) []PendingCast {
	return s.castQueue
}
func (s *remoteFakeService) CastDecision(_ context.Context, request CastDecisionRequest) error {
	s.castChoice = &request
	return nil
}

func (s *remoteFakeService) RemoteIn(context.Context, string, remote.Request) (remote.Session, error) {
	return s.session, nil
}
func (s *remoteFakeService) Cast(context.Context, string, remote.CastRequest) (remote.Session, error) {
	return s.session, nil
}
func (s *remoteFakeService) RemoteStop(context.Context, string) error {
	s.stopped = true
	return nil
}
func (s *remoteFakeService) RemoteStatus(context.Context, string) (remote.Session, error) {
	return s.session, nil
}
func (s *remoteFakeService) RemoteClipboardGet(context.Context, string) (remote.Clipboard, error) {
	return s.clipboard, nil
}
func (s *remoteFakeService) RemoteClipboardSet(context.Context, string, remote.Clipboard) error {
	return nil
}
func (s *remoteFakeService) LocalClipboardGet(context.Context) (remote.Clipboard, error) {
	return s.clipboard, nil
}
func (s *remoteFakeService) LocalClipboardSet(context.Context, remote.Clipboard) error {
	return nil
}

// INVENTORY: remote.api.1
func TestRemoteAPIEndpoints(t *testing.T) {
	service := &remoteFakeService{
		fakeService: &fakeService{},
		session: remote.Session{SessionID: "session1", Role: remote.RoleServer, State: remote.StateWaitingPairing,
			Connected: true, Port: remote.BasePort, App: remote.DefaultApp, StartedAt: time.Unix(100, 0)},
		clipboard: remote.Clipboard{SessionID: "session1", Text: "hello"},
	}
	handler := localHandler(NewServer(service, nil))

	recorder := apiRequest(t, handler, http.MethodPost, "/v1/devices/peer/remote-in", `{"sessionId":"session1","pin":"1234"}`)
	if recorder.Code != http.StatusOK {
		t.Fatalf("remote-in status %d %s", recorder.Code, recorder.Body.String())
	}
	var session remote.Session
	if err := json.Unmarshal(recorder.Body.Bytes(), &session); err != nil || session.SessionID != "session1" {
		t.Fatalf("remote-in body %s err %v", recorder.Body.String(), err)
	}
	recorder = apiRequest(t, handler, http.MethodPost, "/v1/devices/peer/cast", `{"sessionId":"session1","pin":"1234","host":"10.0.0.1"}`)
	if recorder.Code != http.StatusOK {
		t.Fatalf("cast status %d %s", recorder.Code, recorder.Body.String())
	}
	recorder = apiRequest(t, handler, http.MethodGet, "/v1/devices/peer/remote", "")
	if recorder.Code != http.StatusOK {
		t.Fatalf("status %d %s", recorder.Code, recorder.Body.String())
	}
	recorder = apiRequest(t, handler, http.MethodPost, "/v1/devices/peer/remote/stop", "")
	if recorder.Code != http.StatusOK || !service.stopped {
		t.Fatalf("stop %d %s", recorder.Code, recorder.Body.String())
	}
	recorder = apiRequest(t, handler, http.MethodGet, "/v1/devices/peer/remote/clipboard", "")
	if recorder.Code != http.StatusOK {
		t.Fatalf("clipboard get %d %s", recorder.Code, recorder.Body.String())
	}
	recorder = apiRequest(t, handler, http.MethodPost, "/v1/devices/peer/remote/clipboard", `{"text":"world"}`)
	if recorder.Code != http.StatusOK {
		t.Fatalf("clipboard set %d %s", recorder.Code, recorder.Body.String())
	}
	recorder = apiRequest(t, handler, http.MethodGet, "/v1/remote/clipboard", "")
	if recorder.Code != http.StatusOK {
		t.Fatalf("local clipboard get %d %s", recorder.Code, recorder.Body.String())
	}
	recorder = apiRequest(t, handler, http.MethodPost, "/v1/remote/clipboard", `{"text":"world"}`)
	if recorder.Code != http.StatusOK {
		t.Fatalf("local clipboard set %d %s", recorder.Code, recorder.Body.String())
	}
	service.castQueue = []PendingCast{{ID: "approval1", SessionID: "session1", PeerName: "laptop"}}
	recorder = apiRequest(t, handler, http.MethodGet, "/v1/remote/cast/pending", "")
	if recorder.Code != http.StatusOK || !strings.Contains(recorder.Body.String(), "approval1") {
		t.Fatalf("pending casts %d %s", recorder.Code, recorder.Body.String())
	}
	recorder = apiRequest(t, handler, http.MethodPost, "/v1/remote/cast/decision", `{"id":"approval1","allow":true}`)
	if recorder.Code != http.StatusOK || service.castChoice == nil || !service.castChoice.Allow {
		t.Fatalf("cast decision %d %s", recorder.Code, recorder.Body.String())
	}
}

// INVENTORY: remote.api.2
func TestRemoteAPINotImplementedWithoutService(t *testing.T) {
	handler := localHandler(NewServer(&fakeService{}, nil))
	recorder := apiRequest(t, handler, http.MethodGet, "/v1/devices/peer/remote", "")
	if recorder.Code != http.StatusNotImplemented {
		t.Fatalf("status %d", recorder.Code)
	}
}
