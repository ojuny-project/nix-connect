package service

import (
	"context"
	"net"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/ojuny-project/nix-connect/internal/httpapi"
	"github.com/ojuny-project/nix-connect/internal/info"
	"github.com/ojuny-project/nix-connect/internal/jobs"
	"github.com/ojuny-project/nix-connect/internal/pairing"
	"github.com/ojuny-project/nix-connect/internal/state"
	"github.com/ojuny-project/nix-connect/internal/trust"
)

func startTargetServer(t *testing.T, target *Service) int {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	certificate, err := target.Store.Identity.TLSCertificate()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	server := httpapi.NewServer(target, nil)
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = server.ServeTLSListener(ctx, listener, certificate, nil)
	}()
	t.Cleanup(func() {
		cancel()
		<-done
	})
	return listener.Addr().(*net.TCPAddr).Port
}

func authorizeManager(t *testing.T, target *state.Store, manager *state.Store) string {
	t.Helper()
	line, err := manager.SelectedAuthorizedKey()
	if err != nil {
		t.Fatal(err)
	}
	target.Trust.AddManager(trust.Manager{Fingerprint: managedFingerprint(line), PublicKey: line})
	return line
}

func TestRemotePairingIsOneWay(t *testing.T) {
	admin, adminStore := newTestService(t)
	target, targetStore := newTestService(t)
	port := startTargetServer(t, target)
	admin.Registry.Upsert(info.Payload{
		ID:          targetStore.Identity.Fingerprint(),
		Hostname:    "target",
		Kind:        "live",
		ControlPort: port,
		PublicKey:   targetStore.Identity.Public,
	}, "127.0.0.1")

	response, err := admin.PairStart(localContext(), httpapi.PairRequest{PeerID: targetStore.Identity.Fingerprint()})
	if err != nil {
		t.Fatal(err)
	}
	expected := pairing.Code(targetStore.Identity.Fingerprint(), adminStore.Identity.Fingerprint())
	if response.Code != expected {
		t.Fatalf("unexpected pairing code %q, want %q", response.Code, expected)
	}
	if pair, ok := admin.remotePair(response.ID); !ok || pair.TargetID != targetStore.Identity.Fingerprint() {
		t.Fatalf("remote pair was not tracked: %+v %t", pair, ok)
	}
	pending := target.PairPending(localContext())
	if len(pending) != 1 || pending[0].ManagerKey != selectedLine(t, adminStore) {
		t.Fatalf("the target did not record the manager key: %+v", pending)
	}
	if targetStore.Trust.HasManager(managedFingerprint(selectedLine(t, adminStore))) {
		t.Fatal("the manager key was accepted before the target confirmed")
	}

	if err := admin.PairConfirm(localContext(), httpapi.PairConfirmRequest{ID: response.ID, Code: "000000"}); err == nil {
		t.Fatal("wrong pairing code was accepted")
	}
	if adminStore.Trust.HasTarget(targetStore.Identity.Fingerprint()) {
		t.Fatal("wrong pairing code recorded the target")
	}
	if err := target.PairConfirm(localContext(), httpapi.PairConfirmRequest{ID: response.ID, Code: response.Code}); err != nil {
		t.Fatal(err)
	}
	if !targetStore.Trust.HasManager(managedFingerprint(selectedLine(t, adminStore))) {
		t.Fatal("the target did not accept the manager key")
	}
	if err := admin.PairConfirm(localContext(), httpapi.PairConfirmRequest{ID: response.ID, Code: response.Code}); err != nil {
		t.Fatal(err)
	}
	if !adminStore.Trust.HasTarget(targetStore.Identity.Fingerprint()) {
		t.Fatal("the manager did not record the target")
	}
	if adminStore.Trust.HasManager(managedFingerprint(selectedLine(t, targetStore))) {
		t.Fatal("pairing granted the target authority over the manager")
	}
	if targetStore.Trust.HasTarget(adminStore.Identity.Fingerprint()) {
		t.Fatal("pairing recorded the manager as a managed device")
	}
	if _, ok := admin.remotePair(response.ID); ok {
		t.Fatal("confirmed remote pair was not forgotten")
	}
	if err := admin.RemoveTarget(localContext(), targetStore.Identity.Fingerprint()); err != nil {
		t.Fatal(err)
	}
	if adminStore.Trust.HasTarget(targetStore.Identity.Fingerprint()) {
		t.Fatal("the manager still records the removed target")
	}
	if !targetStore.Trust.HasManager(managedFingerprint(selectedLine(t, adminStore))) {
		t.Fatal("removing the target also removed the target's manager key")
	}
}

