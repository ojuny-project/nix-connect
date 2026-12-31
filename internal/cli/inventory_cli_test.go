package cli

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ojuny-project/nix-connect/internal/httpapi"
	"github.com/ojuny-project/nix-connect/internal/jobs"
	"github.com/ojuny-project/nix-connect/internal/remote"
)

type scriptedService struct {
	*fakeService
	devices            []httpapi.Device
	jobs               []jobs.Job
	job                jobs.Job
	status             httpapi.Status
	err                error
	devicesCalls       int
	registerReq        httpapi.RegisterRequest
	deployReq          httpapi.DeployRequest
	updateReq          httpapi.UpdateRequest
	unregisterPassword string
	publishReq         httpapi.PublishRequest
	remoteSession      remote.Session
	remoteStopped      bool
}

func (s *scriptedService) Status(context.Context) httpapi.Status {
	return s.status
}

func (s *scriptedService) Devices(context.Context) []httpapi.Device {
	s.devicesCalls++
	return s.devices
}

func (s *scriptedService) Jobs(context.Context) []jobs.Job {
	return s.jobs
}

func (s *scriptedService) Job(_ context.Context, id string) (jobs.Job, error) {
	if s.err != nil {
		return jobs.Job{}, s.err
	}
	if id != s.job.ID {
		return jobs.Job{}, errors.New(`service: unknown job "` + id + `"`)
	}
	return s.job, nil
}

func (s *scriptedService) Register(_ context.Context, _ string, request httpapi.RegisterRequest) error {
	s.registerReq = request
	return s.err
}

func (s *scriptedService) Unregister(_ context.Context, _ string, password string) error {
	s.unregisterPassword = password
	return s.err
}

func (s *scriptedService) Deploy(_ context.Context, _ string, request httpapi.DeployRequest) (string, error) {
	s.deployReq = request
	return "abc", s.err
}

func (s *scriptedService) Update(_ context.Context, _ string, request httpapi.UpdateRequest) (string, error) {
	s.updateReq = request
	return "abc", s.err
}

func (s *scriptedService) Publish(_ context.Context, request httpapi.PublishRequest) (string, error) {
	s.publishReq = request
	return "abc", s.err
}

func (s *scriptedService) Confirm(context.Context, string, string) error { return s.err }
func (s *scriptedService) Cancel(context.Context, string) error          { return s.err }

func (s *scriptedService) SSH(context.Context, string) (httpapi.SSHInfo, error) {
	if s.err != nil {
		return httpapi.SSHInfo{}, s.err
	}
	return httpapi.SSHInfo{Host: "10.0.0.5", User: "nixos", Port: 2222, AgentSocket: "/tmp/agent.sock"}, nil
}

func startScriptedServer(t *testing.T, service *scriptedService) string {
	t.Helper()
	directory := t.TempDir()
	socket := filepath.Join(directory, "control.sock")
	ctx, cancel := context.WithCancel(context.Background())
	server := httpapi.NewServer(service, nil)
	go func() { _ = server.ServeLocal(ctx, socket) }()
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
	return socket
}

func runScripted(t *testing.T, service *scriptedService, arguments ...string) (string, error) {
	t.Helper()
	socket := startScriptedServer(t, service)
	return runCLI(t, socket, arguments...)
}

func deviceList(count int) []httpapi.Device {
	result := make([]httpapi.Device, count)
	for index := range result {
		result[index] = httpapi.Device{ID: string(rune('a' + index)), ShortID: string(rune('a' + index)), Hostname: "host"}
	}
	return result
}

// INVENTORY: cli.1.1
// INVENTORY: cli.1.3
func TestSocketFlag(t *testing.T) {
	service := &scriptedService{status: httpapi.Status{ID: "abc"}, devices: deviceList(1)}
	output, err := runScripted(t, service, "status", "--socket", "/tmp/other")
	if err != nil || !strings.Contains(output, "abc") {
		t.Fatalf("unexpected result %q %v", output, err)
	}
}

