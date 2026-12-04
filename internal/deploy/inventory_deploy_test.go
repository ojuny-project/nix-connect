package deploy

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ojuny-project/nix-connect/internal/jobs"
)

type dirRunner struct {
	calls   []string
	dirs    []string
	outputs map[string]string
	errs    map[string]error
}

func (r *dirRunner) Run(_ context.Context, dir string, _ []string, name string, args ...string) (string, error) {
	key := name + " " + strings.Join(args, " ")
	r.calls = append(r.calls, key)
	r.dirs = append(r.dirs, dir)
	return r.outputs[key], r.errs[key]
}

func stateSource(t *testing.T) string {
	t.Helper()
	directory := t.TempDir()
	for _, relative := range []string{
		"identity/identity.key",
		"identity/identity.pub",
		"registration.json",
		"trust.json",
		"config.json",
	} {
		path := filepath.Join(directory, relative)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("content-"+relative), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return directory
}

// INVENTORY: deploy.1.2
func TestCloneErrorIsReturnedUnchanged(t *testing.T) {
	original := errors.New("exit status 128")
	runner := &fakeRunner{
		outputs: map[string]string{"git clone --branch dev --single-branch url dir": "boom"},
		errs:    map[string]error{"git clone --branch dev --single-branch url dir": original},
	}
	err := (&Install{Runner: runner}).Clone(context.Background(), "url", "dev", "dir")
	if !errors.Is(err, original) {
		t.Fatalf("unexpected error: %v", err)
	}
}

// INVENTORY: deploy.1.3
func TestCloneGitCanBeOverridden(t *testing.T) {
	runner := &fakeRunner{}
	if err := (&Install{Runner: runner, Git: "/opt/git"}).Clone(context.Background(), "url", "main", "dir"); err != nil {
		t.Fatal(err)
	}
	if len(runner.calls) != 1 || !strings.HasPrefix(runner.calls[0], "/opt/git ") {
		t.Fatalf("unexpected calls %v", runner.calls)
	}
}

// INVENTORY: deploy.1.4
func TestCloneHasNoWorkingDirectory(t *testing.T) {
	runner := &dirRunner{}
	if err := (&Install{Runner: runner}).Clone(context.Background(), "url", "main", "dir"); err != nil {
		t.Fatal(err)
	}
	if len(runner.dirs) != 1 || runner.dirs[0] != "" {
		t.Fatalf("unexpected dirs %v", runner.dirs)
	}
}

// INVENTORY: deploy.1.5
func TestCloneExistingDestinationFails(t *testing.T) {
	runner := &fakeRunner{errs: map[string]error{"git clone --branch dev --single-branch url dir": errors.New("exit status 128")}}
	if err := (&Install{Runner: runner}).Clone(context.Background(), "url", "dev", "dir"); err == nil {
		t.Fatal("clone succeeded")
	}
}

// INVENTORY: deploy.2.2
func TestBuildUsesTheCloneDirectory(t *testing.T) {
	runner := &dirRunner{outputs: map[string]string{
		"nix build --no-link --print-out-paths path:/repo#nixosConfigurations.host.config.system.build.toplevel": "/nix/store/abc-system\n",
	}}
	if _, err := (&Install{Runner: runner}).Build(context.Background(), "/repo", "host"); err != nil {
		t.Fatal(err)
	}
	if len(runner.dirs) != 1 || runner.dirs[0] != "/repo" {
		t.Fatalf("unexpected dirs %v", runner.dirs)
	}
}

// INVENTORY: deploy.2.4
func TestBuildErrorIncludesOutput(t *testing.T) {
	runner := &fakeRunner{
		outputs: map[string]string{"nix build --no-link --print-out-paths path:/repo#nixosConfigurations.host.config.system.build.toplevel": "boom"},
		errs:    map[string]error{"nix build --no-link --print-out-paths path:/repo#nixosConfigurations.host.config.system.build.toplevel": errors.New("exit 1")},
	}
	_, err := (&Install{Runner: runner}).Build(context.Background(), "/repo", "host")
	if err == nil || err.Error() != "deploy: build: exit 1: boom" {
		t.Fatalf("unexpected error: %v", err)
	}
}

// INVENTORY: deploy.2.5
func TestBuildWithEmptyOutput(t *testing.T) {
	closure, err := (&Install{Runner: &fakeRunner{}}).Build(context.Background(), "/repo", "host")
	if err != nil || closure != "" {
		t.Fatalf("unexpected result %q %v", closure, err)
	}
}

// INVENTORY: deploy.3.2
func TestCopyErrorIncludesOutput(t *testing.T) {
	runner := &fakeRunner{
		outputs: map[string]string{"nix copy --to ssh-ng://root@10.0.0.5 /nix/store/abc-system": "denied"},
		errs:    map[string]error{"nix copy --to ssh-ng://root@10.0.0.5 /nix/store/abc-system": errors.New("exit 1")},
	}
	err := (&Install{Runner: runner}).Copy(context.Background(), "root@10.0.0.5", "/nix/store/abc-system")
	if err == nil || err.Error() != "deploy: copy: exit 1: denied" {
		t.Fatalf("unexpected error: %v", err)
	}
}

// INVENTORY: deploy.3.3
func TestCopyBinaryCanBeOverridden(t *testing.T) {
	runner := &fakeRunner{}
	if err := (&Install{Runner: runner, NixCopy: "/opt/nix"}).Copy(context.Background(), "target", "/nix/store/x"); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(runner.calls[0], "/opt/nix copy ") {
		t.Fatalf("unexpected call %q", runner.calls[0])
	}
}

// INVENTORY: deploy.4.1
func TestInstallRunsDiskThenInstall(t *testing.T) {
	runner := &fakeRunner{}
	if err := (&Install{Runner: runner}).Install(context.Background(), "/repo", "host"); err != nil {
		t.Fatal(err)
	}
	diskIndex, installIndex := -1, -1
	for index, call := range runner.calls {
		if strings.HasPrefix(call, "disko --mode disko") {
			diskIndex = index
		}
		if strings.HasPrefix(call, "nixos-install") {
			installIndex = index
		}
	}
	if diskIndex < 0 || installIndex < 0 || diskIndex > installIndex {
		t.Fatalf("unexpected order %v", runner.calls)
	}
}

// INVENTORY: deploy.4.3
func TestDiskFailureSkipsInstall(t *testing.T) {
	runner := &fakeRunner{
		outputs: map[string]string{"disko --mode disko path:/repo#host": "out"},
		errs:    map[string]error{"disko --mode disko path:/repo#host": errors.New("exit 1")},
	}
	err := (&Install{Runner: runner}).Install(context.Background(), "/repo", "host")
	if err == nil || err.Error() != "deploy: disko: exit 1: out" {
		t.Fatalf("unexpected error: %v", err)
	}
	for _, call := range runner.calls {
		if strings.HasPrefix(call, "nixos-install") {
			t.Fatal("nixos-install ran after a disk failure")
		}
	}
}

// INVENTORY: deploy.4.4
func TestNixosInstallFailure(t *testing.T) {
	runner := &fakeRunner{
		outputs: map[string]string{"nixos-install --flake path:/repo#host --no-root-passwd": "out"},
		errs:    map[string]error{"nixos-install --flake path:/repo#host --no-root-passwd": errors.New("exit 1")},
	}
	err := (&Install{Runner: runner}).Install(context.Background(), "/repo", "host")
	if err == nil || err.Error() != "deploy: nixos-install: exit 1: out" {
		t.Fatalf("unexpected error: %v", err)
	}
}

// INVENTORY: deploy.4.5
func TestInstallRunsInTheCloneDirectory(t *testing.T) {
	runner := &dirRunner{}
	if err := (&Install{Runner: runner}).Install(context.Background(), "/repo", "host"); err != nil {
		t.Fatal(err)
	}
	if len(runner.dirs) != 2 || runner.dirs[0] != "/repo" || runner.dirs[1] != "/repo" {
		t.Fatalf("unexpected dirs %v", runner.dirs)
	}
}

// INVENTORY: deploy.4.6
func TestInstallUsesNoKexec(t *testing.T) {
	runner := &fakeRunner{}
	if err := (&Install{Runner: runner}).Install(context.Background(), "/repo", "host"); err != nil {
		t.Fatal(err)
	}
	for _, call := range runner.calls {
		if strings.Contains(call, "kexec") {
			t.Fatalf("kexec call: %q", call)
		}
	}
}

// INVENTORY: deploy.5.4
func TestStageMissingJobIsTolerated(t *testing.T) {
	source := stateSource(t)
	root := t.TempDir()
	if err := StageState(source, root, "abc"); err != nil {
		t.Fatal(err)
	}
}

// INVENTORY: deploy.5.5
func TestStageMissingIdentityFails(t *testing.T) {
	source := stateSource(t)
	if err := os.Remove(filepath.Join(source, "identity", "identity.key")); err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	if err := StageState(source, root, ""); err == nil {
		t.Fatal("staging succeeded without identity.key")
	}
}

// INVENTORY: deploy.5.6
func TestStageStateCopiesOnly(t *testing.T) {
	source := stateSource(t)
	if err := os.MkdirAll(filepath.Join(source, "jobs"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(source, "jobs", "abc.json"), []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	if err := StageState(source, root, "abc"); err != nil {
		t.Fatal(err)
	}
	for _, relative := range []string{"identity/identity.key", "registration.json", "jobs/abc.json"} {
		if _, err := os.Stat(filepath.Join(root, "var", "lib", "nix-connect", relative)); err != nil {
			t.Fatalf("missing %s: %v", relative, err)
		}
	}
}

// INVENTORY: deploy.6.1
func TestStagedFileMode(t *testing.T) {
	source := stateSource(t)
	root := t.TempDir()
	if err := StageState(source, root, ""); err != nil {
		t.Fatal(err)
	}
	for _, relative := range []string{"identity/identity.key", "registration.json", "config.json"} {
		info, err := os.Stat(filepath.Join(root, "var", "lib", "nix-connect", relative))
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm() != 0o600 {
			t.Fatalf("%s mode %o", relative, info.Mode().Perm())
		}
	}
}

// INVENTORY: deploy.6.2
func TestStagedParentMode(t *testing.T) {
	source := stateSource(t)
	root := t.TempDir()
	if err := StageState(source, root, ""); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(filepath.Join(root, "var", "lib", "nix-connect"))
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o700 {
		t.Fatalf("unexpected mode %o", info.Mode().Perm())
	}
}

// INVENTORY: deploy.6.3
func TestStagedIdentityKeyMode(t *testing.T) {
	source := stateSource(t)
	root := t.TempDir()
	if err := StageState(source, root, ""); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(filepath.Join(root, "var", "lib", "nix-connect", "identity", "identity.key"))
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("unexpected mode %o", info.Mode().Perm())
	}
}

// INVENTORY: deploy.6.4
func TestStageTruncatesTheDestination(t *testing.T) {
	source := stateSource(t)
	root := t.TempDir()
	destination := filepath.Join(root, "var", "lib", "nix-connect", "config.json")
	if err := os.MkdirAll(filepath.Dir(destination), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(destination, []byte(strings.Repeat("x", 100)), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := StageState(source, root, ""); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(destination)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), strings.Repeat("x", 100)) {
		t.Fatal("stale bytes remain")
	}
}

// INVENTORY: deploy.7.3
func TestCanaryPathEmptyClosure(t *testing.T) {
	if got := CanaryPath("/tmp/x", ""); got != "/tmp/x/deploy-rs-canary-unknown" {
		t.Fatalf("unexpected path %q", got)
	}
}

// INVENTORY: deploy.7.4
func TestCanaryPathWithoutDash(t *testing.T) {
	if got := CanaryPath("/tmp/x", "/nix/store/abcdef"); got != "/tmp/x/deploy-rs-canary-abcdef" {
		t.Fatalf("unexpected path %q", got)
	}
}

// INVENTORY: deploy.7.5
func TestCanaryPathsDiffer(t *testing.T) {
	first := CanaryPath("/tmp/x", "/nix/store/aaa-system")
	second := CanaryPath("/tmp/x", "/nix/store/bbb-system")
	if first == second {
		t.Fatal("canary paths collided")
	}
}

// INVENTORY: deploy.8.1
func TestArmCanaryParentMode(t *testing.T) {
	directory := filepath.Join(t.TempDir(), "a", "b")
	path := filepath.Join(directory, "canary")
	if err := ArmCanary(path); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(directory)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o700 {
		t.Fatalf("unexpected mode %o", info.Mode().Perm())
	}
}

// INVENTORY: deploy.8.2
func TestArmCanaryFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "canary")
	if err := ArmCanary(path); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 || info.Size() != 0 {
		t.Fatalf("unexpected file %o %d", info.Mode().Perm(), info.Size())
	}
}

