package httpapi

import (
	"context"
	"errors"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/ojuny-project/nix-connect/internal/jobs"
	"github.com/ojuny-project/nix-connect/internal/pairing"
	"github.com/ojuny-project/nix-connect/internal/trust"
)

type recordingService struct {
	status         Status
	devices        []Device
	jobs           []jobs.Job
	register       RegisterRequest
	unregister     string
	deploy         DeployRequest
	update         UpdateRequest
	confirmID      string
	confirmer      string
	cancelID       string
	pairStart      PairRequest
	pairConfirm    PairConfirmRequest
	redeploy       RedeployRequest
	selectedKey    string
	removedManager string
	removedTarget  string
	shareReceive   KeyReceiveRequest
	shareClaim     KeyShareClaimRequest
	iso            ISORequest
	isoSource      string
	publish        PublishRequest
	push           PushRequest
	target         TargetInfo
	failRegister   bool
}

func (s *recordingService) Status(context.Context) Status {
	return s.status
}

func (s *recordingService) Devices(context.Context) []Device {
	return s.devices
}

func (s *recordingService) InspectFlake(_ context.Context, request FlakeInspectRequest) (FlakeInfo, error) {
	return FlakeInfo{Repository: request.Repository, Ojuny: true, Hosts: []string{"host"}}, nil
}

func (s *recordingService) Register(_ context.Context, _ string, request RegisterRequest) error {
	s.register = request
	if s.failRegister {
		return errors.New("register failed")
	}
	return nil
}

func (s *recordingService) Unregister(_ context.Context, _ string, password string) error {
	s.unregister = password
	return nil
}

func (s *recordingService) Deploy(_ context.Context, _ string, request DeployRequest) (string, error) {
	s.deploy = request
	return "deploy-job", nil
}

func (s *recordingService) Update(_ context.Context, _ string, request UpdateRequest) (string, error) {
	s.update = request
	return "update-job", nil
}

func (s *recordingService) SSH(context.Context, string) (SSHInfo, error) {
	return SSHInfo{Host: "10.0.0.2", User: "harness", Port: 22, AgentSocket: "/tmp/agent.sock"}, nil
}

func (s *recordingService) Target(context.Context, string) (TargetInfo, error) {
	return s.target, nil
}

func (s *recordingService) Jobs(context.Context) []jobs.Job {
	return s.jobs
}

func (s *recordingService) LocalJobs(context.Context) []jobs.Job {
	return s.jobs
}

func (s *recordingService) Job(_ context.Context, id string) (jobs.Job, error) {
	for _, job := range s.jobs {
		if job.ID == id {
			return job, nil
		}
	}
	return jobs.Job{}, errors.New("unknown job")
}

func (s *recordingService) Confirm(_ context.Context, id, confirmer string) error {
	s.confirmID = id
	s.confirmer = confirmer
	return nil
}

func (s *recordingService) Cancel(_ context.Context, id string) error {
	s.cancelID = id
	return nil
}

func (s *recordingService) PairStart(_ context.Context, request PairRequest) (PairResponse, error) {
	s.pairStart = request
	return PairResponse{ID: "pair", Code: "123456", Expires: time.Unix(100, 0)}, nil
}

func (s *recordingService) PairCheck(_ context.Context, request PairCheckRequest) (PairCheckResponse, error) {
	return PairCheckResponse{Accepted: true}, nil
}

func (s *recordingService) PairConfirm(_ context.Context, request PairConfirmRequest) error {
	s.pairConfirm = request
	return nil
}

func (s *recordingService) PairPending(context.Context) []pairing.Request {
	return []pairing.Request{{ID: "pair", PeerID: "peer", Code: "123456"}}
}

func (s *recordingService) RedeployKeys(_ context.Context, _ string, request RedeployRequest) error {
	s.redeploy = request
	return nil
}

func (s *recordingService) Panic(context.Context) error {
	return nil
}

func (s *recordingService) Keys(context.Context) []KeyInfo {
	return []KeyInfo{{Fingerprint: "SHA256:key", PublicKey: "ssh-ed25519 AAAA", Selected: true}}
}

func (s *recordingService) SelectKey(_ context.Context, fingerprint string) error {
	s.selectedKey = fingerprint
	return nil
}

