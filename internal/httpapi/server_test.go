package httpapi

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/ojuny-project/nix-connect/internal/jobs"
	"github.com/ojuny-project/nix-connect/internal/pairing"
	"github.com/ojuny-project/nix-connect/internal/trust"
)

type fakeService struct {
	status         Status
	devices        []Device
	jobs           []jobs.Job
	confirmer      string
	ownerUID       int
	ownerGID       int
	ownerKnown     bool
	authorized     map[string]bool
	signatureCalls int
	lastManager    string
	redeploy       RedeployRequest
	selectedKey    string
	panicked       bool
	shareStarted   bool
	shareReceived  KeyReceiveRequest
	isoSource      string
	removedManager string
	removedTarget  string
}

type scanningService struct {
	*fakeService
	found int
}

func (s *scanningService) ScanDiscovery(context.Context) int {
	return s.found
}

func (f *fakeService) Status(ctx context.Context) Status {
	return f.status
}

func (f *fakeService) Devices(ctx context.Context) []Device {
	return f.devices
}

func (f *fakeService) InspectFlake(ctx context.Context, request FlakeInspectRequest) (FlakeInfo, error) {
	return FlakeInfo{Repository: request.Repository, Ojuny: true, Hosts: []string{"host"}}, nil
}

func (f *fakeService) Register(ctx context.Context, id string, request RegisterRequest) error {
	return nil
}

func (f *fakeService) Unregister(ctx context.Context, id string, password string) error {
	return nil
}

func (f *fakeService) Deploy(ctx context.Context, id string, request DeployRequest) (string, error) {
	return "job", nil
}

func (f *fakeService) Update(ctx context.Context, id string, request UpdateRequest) (string, error) {
	return "job", nil
}

func (f *fakeService) SSH(ctx context.Context, id string) (SSHInfo, error) {
	return SSHInfo{Host: "10.0.0.1", User: "nixos", Port: 22}, nil
}

func (f *fakeService) Target(ctx context.Context, id string) (TargetInfo, error) {
	return TargetInfo{Firmware: "efi", Disks: []Disk{{Path: "/dev/nvme0n1", Type: "disk"}}}, nil
}

func (f *fakeService) Jobs(ctx context.Context) []jobs.Job {
	return f.jobs
}

func (f *fakeService) LocalJobs(ctx context.Context) []jobs.Job {
	return f.jobs
}

func (f *fakeService) Job(ctx context.Context, id string) (jobs.Job, error) {
	for _, job := range f.jobs {
		if job.ID == id {
			return job, nil
		}
	}
	return jobs.Job{}, context.Canceled
}

func (f *fakeService) Confirm(ctx context.Context, id, confirmer string) error {
	f.confirmer = confirmer
	return nil
}

func (f *fakeService) Cancel(ctx context.Context, id string) error {
	return nil
}

func (f *fakeService) PairStart(ctx context.Context, request PairRequest) (PairResponse, error) {
	return PairResponse{ID: "pair", Code: "123456"}, nil
}

func (f *fakeService) PairCheck(ctx context.Context, request PairCheckRequest) (PairCheckResponse, error) {
	return PairCheckResponse{Accepted: true}, nil
}

func (f *fakeService) PairConfirm(ctx context.Context, request PairConfirmRequest) error {
	return nil
}

func (f *fakeService) PairPending(ctx context.Context) []pairing.Request {
	return []pairing.Request{{ID: "pair", PeerID: "peer", Code: "123456", ManagerKey: "ssh-ed25519 AAAA"}}
}

func (f *fakeService) RedeployKeys(ctx context.Context, id string, request RedeployRequest) error {
	f.redeploy = request
	return nil
}

func (f *fakeService) Panic(ctx context.Context) error {
	f.panicked = true
	return nil
}

func (f *fakeService) Keys(ctx context.Context) []KeyInfo {
	return []KeyInfo{{Fingerprint: "SHA256:key", Selected: true}}
}

func (f *fakeService) SelectKey(ctx context.Context, fingerprint string) error {
	f.selectedKey = fingerprint
	return nil
}

func (f *fakeService) RotateKey(ctx context.Context) (string, error) {
	return "SHA256:rotated", nil
}

func (f *fakeService) ShareStart(ctx context.Context) (KeyShareStartResponse, error) {
	f.shareStarted = true
	return KeyShareStartResponse{ID: "share", Secret: "secret", Code: "123456"}, nil
}

func (f *fakeService) ShareClaim(ctx context.Context, request KeyShareClaimRequest) (KeyShareClaimResponse, error) {
	return KeyShareClaimResponse{SourceID: "source", PublicKey: "ssh-ed25519 AAAA"}, nil
}