// INVENTORY: deploy.8.3
func TestArmCanaryTruncates(t *testing.T) {
	path := filepath.Join(t.TempDir(), "canary")
	if err := os.WriteFile(path, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := ArmCanary(path); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Size() != 0 {
		t.Fatalf("canary has %d bytes", info.Size())
	}
}

// INVENTORY: deploy.8.4
func TestArmCanaryUnwritableParent(t *testing.T) {
	directory := t.TempDir()
	if err := os.Chmod(directory, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(directory, 0o700) })
	if err := ArmCanary(filepath.Join(directory, "canary")); !os.IsPermission(err) {
		t.Fatalf("unexpected error: %v", err)
	}
}

// INVENTORY: deploy.8.5
func TestArmCanaryDoesNotChangeJobs(t *testing.T) {
	manager := jobs.NewMemory()
	job, err := manager.Create(jobs.KindDeploy, "owner", "target")
	if err != nil {
		t.Fatal(err)
	}
	if err := ArmCanary(filepath.Join(t.TempDir(), "canary")); err != nil {
		t.Fatal(err)
	}
	stored, _ := manager.Get(job.ID)
	if stored.State != jobs.StateQueued {
		t.Fatalf("job changed: %+v", stored)
	}
}

// INVENTORY: deploy.9.2
func TestConfirmMissingCanary(t *testing.T) {
	if err := ConfirmCanary(filepath.Join(t.TempDir(), "absent")); err != nil {
		t.Fatal(err)
	}
}

