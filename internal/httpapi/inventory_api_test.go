package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ojuny-project/nix-connect/internal/jobs"
	"github.com/ojuny-project/nix-connect/internal/registration"
)

type failingService struct {
	*fakeService
	err error
}

func (s *failingService) Deploy(context.Context, string, DeployRequest) (string, error) {
	return "", s.err
}
func (s *failingService) Update(context.Context, string, UpdateRequest) (string, error) {
	return "", s.err
}
func (s *failingService) Register(context.Context, string, RegisterRequest) error {
	return s.err
}
func (s *failingService) Unregister(context.Context, string, string) error { return s.err }
func (s *failingService) SSH(context.Context, string) (SSHInfo, error)     { return SSHInfo{}, s.err }
func (s *failingService) Confirm(context.Context, string, string) error    { return s.err }

func apiRequest(t *testing.T, handler http.Handler, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	request := httptest.NewRequest(method, path, strings.NewReader(body))
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	return recorder
}

// INVENTORY: api.1.1
// INVENTORY: api.1.2
// INVENTORY: api.1.4
func TestAPIStatus(t *testing.T) {
	service := &fakeService{status: Status{
		ID: "id", ShortID: "short", Hostname: "host", InfoPort: 5060, ControlPort: 5061,
		Registration: registration.Record{Repository: "repo", Branch: "main", Host: "host"},
	}}
	recorder := apiRequest(t, localHandler(NewServer(service, nil)), "GET", "/v1/status", "")
	if recorder.Code != http.StatusOK || recorder.Header().Get("Content-Type") != "application/json" {
		t.Fatalf("unexpected response %d %q", recorder.Code, recorder.Header().Get("Content-Type"))
	}
	var fields map[string]any
	if err := json.Unmarshal(recorder.Body.Bytes(), &fields); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"id", "shortId", "hostname", "infoPort", "controlPort", "peers", "registration", "magicRollback"} {
		if _, ok := fields[key]; !ok {
			t.Fatalf("missing key %q", key)
		}
	}
	record := fields["registration"].(map[string]any)
	if record["repository"] != "repo" || record["branch"] != "main" || record["host"] != "host" {
		t.Fatalf("unexpected registration %+v", record)
	}
}

// INVENTORY: api.2.1
// INVENTORY: api.2.2
// INVENTORY: api.2.3
// INVENTORY: api.2.4
func TestAPIDevices(t *testing.T) {
	service := &fakeService{devices: []Device{{ID: "self", Self: true}, {ID: "peer"}}}
	recorder := apiRequest(t, localHandler(NewServer(service, nil)), "GET", "/v1/devices", "")
	if recorder.Code != http.StatusOK {
		t.Fatalf("unexpected status %d", recorder.Code)
	}
	var devices []Device
	if err := json.Unmarshal(recorder.Body.Bytes(), &devices); err != nil || len(devices) != 2 || !devices[0].Self {
		t.Fatalf("unexpected devices %+v", devices)
	}
	service.devices = []Device{{ID: "self", Self: true}}
	recorder = apiRequest(t, localHandler(NewServer(service, nil)), "GET", "/v1/devices", "")
	if err := json.Unmarshal(recorder.Body.Bytes(), &devices); err != nil || len(devices) != 1 {
		t.Fatalf("unexpected devices %+v", devices)
	}
}

// INVENTORY: api.3.1
// INVENTORY: api.3.2
// INVENTORY: api.3.3
// INVENTORY: api.3.4
func TestAPIRegister(t *testing.T) {
	handler := localHandler(NewServer(&fakeService{}, nil))
	recorder := apiRequest(t, handler, "POST", "/v1/devices/peer/register", `{"repository":"repo","branch":"main","host":"host"}`)
	if recorder.Code != http.StatusOK || strings.TrimSpace(recorder.Body.String()) != `{"ok":true}` {
		t.Fatalf("unexpected response %d %q", recorder.Code, recorder.Body.String())
	}
	failing := localHandler(NewServer(&failingService{fakeService: &fakeService{}, err: os.ErrInvalid}, nil))
	recorder = apiRequest(t, failing, "POST", "/v1/devices/peer/register", `{"repository":"repo","branch":"main","host":"host"}`)
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("unexpected status %d", recorder.Code)
	}
	recorder = apiRequest(t, handler, "POST", "/v1/devices/peer/register", `not json`)
	if recorder.Code != http.StatusBadRequest || !strings.Contains(recorder.Body.String(), "error") {
		t.Fatalf("unexpected response %d %q", recorder.Code, recorder.Body.String())
	}
	oversize := `{"repository":"` + strings.Repeat("a", 1<<20) + `"}`
	recorder = apiRequest(t, handler, "POST", "/v1/devices/peer/register", oversize)
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("unexpected status %d", recorder.Code)
	}
}