// INVENTORY: cli.1.2
func TestDefaultSocket(t *testing.T) {
	if DefaultSocket != "/run/nix-connect/control.sock" {
		t.Fatalf("unexpected default %q", DefaultSocket)
	}
}

// INVENTORY: cli.1.4
func TestBadFlag(t *testing.T) {
	err := Run([]string{"--badflag"})
	if err == nil || !strings.Contains(err.Error(), "flag provided but not defined") {
		t.Fatalf("unexpected error: %v", err)
	}
}

// INVENTORY: cli.1.5
func TestMissingSocketDialError(t *testing.T) {
	err := Run([]string{"--socket", filepath.Join(t.TempDir(), "absent.sock"), "status"})
	if err == nil || !strings.Contains(err.Error(), "dial unix") {
		t.Fatalf("unexpected error: %v", err)
	}
}

// INVENTORY: cli.3.1
// INVENTORY: cli.3.2
// INVENTORY: cli.3.4
// INVENTORY: cli.27.1
// INVENTORY: cli.27.2
// INVENTORY: cli.27.3
// INVENTORY: cli.27.4
func TestStatusCommandJSON(t *testing.T) {
	service := &scriptedService{status: httpapi.Status{ID: "abc", Hostname: "host"}}
	output, err := runScripted(t, service, "status", "extra", "args")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(output, `"id": "abc"`) || !strings.HasPrefix(output, "{\n  ") || !strings.HasSuffix(output, "\n") {
		t.Fatalf("unexpected output %q", output)
	}
}

// INVENTORY: cli.4.1
// INVENTORY: cli.4.2
// INVENTORY: cli.4.3
func TestDevicesCommandJSON(t *testing.T) {
	service := &scriptedService{devices: []httpapi.Device{{ID: "self", Self: true}, {ID: "peer"}}}
	output, err := runScripted(t, service, "devices")
	if err != nil {
		t.Fatal(err)
	}
	var list []httpapi.Device
	if err := json.Unmarshal([]byte(output), &list); err != nil || len(list) != 2 || !list[0].Self {
		t.Fatalf("unexpected list %q: %v", output, err)
	}
}