func (f *fakeService) ShareReceive(ctx context.Context, request KeyReceiveRequest) (KeyShareClaimResponse, error) {
	f.shareReceived = request
	return KeyShareClaimResponse{SourceID: "source", PublicKey: "ssh-ed25519 AAAA", Code: "123456"}, nil
}

func (f *fakeService) Managers(ctx context.Context) []trust.Manager {
	return []trust.Manager{{Fingerprint: "SHA256:manager", PublicKey: "ssh-ed25519 AAAA"}}
}

func (f *fakeService) Targets(ctx context.Context) []trust.Target {
	return []trust.Target{{Fingerprint: "target", Hostname: "target"}}
}

func (f *fakeService) RemoveManager(ctx context.Context, fingerprint string) error {
	f.removedManager = fingerprint
	return nil
}

func (f *fakeService) RemoveTarget(ctx context.Context, fingerprint string) error {
	f.removedTarget = fingerprint
	return nil
}

func (f *fakeService) ResetRegistration(ctx context.Context) error {
	return nil
}

func (f *fakeService) BuildISO(ctx context.Context, request ISORequest) (string, error) {
	f.ownerUID, f.ownerGID, _, f.ownerKnown = Owner(ctx)
	return "job", nil
}

func (f *fakeService) ISOSource(ctx context.Context) string {
	return "github:ojuny-project/nix-connect"
}

func (f *fakeService) SetISOSource(ctx context.Context, source string) error {
	f.isoSource = source
	return nil
}

func (f *fakeService) Publish(ctx context.Context, request PublishRequest) (string, error) {
	return "job", nil
}

func (f *fakeService) Push(ctx context.Context, id string, request PushRequest) (string, error) {
	return "job", nil
}

func (f *fakeService) AuthenticateManagement(ctx context.Context, key string, payload, signature []byte) (string, error) {
	f.signatureCalls++
	if f.authorized == nil || !f.authorized[key] || len(signature) == 0 {
		return "", context.Canceled
	}
	f.lastManager = key
	return "SHA256:" + key, nil
}

func localHandler(server *Server) http.Handler {
	inner := server.Handler()
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		inner.ServeHTTP(w, r.WithContext(WithPeer(r.Context(), "local")))
	})
}

func TestStatusEndpointIsPublic(t *testing.T) {
	service := &fakeService{
		status: Status{ID: "id", ShortID: "short", Hostname: "host", InfoPort: 5060, ControlPort: 5061},
	}
	server := NewServer(service, nil)
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodGet, "/v1/status", nil)
	server.Handler().ServeHTTP(recorder, request)
	if recorder.Code != http.StatusOK {
		t.Fatalf("unexpected status %d", recorder.Code)
	}
}

func TestProtectedEndpointRequiresAManagementSignature(t *testing.T) {
	service := &fakeService{}
	server := NewServer(service, nil)
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodGet, "/v1/jobs", nil)
	server.Handler().ServeHTTP(recorder, request)
	if recorder.Code != http.StatusUnauthorized {
		t.Fatalf("unprotected read was accepted: %d", recorder.Code)
	}
}

func TestSignedRequestIsAcceptedOnce(t *testing.T) {
	_, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(private)
	if err != nil {
		t.Fatal(err)
	}
	key := strings.TrimSpace(string(ssh.MarshalAuthorizedKey(signer.PublicKey())))
	service := &fakeService{authorized: map[string]bool{key: true}}
	server := httptest.NewServer(NewServer(service, nil).Handler())
	t.Cleanup(server.Close)
	client := &Client{base: server.URL, http: server.Client(), signers: []ssh.Signer{signer}}
	if _, err := client.Jobs(context.Background()); err != nil {
		t.Fatal(err)
	}
	if service.lastManager != key {
		t.Fatalf("management key was not recorded: %q", service.lastManager)
	}

	timestamp := time.Now().Unix()
	nonce := "0123456789abcdef0123456789abcdef"
	base := signatureBase(http.MethodGet, "/v1/jobs", timestamp, nonce)
	signed, err := signer.Sign(rand.Reader, []byte(base+"\n"+key))
	if err != nil {
		t.Fatal(err)
	}
	encoded, err := json.Marshal([]ManagementSignature{{
		Key:       key,
		Signature: base64.StdEncoding.EncodeToString(ssh.Marshal(signed)),
	}})
	if err != nil {
		t.Fatal(err)
	}
	replay := func() int {
		request := httptest.NewRequest(http.MethodGet, "/v1/jobs", nil)
		request.Header.Set(TimestampHeader, strconv.FormatInt(timestamp, 10))
		request.Header.Set(NonceHeader, nonce)
		request.Header.Set(SignatureHeader, base64.StdEncoding.EncodeToString(encoded))
		recorder := httptest.NewRecorder()
		server.Config.Handler.ServeHTTP(recorder, request)
		return recorder.Code
	}
	if code := replay(); code != http.StatusOK {
		t.Fatalf("signed request was rejected: %d", code)
	}
	if code := replay(); code != http.StatusUnauthorized {
		t.Fatalf("replayed nonce was accepted: %d", code)
	}
}