// INVENTORY: api.4.1
// INVENTORY: api.4.2
// INVENTORY: api.4.3
// INVENTORY: api.4.4
// INVENTORY: api.4.5
func TestAPIUnregister(t *testing.T) {
	service := &fakeService{}
	handler := localHandler(NewServer(service, nil))
	for _, body := range []string{"", `{"password":"pw"}`, ""} {
		recorder := apiRequest(t, handler, "POST", "/v1/devices/peer/unregister", body)
		if recorder.Code != http.StatusOK || strings.TrimSpace(recorder.Body.String()) != `{"ok":true}` {
			t.Fatalf("unexpected response %d %q", recorder.Code, recorder.Body.String())
		}
	}
	recorder := apiRequest(t, handler, "POST", "/v1/devices/peer/unregister", `{`)
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("unexpected status %d", recorder.Code)
	}
}

// INVENTORY: api.5.1
// INVENTORY: api.5.3
// INVENTORY: api.5.4
func TestAPIDeploy(t *testing.T) {
	handler := localHandler(NewServer(&fakeService{}, nil))
	recorder := apiRequest(t, handler, "POST", "/v1/devices/unknown/deploy", `{}`)
	if recorder.Code != http.StatusAccepted || !strings.Contains(recorder.Body.String(), `"job":"job"`) {
		t.Fatalf("unexpected response %d %q", recorder.Code, recorder.Body.String())
	}
	failing := localHandler(NewServer(&failingService{fakeService: &fakeService{}, err: os.ErrPermission}, nil))
	recorder = apiRequest(t, failing, "POST", "/v1/devices/peer/deploy", `{}`)
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("unexpected status %d", recorder.Code)
	}
}

// INVENTORY: api.6.1
// INVENTORY: api.6.3
// INVENTORY: api.6.4
func TestAPIUpdate(t *testing.T) {
	handler := localHandler(NewServer(&fakeService{}, nil))
	recorder := apiRequest(t, handler, "POST", "/v1/devices/peer/update", `{}`)
	if recorder.Code != http.StatusAccepted || !strings.Contains(recorder.Body.String(), `"job":"job"`) {
		t.Fatalf("unexpected response %d %q", recorder.Code, recorder.Body.String())
	}
	recorder = apiRequest(t, handler, "POST", "/v1/devices/peer/update", "")
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("unexpected status %d", recorder.Code)
	}
	failing := localHandler(NewServer(&failingService{fakeService: &fakeService{}, err: os.ErrPermission}, nil))
	recorder = apiRequest(t, failing, "POST", "/v1/devices/peer/update", `{}`)
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("unexpected status %d", recorder.Code)
	}
}

// INVENTORY: api.7.1
// INVENTORY: api.7.2
// INVENTORY: api.7.3
// INVENTORY: api.7.4
func TestAPISSH(t *testing.T) {
	handler := localHandler(NewServer(&fakeService{}, nil))
	recorder := apiRequest(t, handler, "POST", "/v1/devices/peer/ssh", "")
	if recorder.Code != http.StatusOK {
		t.Fatalf("unexpected status %d", recorder.Code)
	}
	var info SSHInfo
	if err := json.Unmarshal(recorder.Body.Bytes(), &info); err != nil || info.Host == "" || info.User == "" || info.Port == 0 {
		t.Fatalf("unexpected info %+v", info)
	}
	failing := localHandler(NewServer(&failingService{fakeService: &fakeService{}, err: os.ErrNotExist}, nil))
	recorder = apiRequest(t, failing, "POST", "/v1/devices/x/ssh", "")
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("unexpected status %d", recorder.Code)
	}
}

// INVENTORY: api.8.1
// INVENTORY: api.8.2
// INVENTORY: api.8.3
// INVENTORY: api.8.4
func TestAPIJobs(t *testing.T) {
	service := &fakeService{jobs: []jobs.Job{{ID: "old"}, {ID: "new"}}}
	recorder := apiRequest(t, localHandler(NewServer(service, nil)), "GET", "/v1/jobs", "")
	var list []jobs.Job
	if recorder.Code != http.StatusOK || json.Unmarshal(recorder.Body.Bytes(), &list) != nil || len(list) != 2 {
		t.Fatalf("unexpected response %d %q", recorder.Code, recorder.Body.String())
	}
	service.jobs = []jobs.Job{}
	recorder = apiRequest(t, localHandler(NewServer(service, nil)), "GET", "/v1/jobs", "")
	if strings.TrimSpace(recorder.Body.String()) != "[]" {
		t.Fatalf("unexpected empty body %q", recorder.Body.String())
	}
}