func TestRemotePairingIsOneClickWhenTheTargetAcceptsTheKey(t *testing.T) {
	admin, adminStore := newTestService(t)
	target, targetStore := newTestService(t)
	port := startTargetServer(t, target)
	authorizeManager(t, targetStore, adminStore)
	admin.Registry.Upsert(info.Payload{
		ID:          targetStore.Identity.Fingerprint(),
		Hostname:    "deploy-target",
		Kind:        "live",
		ControlPort: port,
		PublicKey:   targetStore.Identity.Public,
	}, "127.0.0.1")

	response, err := admin.PairStart(localContext(), httpapi.PairRequest{PeerID: targetStore.Identity.Fingerprint()})
	if err != nil {
		t.Fatal(err)
	}
	if !response.Paired || !response.Accepted {
		t.Fatalf("expected a completed pairing: %+v", response)
	}
	if !adminStore.Trust.HasTarget(targetStore.Identity.Fingerprint()) {
		t.Fatal("the target was not recorded in one click")
	}
	if pending := target.PairPending(localContext()); len(pending) != 0 {
		t.Fatalf("one-click pairing created a target-side request: %+v", pending)
	}
	if _, ok := admin.remotePair(response.ID); ok {
		t.Fatal("one-click pairing created a remote pair record")
	}
}

func TestRemoteSSHUsesTheTargetAccount(t *testing.T) {
	admin, adminStore := newTestService(t)
	target, targetStore := newTestService(t)
	targetStore.Config.Account = "nixos"
	targetStore.Config.SSHUser = "nixos"
	authorizeManager(t, targetStore, adminStore)
	port := startTargetServer(t, target)
	admin.Registry.Upsert(info.Payload{
		ID:          targetStore.Identity.Fingerprint(),
		Hostname:    "deploy-target",
		Kind:        "live",
		ControlPort: port,
		SSHPort:     2200,
		PublicKey:   targetStore.Identity.Public,
	}, "127.0.0.1")
	adminStore.Trust.AddTarget(trust.Target{Fingerprint: targetStore.Identity.Fingerprint()})

	sshInfo, err := admin.SSH(localContext(), targetStore.Identity.Fingerprint())
	if err != nil {
		t.Fatal(err)
	}
	if sshInfo.User != "nixos" || sshInfo.Port != 2200 {
		t.Fatalf("the target account was not used: %+v", sshInfo)
	}
}

func TestRemoteJobsIncludeTheTargetsOwnJobs(t *testing.T) {
	admin, adminStore := newTestService(t)
	target, targetStore := newTestService(t)
	authorizeManager(t, targetStore, adminStore)
	port := startTargetServer(t, target)
	admin.Registry.Upsert(info.Payload{
		ID:          targetStore.Identity.Fingerprint(),
		Hostname:    "deploy-target",
		Kind:        "live",
		ControlPort: port,
		PublicKey:   targetStore.Identity.Public,
	}, "127.0.0.1")
	adminStore.Trust.AddTarget(trust.Target{Fingerprint: targetStore.Identity.Fingerprint()})
	remoteJob, err := target.JobManager.Create(jobs.KindDeploy, targetStore.Identity.Fingerprint(), targetStore.Identity.Fingerprint())
	if err != nil {
		t.Fatal(err)
	}

	found := false
	for _, job := range admin.Jobs(localContext()) {
		if job.ID == remoteJob.ID {
			found = true
		}
	}
	if !found {
		t.Fatalf("the target's own job was not aggregated: %+v", admin.Jobs(localContext()))
	}
	if list := admin.LocalJobs(localContext()); len(list) != 0 {
		t.Fatalf("local jobs returned aggregated entries: %+v", list)
	}
}