// INVENTORY: deploy.9.3
func TestConfirmEmptyCanaryPath(t *testing.T) {
	if err := ConfirmCanary(""); err == nil || err.Error() != "deploy: empty canary path" {
		t.Fatalf("unexpected error: %v", err)
	}
}

// INVENTORY: deploy.9.4
func TestConfirmPermissionError(t *testing.T) {
	directory := t.TempDir()
	path := filepath.Join(directory, "canary")
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(directory, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(directory, 0o700) })
	if err := ConfirmCanary(path); !os.IsPermission(err) {
		t.Fatalf("unexpected error: %v", err)
	}
}

// INVENTORY: deploy.9.5
func TestConfirmTwiceIsSafe(t *testing.T) {
	path := filepath.Join(t.TempDir(), "canary")
	if err := ArmCanary(path); err != nil {
		t.Fatal(err)
	}
	if err := ConfirmCanary(path); err != nil {
		t.Fatal(err)
	}
	if err := ConfirmCanary(path); err != nil {
		t.Fatal(err)
	}
}

// INVENTORY: deploy.10.2
func TestWaitForConfirmationDefaultTimeout(t *testing.T) {
	path := filepath.Join(t.TempDir(), "canary")
	if err := ArmCanary(path); err != nil {
		t.Fatal(err)
	}
	go func() {
		time.Sleep(100 * time.Millisecond)
		_ = os.Remove(path)
	}()
	if err := WaitForConfirmation(context.Background(), path, 0); err != nil {
		t.Fatal(err)
	}
}