// INVENTORY: jobs.20.4
func TestAPIJobHasNoLogContent(t *testing.T) {
	job := jobs.Job{ID: "abc", Kind: jobs.KindDeploy, Error: "err"}
	service := &fakeService{jobs: []jobs.Job{job}}
	recorder := apiRequest(t, localHandler(NewServer(service, nil)), "GET", "/v1/jobs/abc", "")
	if strings.Contains(recorder.Body.String(), `"log"`) || strings.Contains(recorder.Body.String(), `"line"`) {
		t.Fatalf("job response carries log content: %s", recorder.Body.String())
	}
}

// INVENTORY: api.9.1
// INVENTORY: api.9.2
// INVENTORY: api.9.4
func TestAPIJobDetail(t *testing.T) {
	job := jobs.Job{ID: "abc", Kind: jobs.KindDeploy, Owner: "o", Target: "t", Updated: time.Now()}
	service := &fakeService{jobs: []jobs.Job{job}}
	recorder := apiRequest(t, localHandler(NewServer(service, nil)), "GET", "/v1/jobs/abc", "")
	if recorder.Code != http.StatusOK || !strings.Contains(recorder.Body.String(), `"id":"abc"`) || !strings.Contains(recorder.Body.String(), `"kind":"deploy"`) {
		t.Fatalf("unexpected response %d %q", recorder.Code, recorder.Body.String())
	}
	recorder = apiRequest(t, localHandler(NewServer(service, nil)), "GET", "/v1/jobs/missing", "")
	if recorder.Code != http.StatusNotFound || !strings.Contains(recorder.Body.String(), "error") {
		t.Fatalf("unexpected response %d %q", recorder.Code, recorder.Body.String())
	}
}

// INVENTORY: api.10.1
// INVENTORY: api.10.2
// INVENTORY: api.10.3
// INVENTORY: api.10.4
func TestAPIEvents(t *testing.T) {
	job := jobs.Job{ID: "abc", Updated: time.Now()}
	service := &fakeService{jobs: []jobs.Job{job}}
	handler := localHandler(NewServer(service, nil))
	ctx, cancel := context.WithCancel(context.Background())
	request := httptest.NewRequest("GET", "/v1/jobs/abc/events", nil).WithContext(ctx)
	recorder := httptest.NewRecorder()
	done := make(chan struct{})
	go func() {
		handler.ServeHTTP(recorder, request)
		close(done)
	}()
	time.Sleep(50 * time.Millisecond)
	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("events handler did not stop")
	}
	if recorder.Code != http.StatusOK || recorder.Header().Get("Content-Type") != "text/event-stream" || !strings.Contains(recorder.Body.String(), "data: ") {
		t.Fatalf("unexpected response %d %q %q", recorder.Code, recorder.Header().Get("Content-Type"), recorder.Body.String())
	}
}

// INVENTORY: api.11.1
// INVENTORY: api.11.2
func TestAPICancel(t *testing.T) {
	handler := localHandler(NewServer(&fakeService{}, nil))
	recorder := apiRequest(t, handler, "POST", "/v1/jobs/abc/cancel", "")
	if recorder.Code != http.StatusOK || strings.TrimSpace(recorder.Body.String()) != `{"ok":true}` {
		t.Fatalf("unexpected response %d %q", recorder.Code, recorder.Body.String())
	}
}

// INVENTORY: api.12.1
// INVENTORY: api.12.3
// INVENTORY: api.12.4
// INVENTORY: service.19.2
// INVENTORY: service.19.3
func TestAPIConfirm(t *testing.T) {
	service := &fakeService{}
	handler := localHandler(NewServer(service, nil))
	recorder := apiRequest(t, handler, "POST", "/v1/jobs/abc/confirm", "")
	if recorder.Code != http.StatusOK || service.confirmer != "local" {
		t.Fatalf("unexpected result %d %q", recorder.Code, service.confirmer)
	}
}

// INVENTORY: api.13.1
// INVENTORY: api.13.2
// INVENTORY: api.13.3
func TestAPIPairStart(t *testing.T) {
	handler := NewServer(&fakeService{}, nil).Handler()
	recorder := apiRequest(t, handler, "POST", "/v1/pair/start", `{"peerId":"peer"}`)
	if recorder.Code != http.StatusOK || !strings.Contains(recorder.Body.String(), "123456") {
		t.Fatalf("unexpected response %d %q", recorder.Code, recorder.Body.String())
	}
}

// INVENTORY: api.14.1
// INVENTORY: api.14.2
func TestAPIPairConfirm(t *testing.T) {
	handler := localHandler(NewServer(&fakeService{}, nil))
	recorder := apiRequest(t, handler, "POST", "/v1/pair/confirm", `{"id":"pair","code":"123456"}`)
	if recorder.Code != http.StatusOK {
		t.Fatalf("unexpected status %d", recorder.Code)
	}
}