func TestRemoteUpdateForwardsTheSelectedKey(t *testing.T) {
	admin, adminStore := newTestService(t)
	target, targetStore := newTestService(t)
	authorizeManager(t, targetStore, adminStore)
	requests := make(chan httpapi.UpdateRequest, 1)
	target.UpdateFunc = func(ctx context.Context, jobID, targetID string, request httpapi.UpdateRequest) error {
		requests <- request
		return nil
	}
	port := startTargetServer(t, target)
	admin.Registry.Upsert(info.Payload{
		ID:          targetStore.Identity.Fingerprint(),
		Hostname:    "target",
		Kind:        "installed",
		ControlPort: port,
		PublicKey:   targetStore.Identity.Public,
	}, "127.0.0.1")

	magic := false
	if _, err := admin.Update(localContext(), targetStore.Identity.Fingerprint(), httpapi.UpdateRequest{Password: "secret", MagicRollback: &magic}); err != nil {
		t.Fatal(err)
	}
	select {
	case request := <-requests:
		expected := selectedLine(t, adminStore)
		if request.AdminKey != expected {
			t.Fatalf("selected key was not forwarded: %q", request.AdminKey)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("target update callback was not called")
	}
	deadline := time.Now().Add(3 * time.Second)
	for {
		list := target.JobManager.List()
		if len(list) == 1 && list[0].State == jobs.StateSucceeded {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("target update job did not finish: %+v", list)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestRemotePushForwardsToTheTarget(t *testing.T) {
	admin, adminStore := newTestService(t)
	target, targetStore := newTestService(t)
	authorizeManager(t, targetStore, adminStore)
	called := make(chan string, 1)
	target.PushFunc = func(ctx context.Context, jobID string) error {
		called <- jobID
		return nil
	}
	port := startTargetServer(t, target)
	admin.Registry.Upsert(info.Payload{
		ID:          targetStore.Identity.Fingerprint(),
		Hostname:    "target",
		Kind:        "installed",
		ControlPort: port,
		PublicKey:   targetStore.Identity.Public,
	}, "127.0.0.1")

	jobID, err := admin.Push(localContext(), targetStore.Identity.Fingerprint(), httpapi.PushRequest{Password: "secret"})
	if err != nil {
		t.Fatal(err)
	}
	select {
	case id := <-called:
		if id != jobID {
			t.Fatalf("unexpected push job id %q, want %q", id, jobID)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("target push callback was not called")
	}
	waitForJobState(t, target.JobManager, jobID, jobs.StateSucceeded)
	if _, ok := admin.remoteJob(jobID); !ok {
		t.Fatal("remote push job was not tracked")
	}
}

func TestRemoteAccessRequiresAnAcceptedManagerKey(t *testing.T) {
	admin, adminStore := newTestService(t)
	target, targetStore := newTestService(t)
	target.UpdateFunc = func(context.Context, string, string, httpapi.UpdateRequest) error { return nil }
	port := startTargetServer(t, target)
	admin.Registry.Upsert(info.Payload{
		ID:          targetStore.Identity.Fingerprint(),
		Hostname:    "target",
		Kind:        "installed",
		ControlPort: port,
		PublicKey:   targetStore.Identity.Public,
	}, "127.0.0.1")

	if _, err := admin.Update(localContext(), targetStore.Identity.Fingerprint(), httpapi.UpdateRequest{}); err == nil || !strings.Contains(err.Error(), "no authorized management key") {
		t.Fatalf("an unaccepted manager key was allowed: %v", err)
	}
	authorizeManager(t, targetStore, adminStore)
	jobID, err := admin.Update(localContext(), targetStore.Identity.Fingerprint(), httpapi.UpdateRequest{})
	if err != nil {
		t.Fatal(err)
	}
	waitForJobState(t, target.JobManager, jobID, jobs.StateSucceeded)
}

func TestRemoteRegistrationForwardsToTheTarget(t *testing.T) {
	admin, adminStore := newTestService(t)
	target, targetStore := newTestService(t)
	authorizeManager(t, targetStore, adminStore)
	port := startTargetServer(t, target)
	admin.Registry.Upsert(info.Payload{
		ID:          targetStore.Identity.Fingerprint(),
		Hostname:    "target",
		Kind:        "installed",
		ControlPort: port,
		PublicKey:   targetStore.Identity.Public,
	}, "127.0.0.1")

	request := httpapi.RegisterRequest{Repository: "https://example.invalid/flake", Branch: "main", Host: "host"}
	if err := admin.Register(localContext(), targetStore.Identity.Fingerprint(), request); err != nil {
		t.Fatal(err)
	}
	if !targetStore.Registration.Registered() || targetStore.Registration.Repository != request.Repository {
		t.Fatalf("registration was not written on the target: %+v", targetStore.Registration)
	}
	if adminStore.Registration.Registered() {
		t.Fatal("registration was written on the manager")
	}
	if err := admin.Unregister(localContext(), targetStore.Identity.Fingerprint(), ""); err != nil {
		t.Fatal(err)
	}
	if targetStore.Registration.Registered() {
		t.Fatal("unregister did not reach the target")
	}
}

func TestShareReceiveImportsTheSourceKey(t *testing.T) {
	source, sourceStore := newTestService(t)
	recipient, recipientStore := newTestService(t)
	port := startTargetServer(t, source)

	session, err := source.ShareStart(localContext())
	if err != nil {
		t.Fatal(err)
	}
	before := recipientStore.SelectedFingerprint()
	response, err := recipient.ShareReceive(localContext(), httpapi.KeyReceiveRequest{
		Address: net.JoinHostPort("127.0.0.1", strconv.Itoa(port)),
		Secret:  session.Secret,
	})
	if err != nil {
		t.Fatal(err)
	}
	if response.SourceID != sourceStore.Identity.Fingerprint() {
		t.Fatalf("unexpected source identity: %+v", response)
	}
	fingerprint := managedFingerprint(response.PublicKey)
	if !recipientStore.HasManagementKey(fingerprint) {
		t.Fatal("the shared key was not imported")
	}
	if recipientStore.SelectedFingerprint() != before {
		t.Fatal("importing a key changed the selection")
	}
	expected := pairing.Code(sourceStore.Identity.Fingerprint(), fingerprint)
	if response.Code != expected {
		t.Fatalf("unexpected share code %q, want %q", response.Code, expected)
	}
	if _, err := recipient.ShareReceive(localContext(), httpapi.KeyReceiveRequest{Address: "127.0.0.1:1", Secret: session.Secret}); err == nil {
		t.Fatal("a used share secret was accepted")
	}

	hostname := "source-host"
	recipient.Registry.Upsert(info.Payload{
		ID:          sourceStore.Identity.Fingerprint(),
		Hostname:    hostname,
		ControlPort: port,
		PublicKey:   sourceStore.Identity.Public,
	}, "127.0.0.1")
	second, err := source.ShareStart(localContext())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := recipient.ShareReceive(localContext(), httpapi.KeyReceiveRequest{
		Address: hostname,
		Secret:  second.Secret,
	}); err != nil {
		t.Fatalf("a discovered hostname did not resolve: %v", err)
	}
}

func TestRemoteDeployForwardsAndAggregatesJob(t *testing.T) {
	admin, adminStore := newTestService(t)
	target, targetStore := newTestService(t)
	authorizeManager(t, targetStore, adminStore)
	requests := make(chan httpapi.DeployRequest, 1)
	target.DeployFunc = func(ctx context.Context, jobID, targetID string, request httpapi.DeployRequest) error {
		requests <- request
		return nil
	}
	port := startTargetServer(t, target)
	admin.Registry.Upsert(info.Payload{
		ID:          targetStore.Identity.Fingerprint(),
		Hostname:    "target",
		Kind:        "installed",
		ControlPort: port,
		PublicKey:   targetStore.Identity.Public,
	}, "127.0.0.1")
	adminStore.Trust.AddTarget(trust.Target{Fingerprint: targetStore.Identity.Fingerprint()})

	magic := false
	jobID, err := admin.Deploy(localContext(), targetStore.Identity.Fingerprint(), httpapi.DeployRequest{
		Repository:    "https://example.invalid/flake",
		Branch:        "main",
		Host:          "host",
		MagicRollback: &magic,
	})
	if err != nil {
		t.Fatal(err)
	}
	select {
	case request := <-requests:
		if request.Repository != "https://example.invalid/flake" || request.AdminKey == "" {
			t.Fatalf("unexpected forwarded request: %+v", request)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("target deploy callback was not called")
	}

	deadline := time.Now().Add(3 * time.Second)
	for {
		job, err := admin.Job(localContext(), jobID)
		if err == nil && job.State == jobs.StateSucceeded {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("remote job did not succeed: %+v %v", job, err)
		}
		time.Sleep(10 * time.Millisecond)
	}
	list := admin.Jobs(localContext())
	if len(list) != 1 || list[0].ID != jobID {
		t.Fatalf("unexpected aggregated jobs: %+v", list)
	}
}

func TestRemoteDeployRejectsUnmanagedInstalledDevice(t *testing.T) {
	admin, adminStore := newTestService(t)
	target, targetStore := newTestService(t)
	authorizeManager(t, targetStore, adminStore)
	port := startTargetServer(t, target)
	admin.Registry.Upsert(info.Payload{
		ID:          targetStore.Identity.Fingerprint(),
		Hostname:    "target",
		Kind:        "installed",
		ControlPort: port,
		PublicKey:   targetStore.Identity.Public,
	}, "127.0.0.1")

	_, err := admin.Deploy(localContext(), targetStore.Identity.Fingerprint(), httpapi.DeployRequest{
		Repository: "https://example.invalid/flake",
		Branch:     "main",
		Host:       "host",
	})
	if err == nil || !strings.Contains(err.Error(), "pair the device") {
		t.Fatalf("an unmanaged installed device was accepted: %v", err)
	}
}

func TestRemoteRedeployInstallsOnlyTheSelectedKey(t *testing.T) {
	admin, adminStore := newTestService(t)
	target, targetStore := newTestService(t)
	_, _, other := foreignManager(t)
	targetStore.Trust.SetManagers([]trust.Manager{{Fingerprint: managedFingerprint(other), PublicKey: other}})
	authorizeManager(t, targetStore, adminStore)
	port := startTargetServer(t, target)
	admin.Registry.Upsert(info.Payload{
		ID:          targetStore.Identity.Fingerprint(),
		Hostname:    "target",
		Kind:        "installed",
		ControlPort: port,
		PublicKey:   targetStore.Identity.Public,
	}, "127.0.0.1")

	if err := admin.RedeployKeys(localContext(), targetStore.Identity.Fingerprint(), httpapi.RedeployRequest{}); err != nil {
		t.Fatal(err)
	}
	managers := targetStore.Trust.ListManagers()
	expected := selectedLine(t, adminStore)
	if len(managers) != 1 || managers[0].PublicKey != expected {
		t.Fatalf("unexpected managers after remote re-deploy: %+v", managers)
	}
	data, err := os.ReadFile(targetStore.AuthorizedKeysFile())
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), other) || !strings.Contains(string(data), expected) {
		t.Fatalf("target authorized keys were not replaced: %q", data)
	}
}