// INVENTORY: cli.4.4
func TestDevicesError(t *testing.T) {
	service := &scriptedService{err: errors.New("boom")}
	if _, err := runScripted(t, service, "devices"); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

// INVENTORY: cli.5.1
// INVENTORY: cli.5.2
// INVENTORY: cli.5.4
func TestInfoMatch(t *testing.T) {
	service := &scriptedService{devices: []httpapi.Device{{ID: "a", Hostname: "one"}, {ID: "b", Hostname: "two", Kind: "live", Managed: true}}}
	output, err := runScripted(t, service, "info", "b")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(output, `"id": "b"`) || !strings.Contains(output, `"hostname": "two"`) || !strings.Contains(output, `"kind": "live"`) {
		t.Fatalf("unexpected output %q", output)
	}
	if service.devicesCalls != 1 {
		t.Fatalf("unexpected device calls %d", service.devicesCalls)
	}
}

// INVENTORY: cli.5.3
// INVENTORY: cli.7.1
// INVENTORY: cli.7.3
func TestInfoUnknown(t *testing.T) {
	service := &scriptedService{devices: deviceList(1)}
	output, err := runScripted(t, service, "info", "zzz")
	if err == nil || err.Error() != `nixconnect: unknown device "zzz"` {
		t.Fatalf("unexpected error: %v", err)
	}
	if output != "" {
		t.Fatalf("unexpected output %q", output)
	}
}

// INVENTORY: cli.6.1
// INVENTORY: cli.6.2
// INVENTORY: cli.6.3
func TestInfoIDs(t *testing.T) {
	fingerprint := strings.Repeat("a", 52)
	service := &scriptedService{devices: []httpapi.Device{{ID: fingerprint, ShortID: fingerprint[:8]}}}
	if _, err := runScripted(t, service, "info", fingerprint); err != nil {
		t.Fatal(err)
	}
	if _, err := runScripted(t, service, "info", fingerprint[:8]); err != nil {
		t.Fatal(err)
	}
	if _, err := runScripted(t, service, "info", fingerprint[:7]); err == nil || err.Error() != `nixconnect: unknown device "`+fingerprint[:7]+`"` {
		t.Fatalf("unexpected error: %v", err)
	}
}

// INVENTORY: cli.8.1
// INVENTORY: cli.8.2
// INVENTORY: cli.8.3
func TestInfoArgumentCount(t *testing.T) {
	service := &scriptedService{}
	for _, args := range [][]string{{"info"}, {"info", "a", "b"}} {
		err := Run(append([]string{"--socket", filepath.Join(t.TempDir(), "x.sock")}, args...))
		if err == nil || err.Error() != "nixconnect: info requires a device id" {
			t.Fatalf("unexpected error: %v", err)
		}
	}
	if service.devicesCalls != 0 {
		t.Fatal("daemon was contacted")
	}
}

// INVENTORY: cli.9.2
// INVENTORY: cli.9.3
func TestSSHErrors(t *testing.T) {
	service := &scriptedService{err: errors.New("boom")}
	if _, err := runScripted(t, service, "ssh", "peer"); err == nil {
		t.Fatal("ssh error was swallowed")
	}
	if _, err := runScripted(t, service, "ssh"); err == nil || err.Error() != "nixconnect: ssh requires a device" {
		t.Fatalf("unexpected error: %v", err)
	}
}

// INVENTORY: cli.11.1
// INVENTORY: cli.11.2
// INVENTORY: cli.11.3
func TestJobsCommandJSON(t *testing.T) {
	service := &scriptedService{jobs: []jobs.Job{{ID: "new"}, {ID: "old"}}}
	output, err := runScripted(t, service, "jobs", "--json")
	if err != nil {
		t.Fatal(err)
	}
	var list []jobs.Job
	if err := json.Unmarshal([]byte(output), &list); err != nil || len(list) != 2 || list[0].ID != "new" {
		t.Fatalf("unexpected output %q: %v", output, err)
	}
	service.jobs = []jobs.Job{}
	output, err = runScripted(t, service, "jobs", "--json")
	if err != nil || strings.TrimSpace(output) != "[]" {
		t.Fatalf("unexpected empty output %q %v", output, err)
	}
}

// INVENTORY: cli.12.1
// INVENTORY: cli.12.2
// INVENTORY: cli.12.3
// INVENTORY: cli.12.4
func TestJobCommand(t *testing.T) {
	service := &scriptedService{job: jobs.Job{ID: "abc", State: jobs.StateSucceeded}}
	output, err := runScripted(t, service, "job", "abc")
	if err != nil || !strings.Contains(output, `"id": "abc"`) {
		t.Fatalf("unexpected result %q %v", output, err)
	}
	if _, err := runScripted(t, service, "job", "zzz"); err == nil || !strings.Contains(err.Error(), "unknown job") {
		t.Fatalf("unexpected error: %v", err)
	}
	for _, args := range [][]string{{"job"}, {"job", "a", "b"}} {
		if _, err := runScripted(t, service, args...); err == nil || err.Error() != "nixconnect: job requires a job id" {
			t.Fatalf("unexpected error: %v", err)
		}
	}
}

// INVENTORY: cli.13.1
// INVENTORY: cli.13.3
// INVENTORY: cli.13.4
func TestConfirmCommand(t *testing.T) {
	service := &scriptedService{}
	output, err := runScripted(t, service, "confirm", "abc")
	if err != nil || output != "" {
		t.Fatalf("unexpected result %q %v", output, err)
	}
	if _, err := runScripted(t, service, "confirm"); err == nil || err.Error() != "nixconnect: confirm requires a job id" {
		t.Fatalf("unexpected error: %v", err)
	}
	service.err = errors.New("rejected")
	if _, err := runScripted(t, service, "confirm", "abc"); err == nil {
		t.Fatal("rejected confirm succeeded")
	}
}

// INVENTORY: cli.14.1
// INVENTORY: cli.14.3
// INVENTORY: cli.14.4
func TestCancelCommand(t *testing.T) {
	service := &scriptedService{}
	if _, err := runScripted(t, service, "cancel", "abc"); err != nil {
		t.Fatal(err)
	}
	if _, err := runScripted(t, service, "cancel"); err == nil || err.Error() != "nixconnect: cancel requires a job id" {
		t.Fatalf("unexpected error: %v", err)
	}
}

// INVENTORY: cli.15.1
// INVENTORY: cli.15.2
// INVENTORY: cli.15.3
// INVENTORY: cli.15.5
func TestRegisterFlags(t *testing.T) {
	service := &scriptedService{}
	_, err := runScripted(t, service, "register", "--flake", "https://example.invalid/r", "--branch", "dev", "--host", "h", "--account", "a", "--ssh-user", "u", "--ssh-port", "2222", "peer")
	if err != nil {
		t.Fatal(err)
	}
	request := service.registerReq
	if request.Repository != "https://example.invalid/r" || request.Branch != "dev" || request.Host != "h" || request.Account != "a" || request.SSHUser != "u" || request.SSHPort != 2222 {
		t.Fatalf("unexpected request: %+v", request)
	}
	service.registerReq = httpapi.RegisterRequest{}
	if _, err := runScripted(t, service, "register", "--flake", "repo", "--host", "h", "peer"); err != nil {
		t.Fatal(err)
	}
	if service.registerReq.Branch != "main" {
		t.Fatalf("unexpected default branch %q", service.registerReq.Branch)
	}
}

// INVENTORY: cli.15.4
func TestRegisterArgCount(t *testing.T) {
	service := &scriptedService{}
	for _, args := range [][]string{{"register"}, {"register", "a", "b"}} {
		if _, err := runScripted(t, service, args...); err == nil || err.Error() != "nixconnect: register requires a device id" {
			t.Fatalf("unexpected error: %v", err)
		}
	}
}

// INVENTORY: cli.16.1
// INVENTORY: cli.16.2
// INVENTORY: cli.16.3
func TestUnregisterFlags(t *testing.T) {
	service := &scriptedService{}
	if _, err := runScripted(t, service, "unregister", "--password", "pw", "peer"); err != nil {
		t.Fatal(err)
	}
	if _, err := runScripted(t, service, "unregister"); err == nil || err.Error() != "nixconnect: unregister requires a device id" {
		t.Fatalf("unexpected error: %v", err)
	}
}

// INVENTORY: cli.17.1
// INVENTORY: cli.17.2
// INVENTORY: cli.17.3
// INVENTORY: cli.17.5
func TestDeployFlags(t *testing.T) {
	service := &scriptedService{}
	output, err := runScripted(t, service, "deploy", "--flake", "repo", "--branch", "dev", "--host", "h", "--password", "pw", "--mode", "manual", "--no-magic-rollback", "--timeout", "30", "--home-mode", "reformat", "--home-disk", "/dev/sdb", "--home-filesystem", "btrfs", "--home-encrypt", "--home-passphrase", "homesec", "peer")
	if err != nil || output != "abc\n" {
		t.Fatalf("unexpected result %q %v", output, err)
	}
	request := service.deployReq
	if request.Repository != "repo" || request.Branch != "dev" || request.Host != "h" || request.Password != "pw" || request.Mode != "manual" || request.MagicRollback == nil || *request.MagicRollback || request.Timeout != 30 {
		t.Fatalf("unexpected request: %+v", request)
	}
	if request.HomeMode != "reformat" || request.HomeDisk != "/dev/sdb" || request.HomeFileSystem != "btrfs" || !request.HomeEncrypt || request.HomePassphrase != "homesec" {
		t.Fatalf("unexpected home request: %+v", request)
	}
	if _, err := runScripted(t, service, "deploy", "peer", "--home-mode", "existing", "--home-partition", "/dev/sdb1", "--home-passphrase", "homesec"); err != nil {
		t.Fatal(err)
	}
	if service.deployReq.HomeMode != "existing" || service.deployReq.HomePartition != "/dev/sdb1" || service.deployReq.HomePassphrase != "homesec" || service.deployReq.HomeEncrypt {
		t.Fatalf("unexpected existing home request: %+v", service.deployReq)
	}
	if _, err := runScripted(t, service, "deploy", "peer", "--home-mode", "reformat", "--home-disk", "/dev/sdb", "--home-encrypt", "--encrypt", "--disk-passphrase", "rootsec"); err != nil {
		t.Fatal(err)
	}
	if !service.deployReq.HomeEncrypt || service.deployReq.HomePassphrase != "" || !service.deployReq.Encrypt || service.deployReq.DiskPassphrase != "rootsec" {
		t.Fatalf("shared root passphrase was not left to the backend: %+v", service.deployReq)
	}
	if _, err := runScripted(t, service, "deploy", "peer", "--home-mode", "existing", "--home-partition", "/dev/sdb1", "--home-passphrase", "homesec", "--encrypt", "--disk-passphrase", "rootsec"); err != nil {
		t.Fatal(err)
	}
	if service.deployReq.HomeMode != "existing" || service.deployReq.HomePassphrase != "homesec" || !service.deployReq.Encrypt || service.deployReq.DiskPassphrase != "rootsec" {
		t.Fatalf("unexpected existing LUKS request: %+v", service.deployReq)
	}
	if _, err := runScripted(t, service, "deploy"); err == nil || err.Error() != "nixconnect: deploy requires a device id" {
		t.Fatalf("unexpected error: %v", err)
	}
}

// INVENTORY: cli.18.1
// INVENTORY: cli.18.2
// INVENTORY: cli.18.3
// INVENTORY: cli.18.4
func TestUpdateFlags(t *testing.T) {
	service := &scriptedService{}
	output, err := runScripted(t, service, "update", "--flake", "repo", "--host", "h", "peer")
	if err != nil || output != "abc\n" {
		t.Fatalf("unexpected result %q %v", output, err)
	}
	if _, err := runScripted(t, service, "update"); err == nil || err.Error() != "nixconnect: deploy requires a device id" {
		t.Fatalf("unexpected error: %v", err)
	}
}

// INVENTORY: cli.19.1
// INVENTORY: cli.19.2
// INVENTORY: cli.19.3
// INVENTORY: cli.19.4
// INVENTORY: cli.19.5
func TestMagicFlags(t *testing.T) {
	service := &scriptedService{}
	if _, err := runScripted(t, service, "update", "--magic-rollback", "peer"); err != nil {
		t.Fatal(err)
	}
	if service.updateReq.MagicRollback == nil || !*service.updateReq.MagicRollback {
		t.Fatal("magic-rollback was not true")
	}
	if _, err := runScripted(t, service, "update", "--magic-rollback", "--no-magic-rollback", "--mode", "manual", "--timeout", "42", "peer"); err != nil {
		t.Fatal(err)
	}
	if service.updateReq.MagicRollback == nil || *service.updateReq.MagicRollback {
		t.Fatal("both flags did not resolve to false")
	}
	if service.updateReq.Mode != "manual" || service.updateReq.Timeout != 42 {
		t.Fatalf("unexpected request: %+v", service.updateReq)
	}
	if _, err := runScripted(t, service, "update", "peer"); err != nil {
		t.Fatal(err)
	}
	if service.updateReq.MagicRollback != nil {
		t.Fatal("default magic rollback was not nil")
	}
}

// INVENTORY: cli.20.1
// INVENTORY: cli.20.2
// INVENTORY: cli.20.3
// INVENTORY: cli.20.4
func TestPublishFlags(t *testing.T) {
	service := &scriptedService{}
	output, err := runScripted(t, service, "publish", "--remote", "https://example.invalid/r", "--branch", "dev", "--password", "pw", "ignored")
	if err != nil || output != "abc\n" {
		t.Fatalf("unexpected result %q %v", output, err)
	}
	if service.publishReq.RemoteURL != "https://example.invalid/r" || service.publishReq.Branch != "dev" || service.publishReq.Password != "pw" {
		t.Fatalf("unexpected request: %+v", service.publishReq)
	}
	if _, err := runScripted(t, service, "publish"); err != nil {
		t.Fatal(err)
	}
	if service.publishReq.RemoteURL != "" {
		t.Fatalf("unexpected remote %q", service.publishReq.RemoteURL)
	}
}

// INVENTORY: cli.21.1
func TestBuildISOCommand(t *testing.T) {
	service := &scriptedService{}
	output, err := runScripted(t, service, "build-iso")
	if err != nil || !strings.Contains(output, "iso-job") {
		t.Fatalf("unexpected result %q %v", output, err)
	}
}

// INVENTORY: cli.22.1
// INVENTORY: cli.22.2
// INVENTORY: cli.22.3
// INVENTORY: cli.22.4
// INVENTORY: cli.22.5
func TestPairCommands(t *testing.T) {
	service := &scriptedService{}
	output, err := runScripted(t, service, "pair", "start", "peer")
	if err != nil || !strings.Contains(output, "123456") {
		t.Fatalf("unexpected result %q %v", output, err)
	}
	if output, err := runScripted(t, service, "pair", "confirm", "pair", "123456"); err != nil || output != "" {
		t.Fatalf("unexpected result %q %v", output, err)
	}
	if _, err := runScripted(t, service, "pair"); err == nil {
		t.Fatal("pair with no subcommand succeeded")
	}
	if _, err := runScripted(t, service, "pair", "bogus", "a", "b"); err == nil {
		t.Fatal("unknown pair subcommand succeeded")
	}
	if _, err := runScripted(t, service, "pair", "start"); err == nil {
		t.Fatal("pair start with no arguments succeeded")
	}
}

// INVENTORY: cli.23.1
// INVENTORY: cli.23.2
// INVENTORY: cli.23.3
func TestKeyShareCommand(t *testing.T) {
	service := &scriptedService{}
	output, err := runScripted(t, service, "key", "share")
	if err != nil || !strings.Contains(output, "share-secret") {
		t.Fatalf("unexpected result %q %v", output, err)
	}
	if _, err := runScripted(t, service, "key", "share", "peer"); err == nil || err.Error() != "nixconnect: key share" {
		t.Fatalf("unexpected error: %v", err)
	}
}

// INVENTORY: cli.24.1
// INVENTORY: cli.24.2
// INVENTORY: cli.24.3
// INVENTORY: cli.24.4
// INVENTORY: cli.24.5
func TestHelp(t *testing.T) {
	output, err := runCLI(t, filepath.Join(t.TempDir(), "missing.sock"), "help")
	if err != nil || !strings.Contains(output, "Commands:") || !strings.Contains(output, "With no command, nixconnect opens the TUI.") {
		t.Fatalf("unexpected help %q %v", output, err)
	}
	for _, command := range []string{"status", "devices", "info", "ssh", "jobs", "job", "confirm", "cancel", "register", "unregister", "deploy", "update", "publish", "build-iso", "pair start", "key share"} {
		if !strings.Contains(output, command) {
			t.Fatalf("help is missing %q", command)
		}
	}
	if json.Valid([]byte(output)) {
		t.Fatal("help output is valid JSON")
	}
	if err := Run([]string{"--help"}); err != nil {
		t.Fatalf("--help returned an error: %v", err)
	}
	if err := Run([]string{"-h"}); err != nil {
		t.Fatalf("-h returned an error: %v", err)
	}
}

// INVENTORY: cli.25.1
// INVENTORY: cli.25.2
// INVENTORY: cli.25.4
func TestUnknownCommand(t *testing.T) {
	if err := Run([]string{"bogus"}); err == nil || err.Error() != `nixconnect: unknown command "bogus"` {
		t.Fatalf("unexpected error: %v", err)
	}
	if err := Run([]string{"bogus-2"}); err == nil || err.Error() != `nixconnect: unknown command "bogus-2"` {
		t.Fatalf("unexpected error: %v", err)
	}
}

// INVENTORY: cli.6.4
func TestInfoFirstMatch(t *testing.T) {
	service := &scriptedService{devices: []httpapi.Device{{ID: "first", ShortID: "same"}, {ID: "second", ShortID: "same"}}}
	output, err := runScripted(t, service, "info", "same")
	if err != nil || !strings.Contains(output, `"id": "first"`) {
		t.Fatalf("unexpected result %q %v", output, err)
	}
}

// INVENTORY: cli.16.4
func TestUnregisterStdin(t *testing.T) {
	service := &scriptedService{}
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := writer.WriteString("pw\r\n"); err != nil {
		t.Fatal(err)
	}
	_ = writer.Close()
	original := os.Stdin
	os.Stdin = reader
	_, runErr := runScripted(t, service, "unregister", "--password-stdin", "peer")
	os.Stdin = original
	_ = reader.Close()
	if runErr != nil {
		t.Fatal(runErr)
	}
	if service.unregisterPassword != "pw" {
		t.Fatalf("unexpected password %q", service.unregisterPassword)
	}
}

// INVENTORY: cli.17.4
func TestDeployError(t *testing.T) {
	service := &scriptedService{err: errors.New("service: consent denied")}
	if _, err := runScripted(t, service, "deploy", "peer"); err == nil || !strings.Contains(err.Error(), "consent denied") {
		t.Fatalf("unexpected error: %v", err)
	}
}

// INVENTORY: cli.21.2
// INVENTORY: cli.21.3
// INVENTORY: cli.21.4
func TestBuildISOUsage(t *testing.T) {
	service := &scriptedService{}
	for _, args := range [][]string{{"build-iso", "extra"}, {"build-iso", "deploytarget", "extra"}} {
		if _, err := runScripted(t, service, args...); err == nil || !strings.Contains(err.Error(), "build-iso") {
			t.Fatalf("unexpected error: %v", err)
		}
	}
	if _, err := runScripted(t, service, "iso"); err == nil {
		t.Fatal("unknown iso command succeeded")
	}
}

// INVENTORY: cli.26.1
// INVENTORY: cli.26.2
// INVENTORY: cli.26.3
// INVENTORY: cli.26.4
// INVENTORY: cli.26.5
func TestPasswordSources(t *testing.T) {
	service := &scriptedService{}
	if _, err := runScripted(t, service, "unregister", "--password", "pw", "peer"); err != nil {
		t.Fatal(err)
	}
	if _, err := runScripted(t, service, "unregister", "--password-stdin", "peer"); err != nil {
		t.Fatal(err)
	}
}

// INVENTORY: cli.27.5
func TestJSONEncodeError(t *testing.T) {
	if err := printJSON(make(chan int)); err == nil || !strings.Contains(err.Error(), "unsupported type") {
		t.Fatalf("unexpected error: %v", err)
	}
}

// INVENTORY: cli.29.1
// INVENTORY: cli.29.2
// INVENTORY: cli.29.3
func TestNoYesFlag(t *testing.T) {
	for _, command := range []string{"register", "deploy", "update", "unregister", "publish"} {
		if err := Run([]string{command, "--yes", "peer"}); err == nil || !strings.Contains(err.Error(), "flag provided but not defined") {
			t.Fatalf("%s accepted --yes: %v", command, err)
		}
	}
}