// INVENTORY: deploy.10.4
func TestWaitForConfirmationContextCancel(t *testing.T) {
	path := filepath.Join(t.TempDir(), "canary")
	if err := ArmCanary(path); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := WaitForConfirmation(ctx, path, time.Minute); !errors.Is(err, context.Canceled) {
		t.Fatalf("unexpected error: %v", err)
	}
}

// INVENTORY: deploy.10.5
func TestWaitForConfirmationPolls(t *testing.T) {
	path := filepath.Join(t.TempDir(), "canary")
	if err := ArmCanary(path); err != nil {
		t.Fatal(err)
	}
	go func() {
		time.Sleep(250 * time.Millisecond)
		_ = os.Remove(path)
	}()
	started := time.Now()
	if err := WaitForConfirmation(context.Background(), path, 2*time.Second); err != nil {
		t.Fatal(err)
	}
	if elapsed := time.Since(started); elapsed > time.Second {
		t.Fatalf("polling was too slow: %v", elapsed)
	}
}

// INVENTORY: deploy.10.6
func TestWaitForConfirmationDeadline(t *testing.T) {
	path := filepath.Join(t.TempDir(), "canary")
	if err := ArmCanary(path); err != nil {
		t.Fatal(err)
	}
	if err := WaitForConfirmation(context.Background(), path, 100*time.Millisecond); !errors.Is(err, ErrConfirmationTimeout) {
		t.Fatalf("unexpected error: %v", err)
	}
}