func (s *recordingService) RotateKey(context.Context) (string, error) {
	return "SHA256:rotated", nil
}

func (s *recordingService) ShareStart(context.Context) (KeyShareStartResponse, error) {
	return KeyShareStartResponse{ID: "share", Secret: "secret", Code: "123456", Expires: time.Unix(200, 0)}, nil
}

func (s *recordingService) ShareClaim(_ context.Context, request KeyShareClaimRequest) (KeyShareClaimResponse, error) {
	s.shareClaim = request
	return KeyShareClaimResponse{Envelope: pairing.Envelope{Version: 1, Ephemeral: "e", Nonce: "n", Ciphertext: "c"}, SourceID: "source"}, nil
}

func (s *recordingService) ShareReceive(_ context.Context, request KeyReceiveRequest) (KeyShareClaimResponse, error) {
	s.shareReceive = request
	return KeyShareClaimResponse{SourceID: "source", PublicKey: "ssh-ed25519 AAAA", Code: "123456"}, nil
}

func (s *recordingService) Managers(context.Context) []trust.Manager {
	return []trust.Manager{{Fingerprint: "SHA256:manager", PublicKey: "ssh-ed25519 AAAA"}}
}

func (s *recordingService) Targets(context.Context) []trust.Target {
	return []trust.Target{{Fingerprint: "target", Hostname: "target"}}
}

func (s *recordingService) RemoveManager(_ context.Context, fingerprint string) error {
	s.removedManager = fingerprint
	return nil
}

func (s *recordingService) RemoveTarget(_ context.Context, fingerprint string) error {
	s.removedTarget = fingerprint
	return nil
}

func (s *recordingService) ResetRegistration(context.Context) error {
	return nil
}

func (s *recordingService) BuildISO(_ context.Context, request ISORequest) (string, error) {
	s.iso = request
	return "iso-job", nil
}

func (s *recordingService) ISOSource(context.Context) string {
	return "github:example/template"
}

func (s *recordingService) SetISOSource(_ context.Context, source string) error {
	s.isoSource = source
	return nil
}

func (s *recordingService) Publish(_ context.Context, request PublishRequest) (string, error) {
	s.publish = request
	return "publish-job", nil
}

func (s *recordingService) Push(_ context.Context, _ string, request PushRequest) (string, error) {
	s.push = request
	return "push-job", nil
}

func (s *recordingService) AuthenticateManagement(context.Context, string, []byte, []byte) (string, error) {
	return "", errors.New("not used")
}

func newClientForTest(t *testing.T, service *recordingService) *Client {
	t.Helper()
	handler := localHandler(NewServer(service, nil))
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	return &Client{base: server.URL, http: server.Client()}
}

