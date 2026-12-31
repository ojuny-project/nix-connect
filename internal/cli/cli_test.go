package cli

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ojuny-project/nix-connect/internal/httpapi"
	"github.com/ojuny-project/nix-connect/internal/jobs"
	"github.com/ojuny-project/nix-connect/internal/pairing"
	"github.com/ojuny-project/nix-connect/internal/trust"
)

type fakeService struct {
	panicked  bool
	redeploy  []string
	selectKey string
	isoSource string
	received  httpapi.KeyReceiveRequest
	register  httpapi.RegisterRequest
	hosts     []string
	deploy    httpapi.DeployRequest
	publish   httpapi.PublishRequest
	push      httpapi.PushRequest
	inspect   httpapi.FlakeInspectRequest
}

func (f *fakeService) Status(context.Context) httpapi.Status {
	return httpapi.Status{ID: "fake-id", ShortID: "fake-id", Hostname: "fake"}
}

func (f *fakeService) Devices(context.Context) []httpapi.Device {
	return []httpapi.Device{{ID: "peer", ShortID: "peer-id", Hostname: "peer"}}
}

func (f *fakeService) InspectFlake(_ context.Context, request httpapi.FlakeInspectRequest) (httpapi.FlakeInfo, error) {
	f.inspect = request
	hosts := f.hosts
	if hosts == nil {
		hosts = []string{"host"}
	}
	return httpapi.FlakeInfo{
		Repository: request.Repository,
		Ojuny:      true,
		Hosts:      hosts,
		Branches:   []string{"main", "dev"},
	}, nil
}

func (f *fakeService) Register(_ context.Context, _ string, request httpapi.RegisterRequest) error {
	f.register = request
	return nil
}
func (f *fakeService) Unregister(context.Context, string, string) error { return nil }

func (f *fakeService) Deploy(_ context.Context, _ string, request httpapi.DeployRequest) (string, error) {
	f.deploy = request
	return "deploy-job", nil
}

func (f *fakeService) Update(context.Context, string, httpapi.UpdateRequest) (string, error) {
	return "update-job", nil
}

func (f *fakeService) SSH(context.Context, string) (httpapi.SSHInfo, error) {
	return httpapi.SSHInfo{Host: "10.0.0.2", User: "harness", Port: 22}, nil
}

func (f *fakeService) Target(_ context.Context, id string) (httpapi.TargetInfo, error) {
	if id == "missing" {
		return httpapi.TargetInfo{}, errors.New("unknown device")
	}
	return httpapi.TargetInfo{
		Firmware: "efi",
		Flake: httpapi.FlakeStatus{
			RegisteredURL:    "https://example.invalid/flake",
			RegisteredBranch: "main",
			LocalPath:        "/home/alice/repos/nix-flake",
			LocalBranch:      "main",
			UpstreamURL:      "https://example.invalid/flake",
			UpstreamBranch:   "main",
			Ahead:            2,
			Behind:           1,
			Comparison:       httpapi.FlakeRelated,
		},
	}, nil
}

func (f *fakeService) Jobs(context.Context) []jobs.Job {
	return []jobs.Job{{ID: "job", State: jobs.StateSucceeded}}
}

func (f *fakeService) LocalJobs(context.Context) []jobs.Job {
	return []jobs.Job{{ID: "job", State: jobs.StateSucceeded}}
}

func (f *fakeService) Job(_ context.Context, id string) (jobs.Job, error) {
	if id != "job" {
		return jobs.Job{}, errors.New("unknown job")
	}
	return jobs.Job{ID: "job", State: jobs.StateSucceeded, Error: "build failed\n"}, nil
}

func (f *fakeService) Confirm(context.Context, string, string) error { return nil }
func (f *fakeService) Cancel(context.Context, string) error          { return nil }

func (f *fakeService) PairStart(context.Context, httpapi.PairRequest) (httpapi.PairResponse, error) {
	return httpapi.PairResponse{ID: "pair", Code: "123456"}, nil
}

func (f *fakeService) PairConfirm(context.Context, httpapi.PairConfirmRequest) error { return nil }
func (f *fakeService) PairCheck(context.Context, httpapi.PairCheckRequest) (httpapi.PairCheckResponse, error) {
	return httpapi.PairCheckResponse{Accepted: true}, nil
}
func (f *fakeService) PairPending(context.Context) []pairing.Request {
	return []pairing.Request{{ID: "pair", PeerID: "peer", Code: "123456", ManagerKey: "ssh-ed25519 AAAA"}}
}

