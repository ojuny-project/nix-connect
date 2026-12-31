package service

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/ojuny-project/nix-connect/internal/consent"
	"github.com/ojuny-project/nix-connect/internal/httpapi"
	"github.com/ojuny-project/nix-connect/internal/info"
	"github.com/ojuny-project/nix-connect/internal/jobs"
	"github.com/ojuny-project/nix-connect/internal/pairing"
	"github.com/ojuny-project/nix-connect/internal/registration"
	"github.com/ojuny-project/nix-connect/internal/registry"
	"github.com/ojuny-project/nix-connect/internal/state"
	"github.com/ojuny-project/nix-connect/internal/trust"
)

type allowRunner struct{}

func (allowRunner) Run(context.Context, string, []string, io.Reader) (consent.Result, error) {
	return consent.Result{ExitCode: 0}, nil
}

type denyRunner struct{}

func (denyRunner) Run(context.Context, string, []string, io.Reader) (consent.Result, error) {
	return consent.Result{ExitCode: 1}, nil
}

type errorRunner struct{}

func (errorRunner) Run(_ context.Context, name string, args []string, _ io.Reader) (consent.Result, error) {
	if name == "id" {
		return consent.Result{ExitCode: 0, Output: "harness wheel\n"}, nil
	}
	if name == "pamtester" {
		return consent.Result{}, errors.New("pam broken")
	}
	return consent.Result{ExitCode: 1}, nil
}

func newTestService(t *testing.T) (*Service, *state.Store) {
	t.Helper()
	directory := t.TempDir()
	store, err := state.Open(directory)
	if err != nil {
		t.Fatal(err)
	}
	store.Config.Account = "harness"
	store.Config.SSHUser = "harness"
	store.Config.SSHPort = 2222
	store.Config.InfoPort = 15060
	store.Config.ControlPort = 15061
	store.Config.Kind = "installed"
	store.Config.MagicRollback = state.MagicRollbackConfig{
		Enable:           true,
		Mode:             "automatic",
		AutomaticTimeout: 60,
		ManualTimeout:    600,
	}
	manager, err := jobs.New(filepath.Join(directory, "jobs"))
	if err != nil {
		t.Fatal(err)
	}
	service := &Service{
		Store:       store,
		JobManager:  manager,
		Registry:    registryForTest(),
		Pairing:     pairing.New(store.Identity.Fingerprint()),
		Gate:        &consent.Gate{Runner: allowRunner{}},
		AgentSocket: filepath.Join(directory, "agent.sock"),
		Hostname:    "test-host",
		Model:       "test-model",
		Version:     "0.1.0",
	}
	return service, store
}

func registryForTest() *registry.Registry {
	return registry.New()
}

func localContext() context.Context {
	return httpapi.WithPeer(context.Background(), "local")
}

func ownerContext() context.Context {
	return httpapi.WithOwner(localContext(), os.Getuid(), os.Getgid(), os.Getpid())
}

func peerContext(fingerprint string) context.Context {
	return httpapi.WithPeer(context.Background(), fingerprint)
}

func managerContext(key string) context.Context {
	return httpapi.WithManager(peerContext("peer"), key)
}

func trustTarget(store *state.Store, fingerprint string) {
	store.Trust.AddTarget(trust.Target{Fingerprint: fingerprint})
}

func selectedLine(t *testing.T, store *state.Store) string {
	t.Helper()
	line, err := store.SelectedAuthorizedKey()
	if err != nil {
		t.Fatal(err)
	}
	return line
}

func foreignManager(t *testing.T) (ed25519.PrivateKey, string, string) {
	t.Helper()
	_, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	public, err := ssh.NewPublicKey(private.Public())
	if err != nil {
		t.Fatal(err)
	}
	return private, ssh.FingerprintSHA256(public), strings.TrimSpace(string(ssh.MarshalAuthorizedKey(public)))
}

func waitForJobState(t *testing.T, manager *jobs.Manager, id string, state jobs.State) jobs.Job {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		job, ok := manager.Get(id)
		if ok && job.State == state {
			return job
		}
		time.Sleep(5 * time.Millisecond)
	}
	job, _ := manager.Get(id)
	t.Fatalf("job %s did not reach %s: %+v", id, state, job)
	return jobs.Job{}
}