// INVENTORY: api.15.1
// INVENTORY: api.15.2
// INVENTORY: api.15.3
// INVENTORY: api.15.4
func TestAPIKeyShare(t *testing.T) {
	handler := localHandler(NewServer(&fakeService{}, nil))
	recorder := apiRequest(t, handler, "POST", "/v1/keys/share/start", "")
	if recorder.Code != http.StatusOK || !strings.Contains(recorder.Body.String(), "secret") {
		t.Fatalf("unexpected response %d %q", recorder.Code, recorder.Body.String())
	}
	recorder = apiRequest(t, handler, "POST", "/v1/keys/share/claim", `{"id":"share"}`)
	if recorder.Code != http.StatusOK {
		t.Fatalf("unexpected status %d", recorder.Code)
	}
	recorder = apiRequest(t, handler, "POST", "/v1/keys/receive", `{"address":"source","secret":"secret"}`)
	if recorder.Code != http.StatusOK {
		t.Fatalf("unexpected status %d", recorder.Code)
	}
}

// INVENTORY: api.16.1
// INVENTORY: api.16.2
// INVENTORY: api.16.3
func TestAPIIso(t *testing.T) {
	handler := localHandler(NewServer(&fakeService{}, nil))
	recorder := apiRequest(t, handler, "POST", "/v1/iso/deploytarget", `{}`)
	if recorder.Code != http.StatusAccepted || !strings.Contains(recorder.Body.String(), `"job":"job"`) {
		t.Fatalf("unexpected response %d %q", recorder.Code, recorder.Body.String())
	}
}

// INVENTORY: api.17.1
// INVENTORY: api.17.2
// INVENTORY: api.17.3
func TestAPIPublish(t *testing.T) {
	handler := localHandler(NewServer(&fakeService{}, nil))
	recorder := apiRequest(t, handler, "POST", "/v1/publish", `{"remoteUrl":"repo"}`)
	if recorder.Code != http.StatusAccepted || !strings.Contains(recorder.Body.String(), `"job":"job"`) {
		t.Fatalf("unexpected response %d %q", recorder.Code, recorder.Body.String())
	}
}

func TestAPIPush(t *testing.T) {
	handler := localHandler(NewServer(&fakeService{}, nil))
	recorder := apiRequest(t, handler, "POST", "/v1/devices/peer/push", `{"password":"pw"}`)
	if recorder.Code != http.StatusAccepted || !strings.Contains(recorder.Body.String(), `"job":"job"`) {
		t.Fatalf("unexpected response %d %q", recorder.Code, recorder.Body.String())
	}
}

// INVENTORY: api.18.1
// INVENTORY: api.18.2
// INVENTORY: api.18.3
// INVENTORY: api.20.1
// INVENTORY: api.20.2
// INVENTORY: api.20.4
func TestLocalSocketSetup(t *testing.T) {
	socket := filepath.Join(t.TempDir(), "control.sock")
	ctx, cancel := context.WithCancel(context.Background())
	server := NewServer(&fakeService{status: Status{Hostname: "local"}}, nil)
	done := make(chan error, 1)
	go func() { done <- server.ServeLocal(ctx, socket) }()
	deadline := time.Now().Add(2 * time.Second)
	for {
		if _, err := os.Stat(socket); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("socket did not appear")
		}
		time.Sleep(10 * time.Millisecond)
	}
	info, err := os.Stat(socket)
	if err != nil || info.Mode().Perm() != 0o660 {
		t.Fatalf("unexpected socket %v %v", info, err)
	}
	client := &http.Client{Transport: &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", socket)
	}}}
	response, err := client.Get("http://localhost/v1/status")
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		t.Fatalf("unexpected status %d", response.StatusCode)
	}
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("server did not stop")
	}
}

// INVENTORY: api.29.1
// INVENTORY: api.29.2
func TestBodyLimit(t *testing.T) {
	handler := localHandler(NewServer(&fakeService{}, nil))
	body := bytes.Repeat([]byte("a"), (1<<20)+1)
	recorder := apiRequest(t, handler, "POST", "/v1/devices/peer/register", string(body))
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("unexpected status %d", recorder.Code)
	}
}

// INVENTORY: deploy.13.3
// INVENTORY: api.31.1
// INVENTORY: api.31.2
// INVENTORY: api.31.3
// INVENTORY: api.31.4
func TestErrorEnvelope(t *testing.T) {
	handler := localHandler(NewServer(&failingService{fakeService: &fakeService{}, err: os.ErrPermission}, nil))
	recorder := apiRequest(t, handler, "POST", "/v1/devices/peer/deploy", `{}`)
	var body map[string]string
	if recorder.Code != http.StatusBadRequest || json.Unmarshal(recorder.Body.Bytes(), &body) != nil || body["error"] == "" {
		t.Fatalf("unexpected response %d %q", recorder.Code, recorder.Body.String())
	}
}