func (f *fakeService) RedeployKeys(_ context.Context, id string, _ httpapi.RedeployRequest) error {
	f.redeploy = append(f.redeploy, id)
	return nil
}

func (f *fakeService) Panic(context.Context) error {
	f.panicked = true
	return nil
}

func (f *fakeService) Keys(context.Context) []httpapi.KeyInfo {
	return []httpapi.KeyInfo{{Fingerprint: "SHA256:key", PublicKey: "ssh-ed25519 AAAA", Selected: true}}
}

func (f *fakeService) SelectKey(_ context.Context, fingerprint string) error {
	f.selectKey = fingerprint
	return nil
}

func (f *fakeService) RotateKey(context.Context) (string, error) {
	return "SHA256:rotated", nil
}

func (f *fakeService) ShareStart(context.Context) (httpapi.KeyShareStartResponse, error) {
	return httpapi.KeyShareStartResponse{ID: "share", Secret: "share-secret", Code: "123456", Expires: time.Now().Add(time.Minute)}, nil
}

func (f *fakeService) ShareClaim(context.Context, httpapi.KeyShareClaimRequest) (httpapi.KeyShareClaimResponse, error) {
	return httpapi.KeyShareClaimResponse{SourceID: "source"}, nil
}

func (f *fakeService) ShareReceive(_ context.Context, request httpapi.KeyReceiveRequest) (httpapi.KeyShareClaimResponse, error) {
	f.received = request
	return httpapi.KeyShareClaimResponse{SourceID: "source", Source: "source-host", PublicKey: "ssh-ed25519 AAAA", Code: "123456"}, nil
}

func (f *fakeService) Managers(context.Context) []trust.Manager {
	return []trust.Manager{{Fingerprint: "SHA256:manager", PublicKey: "ssh-ed25519 AAAA"}}
}

func (f *fakeService) Targets(context.Context) []trust.Target {
	return []trust.Target{{Fingerprint: "peer", Hostname: "peer"}}
}

func (f *fakeService) RemoveManager(context.Context, string) error { return nil }
func (f *fakeService) RemoveTarget(context.Context, string) error  { return nil }

func (f *fakeService) ResetRegistration(context.Context) error { return nil }

func (f *fakeService) BuildISO(context.Context, httpapi.ISORequest) (string, error) {
	return "iso-job", nil
}

func (f *fakeService) ISOSource(context.Context) string {
	return "github:example/template"
}

func (f *fakeService) SetISOSource(_ context.Context, source string) error {
	f.isoSource = source
	return nil
}

func (f *fakeService) Publish(_ context.Context, request httpapi.PublishRequest) (string, error) {
	f.publish = request
	return "publish-job", nil
}

func (f *fakeService) Push(_ context.Context, _ string, request httpapi.PushRequest) (string, error) {
	f.push = request
	return "push-job", nil
}

func (f *fakeService) AuthenticateManagement(context.Context, string, []byte, []byte) (string, error) {
	return "", errors.New("not used")
}