func TestStaleSignatureIsRejected(t *testing.T) {
	_, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(private)
	if err != nil {
		t.Fatal(err)
	}
	key := strings.TrimSpace(string(ssh.MarshalAuthorizedKey(signer.PublicKey())))
	service := &fakeService{authorized: map[string]bool{key: true}}
	server := httptest.NewServer(NewServer(service, nil).Handler())
	t.Cleanup(server.Close)

	timestamp := time.Now().Add(-time.Hour).Unix()
	nonce := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	base := signatureBase(http.MethodGet, "/v1/jobs", timestamp, nonce)
	signed, err := signer.Sign(rand.Reader, []byte(base+"\n"+key))
	if err != nil {
		t.Fatal(err)
	}
	encoded, err := json.Marshal([]ManagementSignature{{
		Key:       key,
		Signature: base64.StdEncoding.EncodeToString(ssh.Marshal(signed)),
	}})
	if err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodGet, "/v1/jobs", nil)
	request.Header.Set(TimestampHeader, strconv.FormatInt(timestamp, 10))
	request.Header.Set(NonceHeader, nonce)
	request.Header.Set(SignatureHeader, base64.StdEncoding.EncodeToString(encoded))
	recorder := httptest.NewRecorder()
	server.Config.Handler.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusUnauthorized {
		t.Fatalf("stale signature was accepted: %d", recorder.Code)
	}
}

// INVENTORY: api.12.2
func TestConfirmEndpoint(t *testing.T) {
	service := &fakeService{
		jobs: []jobs.Job{{ID: "job", State: jobs.StateAwaitingConfirmation}},
	}
	server := NewServer(service, nil)
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPost, "/v1/jobs/job/confirm", nil)
	localHandler(server).ServeHTTP(recorder, request)
	if recorder.Code != http.StatusOK {
		t.Fatalf("unexpected status %d: %s", recorder.Code, recorder.Body.String())
	}
	if service.confirmer != "local" {
		t.Fatalf("unexpected confirmer %q", service.confirmer)
	}
}

// INVENTORY: api.32.4
func TestUnknownJobReturnsNotFound(t *testing.T) {
	server := NewServer(&fakeService{}, nil)
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodGet, "/v1/jobs/missing", nil)
	localHandler(server).ServeHTTP(recorder, request)
	if recorder.Code != http.StatusNotFound {
		t.Fatalf("unexpected status %d", recorder.Code)
	}
}

// INVENTORY: api.34.1
// INVENTORY: daemon.4.5
func TestLocalTransport(t *testing.T) {
	service := &fakeService{
		status: Status{ID: "id", ShortID: "short", Hostname: "host"},
	}
	server := NewServer(service, nil)
	socket := filepath.Join(t.TempDir(), "control.sock")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		_ = server.ServeLocal(ctx, socket)
	}()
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
	client := NewLocal(socket)
	status, err := client.Status(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if status.Hostname != "host" {
		t.Fatalf("unexpected status %+v", status)
	}
	if _, err := client.BuildISO(context.Background(), ISORequest{Output: "/tmp/deploy-target-iso"}); err != nil {
		t.Fatal(err)
	}
	if !service.ownerKnown {
		t.Fatal("local owner was not recorded")
	}
	if service.ownerUID != os.Getuid() || service.ownerGID != os.Getgid() {
		t.Fatalf("unexpected owner %d:%d", service.ownerUID, service.ownerGID)
	}
	if err := client.Panic(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !service.panicked {
		t.Fatal("panic was not forwarded")
	}
}

func TestDiscoveryScanEndpoint(t *testing.T) {
	service := &scanningService{fakeService: &fakeService{}, found: 3}
	server := NewServer(service, nil)
	request := httptest.NewRequest(http.MethodPost, "/v1/discovery/scan", nil)
	recorder := httptest.NewRecorder()
	localHandler(server).ServeHTTP(recorder, request)
	if recorder.Code != http.StatusOK || !strings.Contains(recorder.Body.String(), `"found":3`) {
		t.Fatalf("unexpected scan response: %d %s", recorder.Code, recorder.Body.String())
	}
}