func TestClientRequestsAndResponses(t *testing.T) {
	service := &recordingService{
		status:  Status{ID: "id", Hostname: "host"},
		devices: []Device{{ID: "peer", Hostname: "peer"}},
		jobs:    []jobs.Job{{ID: "job", State: jobs.StateSucceeded}},
	}
	client := newClientForTest(t, service)
	ctx := context.Background()

	status, err := client.Status(ctx)
	if err != nil || status.Hostname != "host" {
		t.Fatalf("status: %+v %v", status, err)
	}
	devices, err := client.Devices(ctx)
	if err != nil || len(devices) != 1 || devices[0].ID != "peer" {
		t.Fatalf("devices: %+v %v", devices, err)
	}
	if err := client.Register(ctx, "peer", RegisterRequest{Repository: "repo", Branch: "main", Host: "host", Password: "pw"}); err != nil {
		t.Fatal(err)
	}
	if service.register.Repository != "repo" || service.register.Password != "pw" {
		t.Fatalf("register not forwarded: %+v", service.register)
	}
	if err := client.Unregister(ctx, "peer", "pw"); err != nil {
		t.Fatal(err)
	}
	if service.unregister != "pw" {
		t.Fatalf("unregister not forwarded: %q", service.unregister)
	}
	deploy, err := client.Deploy(ctx, "peer", DeployRequest{Repository: "repo", Host: "host", Hostname: "installed-host"})
	if err != nil || deploy != "deploy-job" {
		t.Fatalf("deploy: %q %v", deploy, err)
	}
	if service.deploy.Host != "host" || service.deploy.Hostname != "installed-host" {
		t.Fatalf("deploy not forwarded: %+v", service.deploy)
	}
	update, err := client.Update(ctx, "peer", UpdateRequest{Mode: "manual", Timeout: 30})
	if err != nil || update != "update-job" {
		t.Fatalf("update: %q %v", update, err)
	}
	if service.update.Mode != "manual" || service.update.Timeout != 30 {
		t.Fatalf("update not forwarded: %+v", service.update)
	}
	ssh, err := client.SSH(ctx, "peer")
	if err != nil || ssh.Host != "10.0.0.2" || ssh.Port != 22 {
		t.Fatalf("ssh: %+v %v", ssh, err)
	}
	service.target = TargetInfo{Firmware: "efi", Disks: []Disk{{Path: "/dev/nvme0n1", Type: "disk"}}}
	target, err := client.Target(ctx, "peer")
	if err != nil || target.Firmware != "efi" || len(target.Disks) != 1 || target.Disks[0].Path != "/dev/nvme0n1" {
		t.Fatalf("target: %+v %v", target, err)
	}
	if err := client.RedeployKeys(ctx, "peer", RedeployRequest{PublicKey: "ssh-ed25519 AAAA"}); err != nil {
		t.Fatal(err)
	}
	if service.redeploy.PublicKey != "ssh-ed25519 AAAA" {
		t.Fatalf("re-deploy not forwarded: %+v", service.redeploy)
	}
	if err := client.Panic(ctx); err != nil {
		t.Fatal(err)
	}
	keys, err := client.Keys(ctx)
	if err != nil || len(keys) != 1 || !keys[0].Selected {
		t.Fatalf("keys: %+v %v", keys, err)
	}
	if err := client.SelectKey(ctx, "SHA256:key"); err != nil {
		t.Fatal(err)
	}
	if service.selectedKey != "SHA256:key" {
		t.Fatalf("select not forwarded: %q", service.selectedKey)
	}
	rotated, err := client.RotateKey(ctx)
	if err != nil || rotated != "SHA256:rotated" {
		t.Fatalf("rotate: %q %v", rotated, err)
	}
	started, err := client.ShareStart(ctx)
	if err != nil || started.Secret != "secret" || started.Code != "123456" {
		t.Fatalf("share start: %+v %v", started, err)
	}
	claim, err := client.ShareClaim(ctx, KeyShareClaimRequest{Secret: "secret", Ephemeral: "ephemeral"})
	if err != nil || claim.Envelope.Version != 1 || claim.SourceID != "source" {
		t.Fatalf("share claim: %+v %v", claim, err)
	}
	if service.shareClaim.Secret != "secret" || service.shareClaim.Ephemeral != "ephemeral" {
		t.Fatalf("share claim not forwarded: %+v", service.shareClaim)
	}
	received, err := client.ReceiveKey(ctx, KeyReceiveRequest{Address: "host", Secret: "secret"})
	if err != nil || received.PublicKey != "ssh-ed25519 AAAA" {
		t.Fatalf("receive: %+v %v", received, err)
	}
	if service.shareReceive.Address != "host" || service.shareReceive.Secret != "secret" {
		t.Fatalf("receive not forwarded: %+v", service.shareReceive)
	}
	managers, err := client.Managers(ctx)
	if err != nil || len(managers) != 1 || managers[0].Fingerprint != "SHA256:manager" {
		t.Fatalf("managers: %+v %v", managers, err)
	}
	targets, err := client.Targets(ctx)
	if err != nil || len(targets) != 1 || targets[0].Fingerprint != "target" {
		t.Fatalf("targets: %+v %v", targets, err)
	}
	if err := client.RemoveManager(ctx, "SHA256:manager"); err != nil {
		t.Fatal(err)
	}
	if err := client.RemoveTarget(ctx, "target"); err != nil {
		t.Fatal(err)
	}
	list, err := client.Jobs(ctx)
	if err != nil || len(list) != 1 || list[0].ID != "job" {
		t.Fatalf("jobs: %+v %v", list, err)
	}
	job, err := client.Job(ctx, "job")
	if err != nil || job.ID != "job" {
		t.Fatalf("job: %+v %v", job, err)
	}
	if err := client.Confirm(ctx, "job"); err != nil {
		t.Fatal(err)
	}
	if service.confirmID != "job" || service.confirmer != "local" {
		t.Fatalf("confirm not forwarded: %+v %+v", service.confirmID, service.confirmer)
	}
	if err := client.Cancel(ctx, "job"); err != nil {
		t.Fatal(err)
	}
	if service.cancelID != "job" {
		t.Fatalf("cancel not forwarded: %+v", service.cancelID)
	}
	pair, err := client.PairStart(ctx, PairRequest{PeerID: "peer", ManagerKey: "ssh-ed25519 AAAA"})
	if err != nil || pair.ID != "pair" || pair.Code != "123456" {
		t.Fatalf("pair start: %+v %v", pair, err)
	}
	if service.pairStart.PeerID != "peer" || service.pairStart.ManagerKey != "ssh-ed25519 AAAA" {
		t.Fatalf("pair start not forwarded: %+v", service.pairStart)
	}
	if err := client.PairConfirm(ctx, PairConfirmRequest{ID: "pair", Code: "123456"}); err != nil {
		t.Fatal(err)
	}
	if service.pairConfirm.ID != "pair" || service.pairConfirm.Code != "123456" {
		t.Fatalf("pair confirm not forwarded: %+v", service.pairConfirm)
	}
	pending, err := client.PairPending(ctx)
	if err != nil || len(pending) != 1 || pending[0].ID != "pair" {
		t.Fatalf("pair pending: %+v %v", pending, err)
	}
	if err := client.ResetRegistration(ctx); err != nil {
		t.Fatal(err)
	}
	iso, err := client.BuildISO(ctx, ISORequest{Output: "/tmp/x.iso"})
	if err != nil || iso != "iso-job" {
		t.Fatalf("iso: %q %v", iso, err)
	}
	if service.iso.Output != "/tmp/x.iso" {
		t.Fatalf("iso not forwarded: %+v", service.iso)
	}
	publish, err := client.Publish(ctx, PublishRequest{RemoteURL: "https://example.invalid/new", Branch: "main"})
	if err != nil || publish != "publish-job" {
		t.Fatalf("publish: %q %v", publish, err)
	}
	if service.publish.RemoteURL != "https://example.invalid/new" {
		t.Fatalf("publish not forwarded: %+v", service.publish)
	}
	push, err := client.Push(ctx, "peer", PushRequest{Password: "pw"})
	if err != nil || push != "push-job" {
		t.Fatalf("push: %q %v", push, err)
	}
	if service.push.Password != "pw" {
		t.Fatalf("push not forwarded: %+v", service.push)
	}
}