func startServer(t *testing.T) (string, *fakeService, func()) {
	t.Helper()
	directory := t.TempDir()
	socket := filepath.Join(directory, "control.sock")
	ctx, cancel := context.WithCancel(context.Background())
	service := &fakeService{}
	server := httpapi.NewServer(service, nil)
	go func() {
		_ = server.ServeLocal(ctx, socket)
	}()
	deadline := time.Now().Add(2 * time.Second)
	for {
		if _, err := os.Stat(socket); err == nil {
			break
		}
		if time.Now().After(deadline) {
			cancel()
			t.Fatal("control socket did not appear")
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Cleanup(cancel)
	return socket, service, cancel
}

func captureStdout(t *testing.T, function func() error) (string, error) {
	t.Helper()
	original := os.Stdout
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stdout = writer
	runErr := function()
	_ = writer.Close()
	os.Stdout = original
	data, readErr := io.ReadAll(reader)
	_ = reader.Close()
	if readErr != nil {
		t.Fatal(readErr)
	}
	return string(data), runErr
}

func runCLI(t *testing.T, socket string, arguments ...string) (string, error) {
	t.Helper()
	all := append([]string{"--socket", socket}, arguments...)
	return captureStdout(t, func() error {
		return Run(all)
	})
}

func TestRunReadCommands(t *testing.T) {
	socket, _, _ := startServer(t)
	output, err := runCLI(t, socket, "status")
	if err != nil || !strings.Contains(output, "fake") {
		t.Fatalf("status: %q %v", output, err)
	}
	output, err = runCLI(t, socket, "devices")
	if err != nil || !strings.Contains(output, "peer") {
		t.Fatalf("devices: %q %v", output, err)
	}
	output, err = runCLI(t, socket, "info", "peer")
	if err != nil || !strings.Contains(output, "peer") {
		t.Fatalf("info: %q %v", output, err)
	}
	output, err = runCLI(t, socket, "info", "missing")
	if err == nil {
		t.Fatalf("unknown info was accepted: %q", output)
	}
	output, err = runCLI(t, socket, "jobs")
	if err != nil || !strings.Contains(output, "job") {
		t.Fatalf("jobs: %q %v", output, err)
	}
	output, err = runCLI(t, socket, "job", "job")
	if err != nil || !strings.Contains(output, "job") {
		t.Fatalf("job: %q %v", output, err)
	}
	output, err = runCLI(t, socket, "job", "--error", "job")
	if err != nil || output != "build failed\n" {
		t.Fatalf("job error: %q %v", output, err)
	}
	output, err = runCLI(t, socket, "jobs", "--json")
	if err != nil || !strings.Contains(output, `"id": "job"`) {
		t.Fatalf("jobs json: %q %v", output, err)
	}
	output, err = runCLI(t, socket, "job", "missing")
	if err == nil {
		t.Fatalf("unknown job was accepted: %q", output)
	}
}

func TestRunBranchesCommand(t *testing.T) {
	socket, service, _ := startServer(t)
	output, err := runCLI(t, socket, "branches", "--flake", "https://example.invalid/flake")
	if err != nil || output != "main\ndev\n" {
		t.Fatalf("branches: %q %v", output, err)
	}
	if service.inspect.Repository != "https://example.invalid/flake" || service.inspect.Branch != "" {
		t.Fatalf("unexpected inspect request: %+v", service.inspect)
	}
	if output, err := runCLI(t, socket, "branches"); err == nil {
		t.Fatalf("branches without --flake was accepted: %q", output)
	}
}

func TestRunMutationCommands(t *testing.T) {
	socket, service, _ := startServer(t)
	if output, err := runCLI(t, socket, "register", "peer", "--flake", "repo", "--branch", "register-branch", "--host", "host"); err != nil {
		t.Fatalf("register: %q %v", output, err)
	}
	if service.register.Branch != "register-branch" {
		t.Fatalf("register did not forward --branch: %+v", service.register)
	}
	if output, err := runCLI(t, socket, "unregister", "peer"); err != nil {
		t.Fatalf("unregister: %q %v", output, err)
	}
	if output, err := runCLI(t, socket, "deploy", "peer", "--flake", "repo", "--branch", "deploy-branch", "--target-repository", "https://example.invalid/target", "--target-branch", "release", "--host", "host", "--hostname", "installed-host"); err != nil || !strings.Contains(output, "deploy-job") {
		t.Fatalf("deploy: %q %v", output, err)
	}
	if service.deploy.Branch != "deploy-branch" {
		t.Fatalf("deploy did not forward --branch: %+v", service.deploy)
	}
	if service.deploy.Hostname != "installed-host" {
		t.Fatalf("deploy did not forward --hostname: %+v", service.deploy)
	}
	if service.deploy.TargetRepository != "https://example.invalid/target" || service.deploy.TargetBranch != "release" {
		t.Fatalf("deploy did not forward the target origin: %+v", service.deploy)
	}
	if output, err := runCLI(t, socket, "update", "peer"); err != nil || !strings.Contains(output, "update-job") {
		t.Fatalf("update: %q %v", output, err)
	}
	if output, err := runCLI(t, socket, "publish", "--remote", "https://example.invalid/new", "--branch", "publish-branch"); err != nil || !strings.Contains(output, "publish-job") {
		t.Fatalf("publish: %q %v", output, err)
	}
	if service.publish.Branch != "publish-branch" {
		t.Fatalf("publish did not forward --branch: %+v", service.publish)
	}
	if output, err := runCLI(t, socket, "push", "peer", "--password", "push-pw"); err != nil || !strings.Contains(output, "push-job") {
		t.Fatalf("push: %q %v", output, err)
	}
	if service.push.Password != "push-pw" {
		t.Fatalf("push did not forward the password: %+v", service.push)
	}
	if _, err := runCLI(t, socket, "push"); err == nil {
		t.Fatal("push without a device was accepted")
	}
	if output, err := runCLI(t, socket, "build-iso"); err != nil || !strings.Contains(output, "iso-job") {
		t.Fatalf("build-iso: %q %v", output, err)
	}
	if output, err := runCLI(t, socket, "build-iso", "-o", "/tmp/nix-connect-test.iso"); err != nil || !strings.Contains(output, "/tmp/nix-connect-test.iso") {
		t.Fatalf("build-iso output: %q %v", output, err)
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	if output, err := runCLI(t, socket, "build-iso", "-o", "~/nix-connect-test"); err != nil || !strings.Contains(output, filepath.Join(home, "nix-connect-test")) {
		t.Fatalf("build-iso home output: %q %v", output, err)
	}
	if output, err := runCLI(t, socket, "confirm", "job"); err != nil {
		t.Fatalf("confirm: %q %v", output, err)
	}
	if output, err := runCLI(t, socket, "cancel", "job"); err != nil {
		t.Fatalf("cancel: %q %v", output, err)
	}
	if output, err := runCLI(t, socket, "panic"); err != nil || !strings.Contains(output, "manager key") {
		t.Fatalf("panic: %q %v", output, err)
	}
	if !service.panicked {
		t.Fatal("panic was not forwarded")
	}
}

func TestRunPairAndKey(t *testing.T) {
	socket, service, _ := startServer(t)
	output, err := runCLI(t, socket, "pair", "start", "peer")
	if err != nil || !strings.Contains(output, "123456") {
		t.Fatalf("pair start: %q %v", output, err)
	}
	if output, err := runCLI(t, socket, "pair", "confirm", "pair", "123456"); err != nil {
		t.Fatalf("pair confirm: %q %v", output, err)
	}
	if output, err := runCLI(t, socket, "pair", "pending"); err != nil || !strings.Contains(output, "123456") {
		t.Fatalf("pair pending: %q %v", output, err)
	}
	output, err = runCLI(t, socket, "key", "list")
	if err != nil || !strings.Contains(output, "SHA256:key") {
		t.Fatalf("key list: %q %v", output, err)
	}
	if output, err := runCLI(t, socket, "key", "select", "SHA256:key"); err != nil {
		t.Fatalf("key select: %q %v", output, err)
	}
	if service.selectKey != "SHA256:key" {
		t.Fatalf("key select was not forwarded: %q", service.selectKey)
	}
	if output, err := runCLI(t, socket, "key", "rotate"); err != nil || !strings.Contains(output, "SHA256:rotated") {
		t.Fatalf("key rotate: %q %v", output, err)
	}
	output, err = runCLI(t, socket, "key", "share")
	if err != nil || !strings.Contains(output, "share-secret") || !strings.Contains(output, "123456") {
		t.Fatalf("key share: %q %v", output, err)
	}
	if !strings.Contains(output, "key receive fake share-secret") {
		t.Fatalf("key share did not print a usable receive command: %q", output)
	}
	output, err = runCLI(t, socket, "key", "receive", "source", "share-secret")
	if err != nil || !strings.Contains(output, "ssh-ed25519") {
		t.Fatalf("key receive: %q %v", output, err)
	}
	if service.received.Address != "source" || service.received.Secret != "share-secret" {
		t.Fatalf("receive was not forwarded: %+v", service.received)
	}
	if output, err := runCLI(t, socket, "key", "redeploy", "one", "two"); err != nil {
		t.Fatalf("key redeploy: %q %v", output, err)
	}
	if len(service.redeploy) != 2 || service.redeploy[0] != "one" || service.redeploy[1] != "two" {
		t.Fatalf("re-deploy order was not preserved: %v", service.redeploy)
	}
	if output, err := runCLI(t, socket, "key", "bogus"); err == nil {
		t.Fatalf("invalid key command was accepted: %q", output)
	}
}

func TestRunFlakeCommand(t *testing.T) {
	socket, _, _ := startServer(t)
	output, err := runCLI(t, socket, "flake", "peer")
	if err != nil {
		t.Fatalf("flake: %q %v", output, err)
	}
	for _, expected := range []string{
		"registered: https://example.invalid/flake main",
		"local: /home/alice/repos/nix-flake",
		"upstream: https://example.invalid/flake main",
		"compare: ahead 2, behind 1",
	} {
		if !strings.Contains(output, expected) {
			t.Fatalf("flake output is missing %q:\n%s", expected, output)
		}
	}
	output, err = runCLI(t, socket, "flake", "peer", "--json")
	if err != nil || !strings.Contains(output, `"ahead": 2`) || !strings.Contains(output, `"comparison": "related"`) {
		t.Fatalf("flake json: %q %v", output, err)
	}
	if _, err := runCLI(t, socket, "flake"); err == nil {
		t.Fatal("flake without a device was accepted")
	}
	if _, err := runCLI(t, socket, "flake", "missing"); err == nil {
		t.Fatal("flake for an unknown device was accepted")
	}
}

func TestRunResetTargetsAndManagers(t *testing.T) {
	socket, _, _ := startServer(t)
	if output, err := runCLI(t, socket, "reset"); err != nil {
		t.Fatalf("reset: %q %v", output, err)
	}
	output, err := runCLI(t, socket, "targets")
	if err != nil || !strings.Contains(output, "peer") {
		t.Fatalf("targets: %q %v", output, err)
	}
	if output, err := runCLI(t, socket, "targets", "remove", "peer"); err != nil {
		t.Fatalf("targets remove: %q %v", output, err)
	}
	if output, err := runCLI(t, socket, "targets", "bogus"); err == nil {
		t.Fatalf("invalid targets command was accepted: %q", output)
	}
	output, err = runCLI(t, socket, "managers")
	if err != nil || !strings.Contains(output, "SHA256:manager") {
		t.Fatalf("managers: %q %v", output, err)
	}
	if output, err := runCLI(t, socket, "managers", "remove", "SHA256:manager"); err != nil {
		t.Fatalf("managers remove: %q %v", output, err)
	}
	if output, err := runCLI(t, socket, "managers", "bogus"); err == nil {
		t.Fatalf("invalid managers command was accepted: %q", output)
	}
}

func TestRunHelpAndUnknown(t *testing.T) {
	output, err := runCLI(t, filepath.Join(t.TempDir(), "missing.sock"), "help")
	if err != nil || !strings.Contains(output, "Commands:") {
		t.Fatalf("help: %q %v", output, err)
	}
	if err := Run([]string{"--help"}); err != nil {
		t.Fatalf("--help: %v", err)
	}
	if err := Run([]string{"-h"}); err != nil {
		t.Fatalf("-h: %v", err)
	}
	if _, err := runCLI(t, filepath.Join(t.TempDir(), "missing.sock"), "unknown"); err == nil {
		t.Fatal("unknown command was accepted")
	}
}

func TestRunMissingSocket(t *testing.T) {
	if err := Run([]string{"--socket", filepath.Join(t.TempDir(), "missing.sock"), "status"}); err == nil {
		t.Fatal("missing socket was accepted")
	}
}

func TestPasswordValue(t *testing.T) {
	if value, err := passwordValue("inline", false); err != nil || value != "inline" {
		t.Fatalf("unexpected inline value: %q %v", value, err)
	}
	original := os.Stdin
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := writer.WriteString("secret\n"); err != nil {
		t.Fatal(err)
	}
	_ = writer.Close()
	os.Stdin = reader
	value, err := passwordValue("", true)
	os.Stdin = original
	_ = reader.Close()
	if err != nil || value != "secret" {
		t.Fatalf("unexpected stdin value: %q %v", value, err)
	}
}

func TestPrintJSONError(t *testing.T) {
	if err := printJSON("value", errors.New("boom")); err == nil || err.Error() != "boom" {
		t.Fatalf("unexpected print error: %v", err)
	}
}