func canaryFile(t *testing.T, directory string) string {
	t.Helper()
	path := filepath.Join(directory, "canary")
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestScanDiscovery(t *testing.T) {
	service, _ := newTestService(t)
	service.ScanFunc = func(context.Context) int { return 4 }
	if found := service.ScanDiscovery(localContext()); found != 4 {
		t.Fatalf("unexpected scan count %d", found)
	}
	if found := service.ScanDiscovery(peerContext("unpaired")); found != 0 {
		t.Fatalf("remote scan was accepted: %d", found)
	}
}

func TestDevicesShowsManagedOfflinePeers(t *testing.T) {
	service, store := newTestService(t)
	store.Trust.AddTarget(trust.Target{
		Fingerprint: "offline",
		Hostname:    "offline",
		Address:     "10.0.0.9",
	})
	devices := service.Devices(localContext())
	found := false
	for _, device := range devices {
		if device.ID != "offline" {
			continue
		}
		found = true
		if !device.Managed || device.Online {
			t.Fatalf("unexpected offline peer: %+v", device)
		}
	}
	if !found {
		t.Fatal("managed offline peer was not listed")
	}
}

func TestDevicesPrunesStaleDiscoveredPeers(t *testing.T) {
	service, _ := newTestService(t)
	service.DiscoveryTTL = time.Minute
	service.Registry.UpsertAt(info.Payload{ID: "old", Hostname: "old"}, "10.0.0.1", time.Now().Add(-time.Hour))
	service.Registry.UpsertAt(info.Payload{ID: "new", Hostname: "new"}, "10.0.0.2", time.Now())
	devices := service.Devices(localContext())
	foundNew := false
	for _, device := range devices {
		if device.ID == "old" {
			t.Fatal("stale peer was returned")
		}
		if device.ID == "new" {
			foundNew = true
		}
	}
	if !foundNew {
		t.Fatal("fresh peer was pruned")
	}
}

func TestDevicesDoesNotAutoManageDiscoveredPeers(t *testing.T) {
	service, store := newTestService(t)
	service.Registry.Upsert(info.Payload{
		ID:        "discovered",
		Hostname:  "target",
		PublicKey: store.Identity.Public,
	}, "10.0.0.2")
	devices := service.Devices(managerContext("SHA256:key"))
	managed := map[string]bool{}
	for _, device := range devices {
		managed[device.ID] = device.Managed
	}
	if managed["discovered"] {
		t.Fatal("a discovered peer was managed without an explicit pairing")
	}
	if store.Trust.HasTarget("discovered") {
		t.Fatal("a discovered peer was recorded as a target")
	}
}

// INVENTORY: service.36.2
// INVENTORY: api.1.3
// INVENTORY: service.1.1
// INVENTORY: service.1.2
// INVENTORY: service.1.3
// INVENTORY: service.1.4
// INVENTORY: service.2.1
// INVENTORY: service.2.2
// INVENTORY: service.2.3
// INVENTORY: service.2.4
// INVENTORY: service.2.5
func TestStatusAndRegistrationRedaction(t *testing.T) {
	service, store := newTestService(t)
	store.Registration.Apply("https://example.invalid/flake", "main", "host", true, "", "rev")
	service.Registry.Upsert(info.Payload{ID: "peer", Hostname: "peer"}, "10.0.0.2")

	status := service.Status(localContext())
	if status.ID != store.Identity.Fingerprint() {
		t.Fatalf("unexpected id %q", status.ID)
	}
	if status.ShortID != store.Identity.ShortID() {
		t.Fatalf("unexpected short id %q", status.ShortID)
	}
	if status.Hostname != "test-host" {
		t.Fatalf("unexpected hostname %q", status.Hostname)
	}
	if status.InfoPort != 15060 || status.ControlPort != 15061 {
		t.Fatalf("unexpected ports %+v", status)
	}
	if status.Account != "harness" {
		t.Fatalf("unexpected account %q", status.Account)
	}
	if status.Peers != 1 {
		t.Fatalf("unexpected peer count %d", status.Peers)
	}
	if status.Registration.Repository != "https://example.invalid/flake" {
		t.Fatalf("registration missing: %+v", status.Registration)
	}
	if status.SelectedKey == "" || status.Targets != 0 || status.Managers != 0 {
		t.Fatalf("unexpected key summary: %+v", status)
	}
	if !status.MagicRollback.Enable || status.MagicRollback.Mode != "automatic" {
		t.Fatalf("unexpected magic rollback: %+v", status.MagicRollback)
	}

	unmanaged := service.Status(peerContext("unpaired"))
	if unmanaged.Registration.Registered() {
		t.Fatal("unmanaged caller received the registration")
	}
	empty := service.Status(context.Background())
	if empty.Registration.Registered() {
		t.Fatal("empty caller received the registration")
	}

	managed := service.Status(managerContext("SHA256:key"))
	if managed.Registration.Repository != "https://example.invalid/flake" {
		t.Fatal("manager caller did not receive the registration")
	}

	service.Hostname = ""
	if service.Status(localContext()).Hostname == "" {
		t.Fatal("hostname fallback was empty")
	}
}

func TestStatusResolvesAutomaticRegistrationBranch(t *testing.T) {
	service, store := newTestService(t)
	service.EngineRunner = &engineFakeRunner{currentBranch: "device-b"}
	store.Registration = registration.Record{Repository: "path:/repo", Host: "host", BranchAuto: true}

	status := service.Status(localContext())
	if status.Registration.Branch != "device-b" {
		t.Fatalf("unexpected automatic branch %q", status.Registration.Branch)
	}
	if !status.Registration.BranchAuto || !status.Registration.Registered() {
		t.Fatalf("automatic registration flags changed: %+v", status.Registration)
	}

	store.Registration.Apply("path:/repo", "explicit", "host", true, "", "")
	service.EngineRunner = &engineFakeRunner{currentBranch: "device-b"}
	status = service.Status(localContext())
	if status.Registration.Branch != "explicit" {
		t.Fatalf("explicit branch was replaced: %q", status.Registration.Branch)
	}
}

func TestStatusAutomaticRegistrationBranchFallsBackToMain(t *testing.T) {
	service, store := newTestService(t)
	service.EngineRunner = &engineFakeRunner{}
	store.Registration = registration.Record{Repository: "path:/repo", Host: "host", BranchAuto: true}

	status := service.Status(localContext())
	if status.Registration.Branch != "main" {
		t.Fatalf("unexpected fallback branch %q", status.Registration.Branch)
	}
}

// INVENTORY: service.3.4
// INVENTORY: service.4.2
// INVENTORY: service.4.3
// INVENTORY: service.5.3
// INVENTORY: service.3.1
// INVENTORY: service.3.2
// INVENTORY: service.3.3
// INVENTORY: service.4.1
// INVENTORY: service.4.4
// INVENTORY: service.5.1
// INVENTORY: service.5.2
// INVENTORY: service.36.3
func TestDevices(t *testing.T) {
	service, store := newTestService(t)
	store.Registration.Apply("https://example.invalid/flake", "main", "host", true, "", "")
	service.Registry.Upsert(info.Payload{
		ID:         "peer-fingerprint",
		Hostname:   "peer",
		Kind:       "live",
		Job:        "installing",
		SSHPort:    2200,
		Registered: true,
	}, "10.0.0.2")
	trustTarget(store, "peer-fingerprint")

	devices := service.Devices(localContext())
	if len(devices) != 2 {
		t.Fatalf("unexpected device count %d", len(devices))
	}
	self := devices[0]
	if !self.Self || !self.Managed || !self.Online || self.Address != "127.0.0.1" || self.Kind != "installed" || self.SSHPort != 2222 || !self.Registered {
		t.Fatalf("unexpected self device: %+v", self)
	}
	peer := devices[1]
	if peer.ID != "peer-fingerprint" || peer.ShortID != "peer-fin" {
		t.Fatalf("unexpected peer id: %+v", peer)
	}
	if peer.Address != "10.0.0.2" || peer.Kind != "live" || peer.Job != "installing" || peer.SSHPort != 2200 || !peer.Managed || !peer.Online {
		t.Fatalf("unexpected peer: %+v", peer)
	}

	unmanaged := service.Devices(peerContext("unpaired"))
	if len(unmanaged) != 2 {
		t.Fatalf("device list was hidden from an unmanaged caller: %d", len(unmanaged))
	}
	empty := service.Devices(context.Background())
	if len(empty) != 2 {
		t.Fatalf("device list was hidden from an empty caller: %d", len(empty))
	}
}

func TestDevicesWebGUIFields(t *testing.T) {
	service, store := newTestService(t)
	store.Config.WebGUI = true
	store.Config.WebGUIPort = 9123
	store.Config.ServerWeb = true
	store.Config.ServerWebPort = 8790
	service.Registry.Upsert(info.Payload{
		ID:            "peer-web",
		Hostname:      "target",
		WebGUI:        true,
		WebGUIPort:    8787,
		ServerWeb:     true,
		ServerWebPort: 8790,
		Capabilities:  []string{"server"},
	}, "10.0.0.9")

	devices := service.Devices(localContext())
	if len(devices) != 2 {
		t.Fatalf("unexpected device count %d", len(devices))
	}
	if !devices[0].Self || !devices[0].WebGUI || devices[0].WebGUIPort != 9123 || !devices[0].ServerWeb || devices[0].ServerWebPort != 8790 {
		t.Fatalf("unexpected self web GUI fields: %+v", devices[0])
	}
	if devices[1].ID != "peer-web" || !devices[1].WebGUI || devices[1].WebGUIPort != 8787 || !devices[1].Server || !devices[1].ServerWeb || devices[1].ServerWebPort != 8790 {
		t.Fatalf("unexpected peer web GUI fields: %+v", devices[1])
	}
}

// INVENTORY: service.40.1
// INVENTORY: service.40.2
// INVENTORY: service.40.3
// INVENTORY: service.40.4
// INVENTORY: service.6.1
// INVENTORY: service.6.2
// INVENTORY: service.7.1
// INVENTORY: service.7.3
// INVENTORY: service.8.2
// INVENTORY: service.39.3
// INVENTORY: service.6.3
// INVENTORY: service.6.4
// INVENTORY: service.6.5
// INVENTORY: service.7.2
// INVENTORY: api.3.5
// INVENTORY: service.8.1
// INVENTORY: service.8.3
// INVENTORY: service.8.4
// INVENTORY: service.39.1
// INVENTORY: service.39.2
// INVENTORY: service.39.4
func TestRegister(t *testing.T) {
	service, store := newTestService(t)
	request := httpapi.RegisterRequest{
		Repository: "https://example.invalid/flake",
		Branch:     "main",
		Host:       "host",
	}
	if err := service.Register(localContext(), store.Identity.Fingerprint(), request); err != nil {
		t.Fatal(err)
	}
	record := store.Registration
	if record.Repository != request.Repository || record.Branch != "main" || record.Host != "host" {
		t.Fatalf("unexpected record: %+v", record)
	}
	if record.Account != "harness" || record.SSHUser != "harness" || record.SSHPort != 2222 {
		t.Fatalf("defaults were not applied: %+v", record)
	}
	if record.InstallMode != registration.ModePushed || !record.UpdatesAllowed {
		t.Fatalf("register did not enable updates: %+v", record)
	}
	if record.UpdatedAt.IsZero() || record.LastRevision != "" {
		t.Fatalf("unexpected timestamps: %+v", record)
	}
	if record.Reason != "" {
		t.Fatalf("unexpected reason %q", record.Reason)
	}
	if _, err := os.Stat(filepath.Join(store.Dir, state.RegistrationFile)); err != nil {
		t.Fatal(err)
	}

	if err := service.Register(localContext(), "unknown", request); err == nil || err.Error() != `service: unknown device "unknown"` {
		t.Fatalf("unknown registration target was accepted: %v", err)
	}

	unmanaged := service.Register(peerContext("unpaired"), store.Identity.Fingerprint(), request)
	if unmanaged == nil || unmanaged.Error() != "service: a management key is required" {
		t.Fatalf("unexpected unmanaged error: %v", unmanaged)
	}

	service.Gate = &consent.Gate{Runner: denyRunner{}}
	if err := service.Register(localContext(), store.Identity.Fingerprint(), request); err == nil || err.Error() != "service: consent denied" {
		t.Fatalf("unexpected consent error: %v", err)
	}

	service.Gate = &consent.Gate{Runner: allowRunner{}}
	for _, missing := range []httpapi.RegisterRequest{
		{Branch: "main", Host: "host"},
		{Repository: "repo", Host: "host"},
		{Repository: "repo", Branch: "main"},
	} {
		if err := service.Register(localContext(), store.Identity.Fingerprint(), missing); err == nil || err.Error() != "service: repository, branch and host are required" {
			t.Fatalf("unexpected validation error: %v", err)
		}
	}

	if err := service.Register(localContext(), store.Identity.Fingerprint(), httpapi.RegisterRequest{
		Repository: "https://example.invalid/other",
		Branch:     "dev",
		Host:       "other",
		Account:    "alice",
		SSHUser:    "alice",
		SSHPort:    2200,
	}); err != nil {
		t.Fatal(err)
	}
	if store.Registration.Repository != "https://example.invalid/other" || store.Registration.Account != "alice" {
		t.Fatalf("second registration did not replace: %+v", store.Registration)
	}
}

// INVENTORY: service.9.3
// INVENTORY: service.9.5
// INVENTORY: service.9.1
// INVENTORY: service.9.2
// INVENTORY: service.9.4
func TestUnregister(t *testing.T) {
	service, store := newTestService(t)
	if err := service.Register(localContext(), store.Identity.Fingerprint(), httpapi.RegisterRequest{
		Repository: "https://example.invalid/flake",
		Branch:     "main",
		Host:       "host",
	}); err != nil {
		t.Fatal(err)
	}
	if err := service.Unregister(localContext(), store.Identity.Fingerprint(), ""); err != nil {
		t.Fatal(err)
	}
	if store.Registration.Registered() {
		t.Fatalf("registration was not cleared: %+v", store.Registration)
	}
	if err := service.Unregister(localContext(), store.Identity.Fingerprint(), ""); err != nil {
		t.Fatalf("second unregister failed: %v", err)
	}

	service.Gate = &consent.Gate{Runner: denyRunner{}}
	if err := service.Unregister(localContext(), store.Identity.Fingerprint(), ""); err == nil || err.Error() != "service: consent denied" {
		t.Fatalf("unexpected consent error: %v", err)
	}

	service.Gate = &consent.Gate{Runner: allowRunner{}}
	if err := service.Unregister(peerContext("unpaired"), store.Identity.Fingerprint(), ""); err == nil || err.Error() != "service: a management key is required" {
		t.Fatalf("unexpected manager error: %v", err)
	}
}

// INVENTORY: service.11.3
// INVENTORY: service.11.4
// INVENTORY: api.5.2
// INVENTORY: service.10.1
// INVENTORY: service.10.2
// INVENTORY: service.10.3
// INVENTORY: service.10.4
// INVENTORY: service.10.5
// INVENTORY: service.11.1
// INVENTORY: service.11.2
func TestDeployJob(t *testing.T) {
	service, _ := newTestService(t)
	target := service.Store.Identity.Fingerprint()
	jobID, err := service.Deploy(localContext(), target, httpapi.DeployRequest{})
	if err != nil {
		t.Fatal(err)
	}
	job := waitForJobState(t, service.JobManager, jobID, jobs.StateFailed)
	if job.Kind != jobs.KindDeploy || job.Owner != target || job.Target != target {
		t.Fatalf("unexpected job: %+v", job)
	}
	if job.Error != "service: deployment engine is not configured" {
		t.Fatalf("unexpected error %q", job.Error)
	}

	service.Gate = &consent.Gate{Runner: denyRunner{}}
	if _, err := service.Deploy(localContext(), target, httpapi.DeployRequest{}); err == nil {
		t.Fatal("consent failure was accepted")
	}
	if len(service.JobManager.List()) != 1 {
		t.Fatal("consent failure created a job")
	}

	service.Gate = &consent.Gate{Runner: allowRunner{}}
	if _, err := service.Deploy(peerContext("unpaired"), target, httpapi.DeployRequest{}); err == nil || err.Error() != "service: a management key is required" {
		t.Fatalf("unexpected manager error: %v", err)
	}
}

// INVENTORY: service.12.1
// INVENTORY: service.12.2
// INVENTORY: service.13.1
// INVENTORY: service.13.3
// INVENTORY: service.35.1
// INVENTORY: service.35.4
// INVENTORY: service.35.5
// INVENTORY: module.27.3
// INVENTORY: module.28.3
// INVENTORY: service.12.3
// INVENTORY: service.12.4
// INVENTORY: service.13.2
// INVENTORY: service.13.4
// INVENTORY: service.35.2
// INVENTORY: service.35.3
func TestUpdateJobAndCallback(t *testing.T) {
	service, _ := newTestService(t)
	target := service.Store.Identity.Fingerprint()
	requests := make(chan httpapi.UpdateRequest, 1)
	service.UpdateFunc = func(ctx context.Context, jobID, targetID string, request httpapi.UpdateRequest) error {
		requests <- request
		return nil
	}
	magic := true
	jobID, err := service.Update(localContext(), target, httpapi.UpdateRequest{
		Mode:          "manual",
		MagicRollback: &magic,
		Timeout:       123,
	})
	if err != nil {
		t.Fatal(err)
	}
	select {
	case request := <-requests:
		if request.Mode != "manual" || request.MagicRollback == nil || !*request.MagicRollback || request.Timeout != 123 {
			t.Fatalf("unexpected update request: %+v", request)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("update callback was not called")
	}
	job := waitForJobState(t, service.JobManager, jobID, jobs.StateSucceeded)
	if job.Kind != jobs.KindUpdate || job.Target != target {
		t.Fatalf("unexpected job: %+v", job)
	}

	service.UpdateFunc = func(context.Context, string, string, httpapi.UpdateRequest) error {
		return errors.New("update failed")
	}
	failedID, err := service.Update(localContext(), target, httpapi.UpdateRequest{})
	if err != nil {
		t.Fatal(err)
	}
	failed := waitForJobState(t, service.JobManager, failedID, jobs.StateFailed)
	if failed.Error != "update failed" {
		t.Fatalf("unexpected error %q", failed.Error)
	}

	if len(service.JobManager.List()) != 2 {
		t.Fatalf("unexpected job count %d", len(service.JobManager.List()))
	}
}

// INVENTORY: service.14.3
// INVENTORY: service.16.2
// INVENTORY: service.16.3
// INVENTORY: service.14.1
// INVENTORY: service.14.2
// INVENTORY: service.14.4
// INVENTORY: service.15.1
// INVENTORY: service.15.2
// INVENTORY: service.15.3
// INVENTORY: service.15.4
// INVENTORY: service.16.1
func TestSSH(t *testing.T) {
	service, store := newTestService(t)
	local, err := service.SSH(localContext(), store.Identity.Fingerprint())
	if err != nil {
		t.Fatal(err)
	}
	if local.Host != "127.0.0.1" || local.User != "harness" || local.Port != 2222 || local.AgentSocket == "" {
		t.Fatalf("unexpected local SSH info: %+v", local)
	}

	service.Registry.Upsert(info.Payload{ID: "peer", Hostname: "peer", SSHPort: 2200}, "10.0.0.2")
	if _, err := service.SSH(localContext(), "peer"); err == nil || err.Error() != `service: device "peer" is not managed` {
		t.Fatalf("unmanaged SSH was accepted: %v", err)
	}
	service.Registry.Upsert(info.Payload{ID: "live", Hostname: "deploy-target", Kind: "live", SSHPort: 22, Account: "nixos"}, "10.0.0.4")
	live, err := service.SSH(localContext(), "live")
	if err != nil {
		t.Fatal(err)
	}
	if live.Host != "10.0.0.4" || live.Port != 22 || live.User != "nixos" {
		t.Fatalf("unexpected unmanaged live SSH info: %+v", live)
	}
	trustTarget(store, "peer")
	peer, err := service.SSH(localContext(), "peer")
	if err != nil {
		t.Fatal(err)
	}
	if peer.Host != "10.0.0.2" || peer.Port != 2200 || peer.User != "harness" {
		t.Fatalf("unexpected peer SSH info: %+v", peer)
	}

	service.Registry.Upsert(info.Payload{ID: "default-port", Hostname: "peer"}, "10.0.0.3")
	trustTarget(store, "default-port")
	defaultPort, err := service.SSH(localContext(), "default-port")
	if err != nil {
		t.Fatal(err)
	}
	if defaultPort.Port != 2222 {
		t.Fatalf("unexpected fallback port %d", defaultPort.Port)
	}

	if _, err := service.SSH(localContext(), "missing"); err == nil || err.Error() != `service: device "missing" is not managed` {
		t.Fatalf("unexpected unknown error: %v", err)
	}
	if _, err := service.SSH(peerContext("unpaired"), "peer"); err == nil || err.Error() != "service: a management key is required" {
		t.Fatalf("unexpected manager error: %v", err)
	}
}

// INVENTORY: service.17.3
// INVENTORY: service.18.2
// INVENTORY: api.9.3
// INVENTORY: service.17.1
// INVENTORY: service.17.2
// INVENTORY: service.17.4
// INVENTORY: service.18.1
// INVENTORY: service.18.3
// INVENTORY: service.36.1
func TestJobsAndManagerAccess(t *testing.T) {
	service, _ := newTestService(t)
	job, err := service.JobManager.Create(jobs.KindUpdate, "owner", "target")
	if err != nil {
		t.Fatal(err)
	}
	if len(service.Jobs(peerContext("unpaired"))) != 0 {
		t.Fatal("unmanaged caller received jobs")
	}
	if len(service.Jobs(context.Background())) != 0 {
		t.Fatal("empty caller received jobs")
	}
	if len(service.Jobs(localContext())) != 1 {
		t.Fatal("local caller did not receive jobs")
	}
	got, err := service.Job(localContext(), job.ID)
	if err != nil || got.ID != job.ID {
		t.Fatalf("unexpected job: %+v %v", got, err)
	}
	if _, err := service.Job(localContext(), "missing"); err == nil || err.Error() != `service: unknown job "missing"` {
		t.Fatalf("unexpected unknown error: %v", err)
	}
	if _, err := service.Job(peerContext("unpaired"), job.ID); err == nil || err.Error() != "service: a management key is required" {
		t.Fatalf("unexpected manager error: %v", err)
	}
}

// INVENTORY: deploy.12.5
// INVENTORY: service.20.2
// INVENTORY: service.20.3
// INVENTORY: service.22.1
// INVENTORY: service.23.3
// INVENTORY: service.23.4
// INVENTORY: service.19.1
// INVENTORY: service.19.4
// INVENTORY: service.20.1
// INVENTORY: service.21.1
// INVENTORY: service.21.2
// INVENTORY: service.21.3
// INVENTORY: service.22.2
// INVENTORY: service.22.3
// INVENTORY: service.22.4
// INVENTORY: service.23.1
// INVENTORY: service.23.2
func TestConfirm(t *testing.T) {
	service, _ := newTestService(t)
	job, _ := service.JobManager.Create(jobs.KindUpdate, "owner", "target")
	if err := service.Confirm(localContext(), job.ID, ""); err == nil || err.Error() != "service: confirmation requires a management key" {
		t.Fatalf("unexpected empty confirmer error: %v", err)
	}
	if err := service.Confirm(peerContext("unpaired"), job.ID, "admin"); err == nil || err.Error() != "service: a management key is required" {
		t.Fatalf("unexpected manager error: %v", err)
	}
	if err := service.Confirm(localContext(), job.ID, "admin"); err == nil || err.Error() != "service: job is not awaiting confirmation" {
		t.Fatalf("unexpected state error: %v", err)
	}

	pastCanary := canaryFile(t, t.TempDir())
	if _, err := service.JobManager.SetCanary(job.ID, pastCanary, time.Now().Add(-time.Second)); err != nil {
		t.Fatal(err)
	}
	if err := service.Confirm(localContext(), job.ID, "admin"); err == nil || err.Error() != "service: confirmation deadline has passed" {
		t.Fatalf("unexpected deadline error: %v", err)
	}
	if _, err := os.Stat(pastCanary); err != nil {
		t.Fatal("deadline failure removed the canary")
	}

	futureCanary := canaryFile(t, t.TempDir())
	if _, err := service.JobManager.SetCanary(job.ID, futureCanary, time.Now().Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if err := service.Confirm(localContext(), job.ID, "admin"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(futureCanary); !os.IsNotExist(err) {
		t.Fatal("canary was not removed")
	}
	confirmed, _ := service.JobManager.Get(job.ID)
	if confirmed.State != jobs.StateSucceeded || confirmed.Confirmer != "admin" {
		t.Fatalf("unexpected confirmed job: %+v", confirmed)
	}

	missingJob, _ := service.JobManager.Create(jobs.KindUpdate, "owner", "target")
	if _, err := service.JobManager.SetCanary(missingJob.ID, filepath.Join(t.TempDir(), "missing"), time.Now().Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if err := service.Confirm(localContext(), missingJob.ID, "admin"); err != nil {
		t.Fatalf("missing canary was not tolerated: %v", err)
	}

	blockedJob, _ := service.JobManager.Create(jobs.KindUpdate, "owner", "target")
	blockedPath := filepath.Join(t.TempDir(), "blocked")
	if err := os.MkdirAll(blockedPath, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(blockedPath, "child"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := service.JobManager.SetCanary(blockedJob.ID, blockedPath, time.Now().Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if err := service.Confirm(localContext(), blockedJob.ID, "admin"); err == nil {
		t.Fatal("unremovable canary was confirmed")
	}
	blocked, _ := service.JobManager.Get(blockedJob.ID)
	if blocked.State != jobs.StateAwaitingConfirmation {
		t.Fatalf("blocked job changed state: %+v", blocked)
	}

	callbackJob, _ := service.JobManager.Create(jobs.KindUpdate, "owner", "target")
	callbackCanary := canaryFile(t, t.TempDir())
	if _, err := service.JobManager.SetCanary(callbackJob.ID, callbackCanary, time.Time{}); err != nil {
		t.Fatal(err)
	}
	called := make(chan jobs.Job, 1)
	service.ConfirmFunc = func(ctx context.Context, job jobs.Job) error {
		called <- job
		return nil
	}
	if err := service.Confirm(localContext(), callbackJob.ID, "admin"); err != nil {
		t.Fatal(err)
	}
	select {
	case <-called:
	case <-time.After(time.Second):
		t.Fatal("confirm callback was not called")
	}
	callback, _ := service.JobManager.Get(callbackJob.ID)
	if callback.State != jobs.StateConfirming || callback.Confirmer != "admin" {
		t.Fatalf("unexpected callback job: %+v", callback)
	}
}

// INVENTORY: service.24.5
// INVENTORY: api.11.3
// INVENTORY: api.11.4
// INVENTORY: service.24.1
// INVENTORY: service.24.2
// INVENTORY: service.24.3
// INVENTORY: service.24.4
func TestCancel(t *testing.T) {
	service, _ := newTestService(t)
	job, _ := service.JobManager.Create(jobs.KindUpdate, "owner", "target")
	if err := service.Cancel(localContext(), job.ID); err != nil {
		t.Fatal(err)
	}
	cancelled, _ := service.JobManager.Get(job.ID)
	if cancelled.State != jobs.StateCancelled {
		t.Fatalf("unexpected state %q", cancelled.State)
	}

	succeeded, _ := service.JobManager.Create(jobs.KindUpdate, "owner", "target")
	if _, err := service.JobManager.SetState(succeeded.ID, jobs.StateSucceeded); err != nil {
		t.Fatal(err)
	}
	if err := service.Cancel(localContext(), succeeded.ID); err != nil {
		t.Fatal(err)
	}
	stillSucceeded, _ := service.JobManager.Get(succeeded.ID)
	if stillSucceeded.State != jobs.StateSucceeded {
		t.Fatalf("succeeded job changed state: %q", stillSucceeded.State)
	}

	if err := service.Cancel(localContext(), "missing"); err == nil || err.Error() != `jobs: unknown job "missing"` {
		t.Fatalf("unexpected unknown error: %v", err)
	}
	if err := service.Cancel(peerContext("unpaired"), job.ID); err == nil || err.Error() != "service: a management key is required" {
		t.Fatalf("unexpected manager error: %v", err)
	}
}

// INVENTORY: service.25.3
// INVENTORY: service.27.2
// INVENTORY: service.27.5
// INVENTORY: service.28.3
// INVENTORY: api.13.4
// INVENTORY: api.14.3
// INVENTORY: api.14.4
// INVENTORY: service.25.1
// INVENTORY: service.25.2
// INVENTORY: service.25.4
// INVENTORY: service.25.5
// INVENTORY: service.26.1
// INVENTORY: service.26.2
// INVENTORY: service.26.3
// INVENTORY: service.27.1
// INVENTORY: service.27.3
// INVENTORY: service.27.4
// INVENTORY: service.28.1
// INVENTORY: service.28.2
func TestPairingRecordsAManagerKeyOnTheTarget(t *testing.T) {
	service, store := newTestService(t)
	_, _, line := foreignManager(t)
	if _, err := service.PairStart(localContext(), httpapi.PairRequest{}); err == nil || err.Error() != "service: peer id is required" {
		t.Fatalf("unexpected empty peer error: %v", err)
	}
	if _, err := service.PairStart(peerContext("other"), httpapi.PairRequest{PeerID: "peer"}); err == nil || err.Error() != "service: pairing identity does not match the request" {
		t.Fatalf("unexpected mismatch error: %v", err)
	}
	if len(service.Pairing.Pending()) != 0 {
		t.Fatal("refused caller created a pending request")
	}
	if _, err := service.PairStart(peerContext("peer"), httpapi.PairRequest{PeerID: "peer"}); err == nil || err.Error() != "service: a management public key is required" {
		t.Fatalf("unexpected missing key error: %v", err)
	}
	if _, err := service.PairStart(peerContext("peer"), httpapi.PairRequest{PeerID: "peer", ManagerKey: selectedLine(t, store)}); err == nil || err.Error() != "service: a device cannot be managed by its own key" {
		t.Fatalf("own key was accepted: %v", err)
	}
	if _, err := service.PairStart(localContext(), httpapi.PairRequest{PeerID: "peer"}); err == nil || err.Error() != `service: unknown device "peer"` {
		t.Fatalf("local start did not forward to the peer: %v", err)
	}
	if _, err := service.PairStart(localContext(), httpapi.PairRequest{PeerID: store.Identity.Fingerprint()}); err == nil || err.Error() != "service: a device cannot pair with itself" {
		t.Fatalf("self pairing was accepted: %v", err)
	}

	response, err := service.PairStart(peerContext("peer"), httpapi.PairRequest{
		PeerID:     "peer",
		PeerKey:    "key",
		ManagerKey: line,
		Hostname:   "manager",
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(response.Code) != 6 || response.ID == "" || response.Expires.IsZero() {
		t.Fatalf("unexpected pairing response: %+v", response)
	}
	if pending := service.PairPending(localContext()); len(pending) != 1 || pending[0].ID != response.ID || pending[0].ManagerKey != line {
		t.Fatalf("pending pairing was not listed: %+v", pending)
	}
	if pending := service.PairPending(peerContext("peer")); pending != nil {
		t.Fatalf("remote caller listed pending pairings: %+v", pending)
	}
	if err := service.PairConfirm(peerContext("other"), httpapi.PairConfirmRequest{ID: response.ID, Code: response.Code}); err == nil || err.Error() != "service: this action is local only" {
		t.Fatalf("unexpected confirm mismatch: %v", err)
	}
	if store.Trust.HasManager(managedFingerprint(line)) {
		t.Fatal("refused confirm wrote a manager record")
	}

	second, err := service.PairStart(peerContext("peer"), httpapi.PairRequest{PeerID: "peer", PeerKey: "key", ManagerKey: line, Hostname: "manager"})
	if err != nil {
		t.Fatal(err)
	}
	if err := service.PairConfirm(localContext(), httpapi.PairConfirmRequest{ID: second.ID, Code: second.Code}); err != nil {
		t.Fatal(err)
	}
	manager, ok := store.Trust.Manager(managedFingerprint(line))
	if !ok || manager.PublicKey != line || manager.AddedAt.IsZero() {
		t.Fatalf("unexpected manager record: %+v", manager)
	}
	if store.Trust.HasTarget("peer") {
		t.Fatal("the target recorded the manager as a managed device")
	}
	data, err := os.ReadFile(store.AuthorizedKeysFile())
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), line) {
		t.Fatal("the manager key was not authorized")
	}
	accepted, err := service.PairStart(peerContext("peer"), httpapi.PairRequest{
		PeerID:     "peer",
		PeerKey:    "key",
		ManagerKey: line,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !accepted.Accepted || accepted.ID != "" {
		t.Fatalf("an accepted manager key did not produce a one-click pairing: %+v", accepted)
	}
	if pending := service.PairPending(localContext()); len(pending) != 1 {
		t.Fatalf("one-click pairing created a pending request: %+v", pending)
	}
	if err := service.PairConfirm(localContext(), httpapi.PairConfirmRequest{ID: second.ID, Code: second.Code}); err == nil {
		t.Fatal("second confirm was accepted")
	}
}

func managedFingerprint(line string) string {
	public, _, _, _, err := ssh.ParseAuthorizedKey([]byte(line))
	if err != nil {
		return ""
	}
	return ssh.FingerprintSHA256(public)
}

func TestRemotePairTracking(t *testing.T) {
	service, _ := newTestService(t)
	service.rememberRemotePair("id", "peer", "123456", time.Now().Add(time.Minute))
	pair, ok := service.remotePair("id")
	if !ok || pair.TargetID != "peer" || pair.Code != "123456" {
		t.Fatalf("unexpected remote pair: %+v %t", pair, ok)
	}
	service.forgetRemotePair("id")
	if _, ok := service.remotePair("id"); ok {
		t.Fatal("remote pair was not forgotten")
	}
	service.rememberRemotePair("expired", "peer", "000000", time.Now().Add(-time.Second))
	if _, ok := service.remotePair("expired"); ok {
		t.Fatal("expired remote pair was returned")
	}
}

func TestRotateKeyKeepsPreviousKeys(t *testing.T) {
	service, store := newTestService(t)
	previous := store.SelectedFingerprint()
	if _, err := service.RotateKey(peerContext("unpaired")); err == nil || err.Error() != "service: this action is local only" {
		t.Fatalf("unexpected remote rotate error: %v", err)
	}
	var synced []ed25519.PrivateKey
	service.SyncAgent = func(keys []ed25519.PrivateKey) error {
		synced = keys
		return nil
	}
	rotated, err := service.RotateKey(localContext())
	if err != nil {
		t.Fatal(err)
	}
	if rotated == previous || rotated == "" || len(synced) != 2 {
		t.Fatalf("key was not rotated with both keys served: %q %q %d", previous, rotated, len(synced))
	}
	if store.SelectedFingerprint() != rotated {
		t.Fatal("rotated key was not selected")
	}
	if !store.HasManagementKey(previous) {
		t.Fatal("rotation destroyed the previous key")
	}
}

func TestSelectKey(t *testing.T) {
	service, store := newTestService(t)
	first, err := store.GenerateManagementKey(false)
	if err != nil {
		t.Fatal(err)
	}
	if err := service.SelectKey(peerContext("unpaired"), first); err == nil || err.Error() != "service: this action is local only" {
		t.Fatalf("unexpected remote select error: %v", err)
	}
	var synced int
	service.SyncAgent = func(keys []ed25519.PrivateKey) error {
		synced = len(keys)
		return nil
	}
	if err := service.SelectKey(localContext(), first); err != nil {
		t.Fatal(err)
	}
	if store.SelectedFingerprint() != first || synced != 2 {
		t.Fatalf("selection was not applied: %q %d", store.SelectedFingerprint(), synced)
	}
	if keys := service.Keys(localContext()); len(keys) != 2 {
		t.Fatalf("unexpected keys: %+v", keys)
	}
	if keys := service.Keys(peerContext("unpaired")); keys != nil {
		t.Fatal("remote caller listed keys")
	}
}

func TestRedeployKeysOnSelfInstallsTheSelectedKey(t *testing.T) {
	service, store := newTestService(t)
	_, _, other := foreignManager(t)
	store.Trust.SetManagers([]trust.Manager{
		{Fingerprint: managedFingerprint(other), PublicKey: other, Source: "pair"},
	})
	if err := store.RewriteAuthorizedKeys(); err != nil {
		t.Fatal(err)
	}
	selected := selectedLine(t, store)
	if err := service.RedeployKeys(localContext(), store.Identity.Fingerprint(), httpapi.RedeployRequest{}); err != nil {
		t.Fatal(err)
	}
	managers := store.Trust.ListManagers()
	if len(managers) != 1 || managers[0].PublicKey != selected || managers[0].Source != "redeploy" {
		t.Fatalf("unexpected managers after re-deploy: %+v", managers)
	}
	data, err := os.ReadFile(store.AuthorizedKeysFile())
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), other) || !strings.Contains(string(data), selected) {
		t.Fatalf("authorized keys were not replaced: %q", data)
	}
	if err := service.RedeployKeys(localContext(), store.Identity.Fingerprint(), httpapi.RedeployRequest{PublicKey: "not-a-key"}); err == nil || err.Error() != "service: invalid management public key" {
		t.Fatalf("invalid key was accepted: %v", err)
	}
	if err := service.RedeployKeys(peerContext("unpaired"), store.Identity.Fingerprint(), httpapi.RedeployRequest{}); err == nil || err.Error() != "service: a management key is required" {
		t.Fatalf("unexpected manager error: %v", err)
	}
}

func TestPanicRemovesEveryManagerKey(t *testing.T) {
	service, store := newTestService(t)
	_, _, other := foreignManager(t)
	store.Trust.SetManagers([]trust.Manager{{Fingerprint: managedFingerprint(other), PublicKey: other}})
	if err := store.RewriteAuthorizedKeys(); err != nil {
		t.Fatal(err)
	}
	if err := service.Panic(peerContext("unpaired")); err == nil || err.Error() != "service: this action is local only" {
		t.Fatalf("unexpected remote panic error: %v", err)
	}
	if err := service.Panic(localContext()); err == nil || err.Error() != "service: the calling process is unknown" {
		t.Fatalf("panic without a caller process was accepted: %v", err)
	}
	service.Gate = &consent.Gate{Runner: denyRunner{}}
	if err := service.Panic(ownerContext()); err == nil || !strings.Contains(err.Error(), "polkit denied") {
		t.Fatalf("unexpected polkit error: %v", err)
	}
	service.Gate = &consent.Gate{Runner: allowRunner{}}
	if err := service.Panic(ownerContext()); err != nil {
		t.Fatal(err)
	}
	if len(store.Trust.ListManagers()) != 0 {
		t.Fatal("panic left a manager key")
	}
	data, err := os.ReadFile(store.AuthorizedKeysFile())
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), other) {
		t.Fatal("panic left a manager key in the authorized keys file")
	}
	for _, own := range store.OwnAuthorizedKeys() {
		if !strings.Contains(string(data), own) {
			t.Fatal("panic removed an own key")
		}
	}
}

// INVENTORY: service.30.4
// INVENTORY: service.29.1
// INVENTORY: service.29.2
// INVENTORY: service.29.3
// INVENTORY: service.29.4
// INVENTORY: service.30.1
// INVENTORY: service.30.2
// INVENTORY: service.30.3
func TestKeySharingUsesAOneTimeSecret(t *testing.T) {
	service, store := newTestService(t)
	session, err := service.ShareStart(peerContext("unpaired"))
	if err == nil {
		t.Fatal("remote caller started a share")
	}
	session, err = service.ShareStart(localContext())
	if err != nil {
		t.Fatal(err)
	}
	if len(session.Secret) < 20 || session.Code == "" {
		t.Fatalf("unexpected share session: %+v", session)
	}
	ephemeral, public, err := pairing.NewEphemeral()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.ShareClaim(context.Background(), httpapi.KeyShareClaimRequest{Secret: "wrong", Ephemeral: public}); err == nil {
		t.Fatal("wrong secret was accepted")
	}
	response, err := service.ShareClaim(context.Background(), httpapi.KeyShareClaimRequest{Secret: session.Secret, Ephemeral: public})
	if err != nil {
		t.Fatal(err)
	}
	pem, err := pairing.Open(ephemeral, response.Envelope, session.Secret)
	if err != nil {
		t.Fatal(err)
	}
	expected, err := store.ManagementKeyPEM(store.SelectedFingerprint())
	if err != nil {
		t.Fatal(err)
	}
	if string(pem) != string(expected) {
		t.Fatal("shared key did not match the selected key")
	}
	if response.SourceID != store.Identity.Fingerprint() || response.PublicKey != selectedLine(t, store) {
		t.Fatalf("unexpected share response: %+v", response)
	}
	if _, err := service.ShareClaim(context.Background(), httpapi.KeyShareClaimRequest{Secret: session.Secret, Ephemeral: public}); err == nil {
		t.Fatal("share secret was reusable")
	}
	if _, err := service.ShareClaim(context.Background(), httpapi.KeyShareClaimRequest{}); err == nil || err.Error() != "service: secret and ephemeral key are required" {
		t.Fatalf("unexpected missing field error: %v", err)
	}
}

func TestISOSourceIsRuntimeState(t *testing.T) {
	service, store := newTestService(t)
	if got := service.ISOSource(localContext()); got != state.DefaultISOSource {
		t.Fatalf("unexpected default source %q", got)
	}
	if got := service.ISOSource(peerContext("unpaired")); got != "" {
		t.Fatalf("remote caller read the ISO source: %q", got)
	}
	if err := service.SetISOSource(peerContext("unpaired"), "path:/tmp/template"); err == nil || err.Error() != "service: this action is local only" {
		t.Fatalf("remote caller changed the ISO source: %v", err)
	}
	if err := service.SetISOSource(localContext(), "   "); err == nil {
		t.Fatal("an empty source was accepted")
	}
	if err := service.SetISOSource(localContext(), "github:example/template#deploytarget"); err != nil {
		t.Fatal(err)
	}
	if got := service.ISOSource(localContext()); got != "github:example/template" {
		t.Fatalf("the source was not normalized: %q", got)
	}
	reopened, err := state.Open(store.Dir)
	if err != nil {
		t.Fatal(err)
	}
	if reopened.Config.ISOSource != "github:example/template" {
		t.Fatalf("the source was not persisted: %q", reopened.Config.ISOSource)
	}
}

// INVENTORY: service.31.2
// INVENTORY: service.31.4
// INVENTORY: service.32.3
// INVENTORY: api.16.4
// INVENTORY: service.31.1
// INVENTORY: service.31.3
// INVENTORY: service.32.1
// INVENTORY: service.32.2
func TestBuildISO(t *testing.T) {
	service, _ := newTestService(t)
	if _, err := service.BuildISO(peerContext("unpaired"), httpapi.ISORequest{}); err == nil || err.Error() != "service: this action is local only" {
		t.Fatalf("unexpected local-only error: %v", err)
	}
	jobID, err := service.BuildISO(localContext(), httpapi.ISORequest{})
	if err != nil {
		t.Fatal(err)
	}
	job := waitForJobState(t, service.JobManager, jobID, jobs.StateFailed)
	if job.Kind != jobs.KindISO || job.Error != "service: deploy target ISO builder is not configured" {
		t.Fatalf("unexpected ISO job: %+v", job)
	}

	requests := make(chan httpapi.ISORequest, 1)
	service.ISOFunc = func(ctx context.Context, jobID string, request httpapi.ISORequest) error {
		requests <- request
		return nil
	}
	successID, err := service.BuildISO(ownerContext(), httpapi.ISORequest{Output: "/tmp/deploytarget.iso"})
	if err != nil {
		t.Fatal(err)
	}
	select {
	case request := <-requests:
		if request.Output != "/tmp/deploytarget.iso" || !request.OwnerKnown {
			t.Fatalf("unexpected ISO request: %+v", request)
		}
	case <-time.After(time.Second):
		t.Fatal("ISO callback was not called")
	}
	waitForJobState(t, service.JobManager, successID, jobs.StateSucceeded)
}

// INVENTORY: service.33.4
// INVENTORY: service.34.3
// INVENTORY: api.17.4
// INVENTORY: service.33.1
// INVENTORY: service.33.2
// INVENTORY: service.33.3
// INVENTORY: service.34.1
// INVENTORY: service.34.2
func TestPublish(t *testing.T) {
	service, store := newTestService(t)
	if _, err := service.Publish(peerContext("unpaired"), httpapi.PublishRequest{}); err == nil || err.Error() != "service: this action is local only" {
		t.Fatalf("unexpected local-only error: %v", err)
	}
	service.Gate = &consent.Gate{Runner: denyRunner{}}
	if _, err := service.Publish(localContext(), httpapi.PublishRequest{}); err == nil || err.Error() != "service: consent denied" {
		t.Fatalf("unexpected consent error: %v", err)
	}
	if len(service.JobManager.List()) != 0 {
		t.Fatal("consent failure created a publish job")
	}

	service.Gate = &consent.Gate{Runner: allowRunner{}}
	jobID, err := service.Publish(localContext(), httpapi.PublishRequest{})
	if err != nil {
		t.Fatal(err)
	}
	job := waitForJobState(t, service.JobManager, jobID, jobs.StateFailed)
	if job.Kind != jobs.KindPublish || job.Error != "service: publish is not configured" {
		t.Fatalf("unexpected publish job: %+v", job)
	}
	if store.Registration.Registered() {
		t.Fatal("failed publish changed the registration")
	}

	requests := make(chan httpapi.PublishRequest, 1)
	service.PublishFunc = func(ctx context.Context, jobID string, request httpapi.PublishRequest) error {
		requests <- request
		return nil
	}
	successID, err := service.Publish(localContext(), httpapi.PublishRequest{RemoteURL: "https://example.invalid/new", Branch: "main"})
	if err != nil {
		t.Fatal(err)
	}
	select {
	case request := <-requests:
		if request.RemoteURL != "https://example.invalid/new" || request.Branch != "main" {
			t.Fatalf("unexpected publish request: %+v", request)
		}
	case <-time.After(time.Second):
		t.Fatal("publish callback was not called")
	}
	waitForJobState(t, service.JobManager, successID, jobs.StateSucceeded)
}

func TestPush(t *testing.T) {
	service, store := newTestService(t)
	if _, err := service.Push(peerContext("unpaired"), store.Identity.Fingerprint(), httpapi.PushRequest{}); err == nil || err.Error() != "service: a management key is required" {
		t.Fatalf("unexpected manager error: %v", err)
	}
	service.Gate = &consent.Gate{Runner: denyRunner{}}
	if _, err := service.Push(localContext(), store.Identity.Fingerprint(), httpapi.PushRequest{}); err == nil || err.Error() != "service: consent denied" {
		t.Fatalf("unexpected consent error: %v", err)
	}
	if len(service.JobManager.List()) != 0 {
		t.Fatal("consent failure created a push job")
	}

	service.Gate = &consent.Gate{Runner: allowRunner{}}
	jobID, err := service.Push(localContext(), store.Identity.Fingerprint(), httpapi.PushRequest{})
	if err != nil {
		t.Fatal(err)
	}
	job := waitForJobState(t, service.JobManager, jobID, jobs.StateFailed)
	if job.Kind != jobs.KindPush || job.Error != "service: push is not configured" {
		t.Fatalf("unexpected push job: %+v", job)
	}

	called := make(chan string, 1)
	service.PushFunc = func(ctx context.Context, jobID string) error {
		called <- jobID
		return nil
	}
	successID, err := service.Push(localContext(), store.Identity.Fingerprint(), httpapi.PushRequest{Password: "secret"})
	if err != nil {
		t.Fatal(err)
	}
	select {
	case id := <-called:
		if id != successID {
			t.Fatalf("unexpected push job id %q, want %q", id, successID)
		}
	case <-time.After(time.Second):
		t.Fatal("push callback was not called")
	}
	waitForJobState(t, service.JobManager, successID, jobs.StateSucceeded)
}

func TestResetRegistration(t *testing.T) {
	service, store := newTestService(t)
	if err := service.ResetRegistration(localContext()); err == nil || err.Error() != "service: device is not registered" {
		t.Fatalf("unexpected empty reset error: %v", err)
	}
	store.Registration.Apply("https://example.invalid/flake", "main", "host", true, "", "")
	if err := service.ResetRegistration(peerContext("unpaired")); err == nil || err.Error() != "service: this action is local only" {
		t.Fatalf("unexpected local-only error: %v", err)
	}
	if err := service.ResetRegistration(localContext()); err != nil {
		t.Fatal(err)
	}
	if store.Registration.InstallMode != registration.ModeNoCommit || store.Registration.UpdatesAllowed || store.Registration.Reason != "no-commit" {
		t.Fatalf("unexpected reset registration: %+v", store.Registration)
	}
}

func TestManagersAndTargets(t *testing.T) {
	service, store := newTestService(t)
	_, _, line := foreignManager(t)
	store.Trust.AddManager(trust.Manager{Fingerprint: managedFingerprint(line), PublicKey: line})
	store.Trust.AddTarget(trust.Target{Fingerprint: "peer"})
	if len(service.Managers(localContext())) != 1 {
		t.Fatal("local caller did not receive managers")
	}
	if len(service.Managers(peerContext("unpaired"))) != 0 {
		t.Fatal("unmanaged caller received managers")
	}
	if len(service.Targets(localContext())) != 1 {
		t.Fatal("local caller did not receive targets")
	}
	if len(service.Targets(peerContext("unpaired"))) != 0 {
		t.Fatal("unmanaged caller received targets")
	}
	if err := service.RemoveManager(peerContext("unpaired"), managedFingerprint(line)); err == nil || err.Error() != "service: this action is local only" {
		t.Fatalf("unexpected remote remove error: %v", err)
	}
	if err := service.RemoveManager(localContext(), ""); err == nil || err.Error() != "service: a key fingerprint is required" {
		t.Fatalf("unexpected empty manager error: %v", err)
	}
	if err := service.RemoveManager(localContext(), managedFingerprint(line)); err != nil {
		t.Fatal(err)
	}
	if store.Trust.HasManager(managedFingerprint(line)) {
		t.Fatal("manager key was not removed")
	}
	if err := service.RemoveTarget(localContext(), ""); err == nil || err.Error() != "service: a device fingerprint is required" {
		t.Fatalf("unexpected empty target error: %v", err)
	}
	if err := service.RemoveTarget(localContext(), "peer"); err != nil {
		t.Fatal(err)
	}
	if store.Trust.HasTarget("peer") {
		t.Fatal("target was not removed")
	}
}

func TestManagerAndLocalHelpers(t *testing.T) {
	service, _ := newTestService(t)
	if err := service.requireManager(context.Background()); err == nil || err.Error() != "service: authenticated peer is required" {
		t.Fatalf("unexpected empty peer error: %v", err)
	}
	if err := service.requireManager(peerContext("unpaired")); err == nil || err.Error() != "service: a management key is required" {
		t.Fatalf("unexpected unsigned error: %v", err)
	}
	if err := service.requireManager(localContext()); err != nil {
		t.Fatalf("local caller was refused: %v", err)
	}
	if err := service.requireManager(managerContext("SHA256:key")); err != nil {
		t.Fatalf("manager caller was refused: %v", err)
	}

	if err := service.requireLocal(context.Background()); err == nil || err.Error() != "service: this action is local only" {
		t.Fatalf("unexpected local error: %v", err)
	}
	if err := service.requireLocal(peerContext("paired")); err == nil || err.Error() != "service: this action is local only" {
		t.Fatalf("unexpected local error: %v", err)
	}
	if err := service.requireLocal(localContext()); err != nil {
		t.Fatalf("local caller was refused: %v", err)
	}

	service.Gate = nil
	if err := service.authorize(localContext(), "harness", ""); err != nil {
		t.Fatalf("nil gate refused the action: %v", err)
	}
	service.Gate = &consent.Gate{Runner: denyRunner{}}
	if err := service.authorize(localContext(), "harness", ""); err == nil || err.Error() != "service: consent denied" {
		t.Fatalf("unexpected consent error: %v", err)
	}
	service.Gate = &consent.Gate{Runner: errorRunner{}}
	if err := service.authorize(localContext(), "harness", "password"); err == nil || err.Error() != "pam broken" {
		t.Fatalf("unexpected PAM error: %v", err)
	}
}

// INVENTORY: service.37.1
// INVENTORY: service.37.2
// INVENTORY: service.37.3
// INVENTORY: service.37.4
// INVENTORY: service.36.4
// INVENTORY: service.38.4
// INVENTORY: service.38.1
// INVENTORY: service.38.2
// INVENTORY: service.38.3
func TestAuthenticateManagement(t *testing.T) {
	service, store := newTestService(t)
	_, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(private)
	if err != nil {
		t.Fatal(err)
	}
	line := strings.TrimSpace(string(ssh.MarshalAuthorizedKey(signer.PublicKey())))
	fingerprint := ssh.FingerprintSHA256(signer.PublicKey())
	payload := []byte("nix-connect-management-v1\nGET\n/v1/jobs\n1\nnonce")
	signed, err := signer.Sign(rand.Reader, payload)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.AuthenticateManagement(context.Background(), line, payload, ssh.Marshal(signed)); err == nil {
		t.Fatal("an unauthorized key was accepted")
	}
	store.Trust.AddManager(trust.Manager{Fingerprint: fingerprint, PublicKey: line})
	got, err := service.AuthenticateManagement(context.Background(), line, payload, ssh.Marshal(signed))
	if err != nil || got != fingerprint {
		t.Fatalf("unexpected verification: %q %v", got, err)
	}
	tampered := []byte("nix-connect-management-v1\nPOST\n/v1/jobs\n1\nnonce")
	if _, err := service.AuthenticateManagement(context.Background(), line, tampered, ssh.Marshal(signed)); err == nil {
		t.Fatal("a tampered payload was accepted")
	}
	if _, err := service.AuthenticateManagement(context.Background(), "not-a-key", payload, ssh.Marshal(signed)); err == nil {
		t.Fatal("an invalid key was accepted")
	}
}