func TestClientEscapesFingerprintsInPaths(t *testing.T) {
	service := &recordingService{}
	client := newClientForTest(t, service)
	fingerprint := "SHA256:foQ2AsKT3fDqjhVghNx00Iw8Wvgi8cO/wpsiwcOynqc"
	if err := client.SelectKey(context.Background(), fingerprint); err != nil {
		t.Fatal(err)
	}
	if service.selectedKey != fingerprint {
		t.Fatalf("select key was not forwarded: %q", service.selectedKey)
	}
	if err := client.RemoveManager(context.Background(), fingerprint); err != nil {
		t.Fatal(err)
	}
	if service.removedManager != fingerprint {
		t.Fatalf("remove manager was not forwarded: %q", service.removedManager)
	}
	if err := client.RemoveTarget(context.Background(), fingerprint); err != nil {
		t.Fatal(err)
	}
	if service.removedTarget != fingerprint {
		t.Fatalf("remove target was not forwarded: %q", service.removedTarget)
	}
}

func TestClientErrors(t *testing.T) {
	service := &recordingService{failRegister: true}
	client := newClientForTest(t, service)
	if err := client.Register(context.Background(), "peer", RegisterRequest{}); err == nil || err.Error() != "register failed" {
		t.Fatalf("unexpected register error: %v", err)
	}
	if _, err := client.Job(context.Background(), "missing"); err == nil {
		t.Fatal("unknown job was accepted")
	}
}
