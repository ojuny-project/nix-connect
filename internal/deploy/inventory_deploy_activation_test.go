package deploy

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// INVENTORY: deploy.15.1
func TestActivationTempDirectoryMode(t *testing.T) {
	directory := filepath.Join(t.TempDir(), "act")
	if _, err := (&Activation{Runner: &fakeRunner{}}).Start(context.Background(), ActivationSpec{
		Command: "activate-rs",
		TempDir: directory,
	}); err != nil {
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

// INVENTORY: deploy.15.4
func TestActivationFailureReturnsTheCanary(t *testing.T) {
	runner := &fakeRunner{errs: map[string]error{"activate-rs ": errors.New("boom")}}
	canary, err := (&Activation{Runner: runner}).Start(context.Background(), ActivationSpec{
		Command: "activate-rs",
		Closure: "/nix/store/abc-system",
		TempDir: t.TempDir(),
	})
	if err == nil {
		t.Fatal("activation succeeded")
	}
	if canary == "" || !strings.Contains(canary, "deploy-rs-canary-abc") {
		t.Fatalf("unexpected canary %q", canary)
	}
}

// INVENTORY: deploy.15.5
func TestActivationUsesTransientUnit(t *testing.T) {
	runner := &fakeRunner{}
	activation := &Activation{Runner: runner, SystemdRun: "systemd-run"}
	if _, err := activation.Start(context.Background(), ActivationSpec{
		Command: "activate-rs",
		TempDir: t.TempDir(),
	}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(runner.calls[0], "--collect") {
		t.Fatalf("unexpected call %q", runner.calls[0])
	}
	if strings.HasPrefix(runner.calls[0], "activate-rs") {
		t.Fatal("the command was executed directly")
	}
}

// INVENTORY: deploy.16.2
func TestMagicTimeoutUsesWholeSeconds(t *testing.T) {
	runner := &fakeRunner{}
	if _, err := (&Activation{Runner: runner}).Start(context.Background(), ActivationSpec{
		Command:       "activate-rs",
		TempDir:       t.TempDir(),
		MagicRollback: true,
		Timeout:       1500 * time.Millisecond,
	}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(runner.calls[0], "--confirm-timeout 1") {
		t.Fatalf("unexpected call %q", runner.calls[0])
	}
}

// INVENTORY: deploy.16.4
func TestMagicRollbackOffAddsNoArguments(t *testing.T) {
	runner := &fakeRunner{}
	if _, err := (&Activation{Runner: runner}).Start(context.Background(), ActivationSpec{
		Command:       "activate-rs",
		TempDir:       t.TempDir(),
		MagicRollback: false,
	}); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(runner.calls[0], "--magic-rollback") || strings.Contains(runner.calls[0], "--auto-rollback") {
		t.Fatalf("unexpected rollback flags %q", runner.calls[0])
	}
}

// INVENTORY: deploy.16.5
func TestActivationCopiesCallerArguments(t *testing.T) {
	args := []string{"a"}
	runner := &fakeRunner{}
	if _, err := (&Activation{Runner: runner}).Start(context.Background(), ActivationSpec{
		Command:       "activate-rs",
		Args:          args,
		TempDir:       t.TempDir(),
		MagicRollback: true,
		Timeout:       time.Second,
	}); err != nil {
		t.Fatal(err)
	}
	if len(args) != 1 || args[0] != "a" {
		t.Fatalf("caller slice was mutated: %v", args)
	}
}

// INVENTORY: deploy.16.6
func TestMagicRollbackOffArmsNoCanary(t *testing.T) {
	directory := t.TempDir()
	if _, err := (&Activation{Runner: &fakeRunner{}}).Start(context.Background(), ActivationSpec{
		Command:       "activate-rs",
		Closure:       "/nix/store/abc-system",
		TempDir:       directory,
		MagicRollback: false,
	}); err != nil {
		t.Fatal(err)
	}
	matches, err := filepath.Glob(filepath.Join(directory, "deploy-rs-canary-*"))
	if err != nil {
		t.Fatal(err)
	}
	if len(matches) != 0 {
		t.Fatalf("canary was armed: %v", matches)
	}
}

// INVENTORY: deploy.17.1
func TestDefaultUnitName(t *testing.T) {
	runner := &fakeRunner{}
	if _, err := (&Activation{Runner: runner, SystemdRun: "systemd-run"}).Start(context.Background(), ActivationSpec{
		Command: "activate-rs",
		TempDir: "/tmp/act-123",
	}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(runner.calls[0], "--unit nixconnect-activate-act-123") {
		t.Fatalf("unexpected call %q", runner.calls[0])
	}
}

// INVENTORY: deploy.17.3
func TestUnitsDifferForDifferentTempDirs(t *testing.T) {
	runner := &fakeRunner{}
	activation := &Activation{Runner: runner, SystemdRun: "systemd-run"}
	for _, directory := range []string{"/tmp/one", "/tmp/two"} {
		if _, err := activation.Start(context.Background(), ActivationSpec{Command: "activate-rs", TempDir: directory}); err != nil {
			t.Fatal(err)
		}
	}
	if runner.calls[0] == runner.calls[1] {
		t.Fatal("unit names are equal")
	}
}

// INVENTORY: deploy.18.1
func TestSystemdRunFailureText(t *testing.T) {
	runner := &fakeRunner{
		outputs: map[string]string{"systemd-run --unit nixconnect-activate-act --collect --setenv=PATH=" + activationPathEnv + " -- activate-rs": "boom"},
		errs:    map[string]error{"systemd-run --unit nixconnect-activate-act --collect --setenv=PATH=" + activationPathEnv + " -- activate-rs": errors.New("exit 1")},
	}
	_, err := (&Activation{Runner: runner, SystemdRun: "systemd-run"}).Start(context.Background(), ActivationSpec{
		Command: "activate-rs",
		TempDir: "/tmp/act",
	})
	if err == nil || !strings.HasPrefix(err.Error(), "deploy: start activation: ") || !strings.HasSuffix(err.Error(), "boom") {
		t.Fatalf("unexpected error: %v", err)
	}
}

// INVENTORY: deploy.18.2
func TestDirectActivationFailureText(t *testing.T) {
	runner := &fakeRunner{
		outputs: map[string]string{"activate-rs ": "boom"},
		errs:    map[string]error{"activate-rs ": errors.New("exit 1")},
	}
	_, err := (&Activation{Runner: runner}).Start(context.Background(), ActivationSpec{
		Command: "activate-rs",
		TempDir: t.TempDir(),
	})
	if err == nil || err.Error() != "deploy: activation: exit 1: boom" {
		t.Fatalf("unexpected error: %v", err)
	}
}

// INVENTORY: deploy.18.3
func TestFailureCanaryIsAlwaysReturned(t *testing.T) {
	runner := &fakeRunner{errs: map[string]error{"activate-rs ": errors.New("boom")}}
	canary, err := (&Activation{Runner: runner}).Start(context.Background(), ActivationSpec{
		Command: "activate-rs",
		Closure: "/nix/store/abc-system",
		TempDir: t.TempDir(),
	})
	if err == nil || canary == "" {
		t.Fatalf("unexpected result %q %v", canary, err)
	}
}

// INVENTORY: deploy.18.4
func TestEmptyActivationCommandReachesTheRunner(t *testing.T) {
	runner := &fakeRunner{
		outputs: map[string]string{" ": "boom"},
		errs:    map[string]error{" ": errors.New("exec: no command")},
	}
	if _, err := (&Activation{Runner: runner}).Start(context.Background(), ActivationSpec{TempDir: t.TempDir()}); err == nil {
		t.Fatal("empty command did not fail through the runner")
	}
	if len(runner.calls) == 0 {
		t.Fatal("runner was not called")
	}
}

// INVENTORY: deploy.14.3
func TestTimeoutIsDistinguishable(t *testing.T) {
	wrapped := errors.Join(errors.New("outer"), ErrConfirmationTimeout)
	if !errors.Is(wrapped, ErrConfirmationTimeout) {
		t.Fatal("errors.Is does not match ErrConfirmationTimeout")
	}
}

// INVENTORY: deploy.26.1
func TestRunnerWorkingDirectory(t *testing.T) {
	directory := t.TempDir()
	output, err := (ExecRunner{}).Run(context.Background(), directory, nil, "pwd")
	if err != nil {
		t.Fatal(err)
	}
	if output != directory {
		t.Fatalf("unexpected output %q", output)
	}
}

// INVENTORY: deploy.26.2
func TestRunnerEnvironment(t *testing.T) {
	output, err := (ExecRunner{}).Run(context.Background(), "", []string{"FOO=bar"}, "sh", "-c", "echo $FOO")
	if err != nil {
		t.Fatal(err)
	}
	if output != "bar" {
		t.Fatalf("unexpected output %q", output)
	}
}

// INVENTORY: deploy.26.3
func TestRunnerCombinesStreams(t *testing.T) {
	output, err := (ExecRunner{}).Run(context.Background(), "", nil, "sh", "-c", "echo out; echo err 1>&2")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(output, "out") || !strings.Contains(output, "err") {
		t.Fatalf("streams were not combined: %q", output)
	}
	if strings.TrimSpace(output) != output {
		t.Fatalf("output is not trimmed: %q", output)
	}
}

// INVENTORY: deploy.26.5
func TestRunnerInheritsEnvironment(t *testing.T) {
	output, err := (ExecRunner{}).Run(context.Background(), "", nil, "sh", "-c", "echo $PATH")
	if err != nil {
		t.Fatal(err)
	}
	if output == "" {
		t.Fatal("PATH was not inherited")
	}
}

// INVENTORY: deploy.26.6
func TestRunnerContextCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	started := time.Now()
	_, err := (ExecRunner{}).Run(ctx, "", nil, "sh", "-c", "sleep 5")
	if err == nil {
		t.Fatal("cancelled command returned no error")
	}
	if elapsed := time.Since(started); elapsed > time.Second {
		t.Fatalf("cancellation took %v", elapsed)
	}
}

// INVENTORY: deploy.26.4
func TestRunnerNonZeroExit(t *testing.T) {
	output, err := (ExecRunner{}).Run(context.Background(), "", nil, "sh", "-c", "echo boom; exit 3")
	if err == nil {
		t.Fatal("non-zero exit returned no error")
	}
	if output != "boom" {
		t.Fatalf("unexpected output %q", output)
	}
}