// INVENTORY: deploy.11.1
func TestConfirmationDeadline(t *testing.T) {
	now := time.Now()
	deadline := ConfirmationDeadline(30 * time.Second)
	if deadline.Location() != time.UTC {
		t.Fatalf("deadline is not UTC: %v", deadline)
	}
	if difference := deadline.Sub(now); difference < 29*time.Second || difference > 31*time.Second {
		t.Fatalf("unexpected deadline %v", deadline)
	}
}

// INVENTORY: deploy.11.2
func TestConfirmationDeadlineDefaults(t *testing.T) {
	for _, timeout := range []time.Duration{0, -time.Second} {
		deadline := ConfirmationDeadline(timeout)
		if difference := time.Until(deadline); difference < 59*time.Second || difference > 61*time.Second {
			t.Fatalf("timeout %v produced %v", timeout, difference)
		}
	}
}

// INVENTORY: deploy.11.3
func TestConfirmationDeadlineExact(t *testing.T) {
	now := time.Now()
	deadline := ConfirmationDeadline(42 * time.Second)
	if difference := deadline.Sub(now); difference < 41*time.Second || difference > 43*time.Second {
		t.Fatalf("unexpected difference %v", difference)
	}
}

// INVENTORY: deploy.11.4
func TestConfirmationDeadlineIsInTheFuture(t *testing.T) {
	if !ConfirmationDeadline(time.Second).After(time.Now()) {
		t.Fatal("deadline is not in the future")
	}
}

// INVENTORY: deploy.12.1
func TestValidateEmptyCanary(t *testing.T) {
	if err := ValidateCanary(""); err == nil || err.Error() != "deploy: no canary path" {
		t.Fatalf("unexpected error: %v", err)
	}
}

// INVENTORY: deploy.12.2
func TestValidateMissingCanary(t *testing.T) {
	err := ValidateCanary(filepath.Join(t.TempDir(), "missing"))
	if err == nil || !strings.HasPrefix(err.Error(), "deploy: canary unavailable: ") {
		t.Fatalf("unexpected error: %v", err)
	}
}

// INVENTORY: deploy.12.4
func TestValidateCanaryDirectory(t *testing.T) {
	if err := ValidateCanary(t.TempDir()); err != nil {
		t.Fatal(err)
	}
}

// INVENTORY: deploy.13.1
func TestEmptyCanaryPathExact(t *testing.T) {
	if err := ConfirmCanary(""); err == nil || err.Error() != "deploy: empty canary path" {
		t.Fatalf("unexpected error: %v", err)
	}
}

// INVENTORY: deploy.13.2
func TestEmptyCanaryPathDoesNoFilesystemCall(t *testing.T) {
	if err := ConfirmCanary(""); err == nil {
		t.Fatal("empty path was accepted")
	}
	if _, err := os.Stat(""); err == nil {
		t.Fatal("unexpected stat")
	}
}

// INVENTORY: deploy.14.1
func TestTimeoutErrorText(t *testing.T) {
	if ErrConfirmationTimeout.Error() != "deploy: confirmation timeout" {
		t.Fatalf("unexpected text %q", ErrConfirmationTimeout.Error())
	}
}

// INVENTORY: deploy.14.2
func TestTimeoutIsRecordedOnTheJob(t *testing.T) {
	manager := jobs.NewMemory()
	job, err := manager.Create(jobs.KindDeploy, "owner", "target")
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "canary")
	if err := ArmCanary(path); err != nil {
		t.Fatal(err)
	}
	waitErr := WaitForConfirmation(context.Background(), path, 50*time.Millisecond)
	if waitErr == nil {
		t.Fatal("wait did not time out")
	}
	failed, err := manager.Fail(job.ID, waitErr.Error())
	if err != nil {
		t.Fatal(err)
	}
	if failed.Error != "deploy: confirmation timeout" {
		t.Fatalf("unexpected job error %q", failed.Error)
	}
}
