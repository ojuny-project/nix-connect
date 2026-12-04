package consent

import (
	"context"
	"io"
	"strings"
	"sync"
	"testing"
	"time"
)

type recordedCall struct {
	context context.Context
	name    string
	args    []string
	stdin   string
}

type recordingRunner struct {
	mutex   sync.Mutex
	calls   []recordedCall
	handler func(name string, args []string, stdin string) (Result, error)
}

func (r *recordingRunner) Run(ctx context.Context, name string, args []string, stdin io.Reader) (Result, error) {
	content := ""
	if stdin != nil {
		data, err := io.ReadAll(stdin)
		if err != nil {
			return Result{}, err
		}
		content = string(data)
	}
	r.mutex.Lock()
	r.calls = append(r.calls, recordedCall{context: ctx, name: name, args: args, stdin: content})
	r.mutex.Unlock()
	if r.handler != nil {
		return r.handler(name, args, content)
	}
	return Result{ExitCode: 1}, nil
}

func (r *recordingRunner) snapshot() []recordedCall {
	r.mutex.Lock()
	defer r.mutex.Unlock()
	return append([]recordedCall(nil), r.calls...)
}

func authorizingRunner() *recordingRunner {
	return &recordingRunner{handler: func(name string, args []string, stdin string) (Result, error) {
		switch name {
		case "id":
			return Result{ExitCode: 0, Output: "alice wheel\n"}, nil
		case "pamtester":
			return Result{ExitCode: 0}, nil
		default:
			return Result{ExitCode: 1}, nil
		}
	}}
}

// INVENTORY: consent.1.1
func TestAccountPatternAcceptsValidNames(t *testing.T) {
	for _, account := range []string{"nixos", "user.name", "a-b_c", "1user"} {
		if !accountPattern.MatchString(account) {
			t.Fatalf("valid account %q was rejected", account)
		}
	}
}

// INVENTORY: consent.1.2
func TestAccountPatternRejectsInvalidNames(t *testing.T) {
	for _, account := range []string{"", "-x", ".x", "a/b", "a b", "a@b"} {
		if accountPattern.MatchString(account) {
			t.Fatalf("invalid account %q was accepted", account)
		}
	}
}

// INVENTORY: consent.1.3
func TestAccountPatternAcceptsEmbeddedPunctuation(t *testing.T) {
	if !accountPattern.MatchString("a-b.c_d") {
		t.Fatal("embedded punctuation was rejected")
	}
}

// INVENTORY: consent.1.4
func TestInvalidAccountNeverReachesTheRunner(t *testing.T) {
	runner := authorizingRunner()
	gate := &Gate{Service: "nixconnect", Sudo: "sudo", Runner: runner}
	ok, err := gate.Authorize(context.Background(), "a/b", "pw")
	if err != nil || ok {
		t.Fatalf("unexpected result: %v %v", ok, err)
	}
	if calls := runner.snapshot(); len(calls) != 0 {
		t.Fatalf("runner was called: %+v", calls)
	}
}

// INVENTORY: consent.2.2
func TestValidPasswordDoesNotHelpAnInvalidAccount(t *testing.T) {
	gate := &Gate{Service: "nixconnect", Sudo: "sudo", Runner: authorizingRunner()}
	ok, err := gate.Authorize(context.Background(), "-bad", "pw")
	if err != nil || ok {
		t.Fatalf("invalid account was authorized: %v %v", ok, err)
	}
}

// INVENTORY: consent.2.3
func TestInvalidNameAndWrongPasswordLookTheSame(t *testing.T) {
	gate := &Gate{Service: "nixconnect", Sudo: "sudo", Runner: &recordingRunner{}}
	invalidName, invalidError := gate.Authorize(context.Background(), "-bad", "pw")
	wrongPassword, passwordError := gate.Authorize(context.Background(), "alice", "pw")
	if invalidName != wrongPassword || invalidName {
		t.Fatalf("results differ: %v %v", invalidName, wrongPassword)
	}
	if invalidError != nil || passwordError != nil {
		t.Fatalf("errors differ: %v %v", invalidError, passwordError)
	}
}

// INVENTORY: consent.3.3
func TestFailedProbeFallsThroughToPassword(t *testing.T) {
	gate := &Gate{Service: "nixconnect", Sudo: "sudo", Runner: authorizingRunner()}
	ok, err := gate.Authorize(context.Background(), "alice", "secret")
	if err != nil || !ok {
		t.Fatalf("password path was not used: %v %v", ok, err)
	}
}

// INVENTORY: consent.3.4
func TestProbeRunnerErrorFallsThrough(t *testing.T) {
	runner := &recordingRunner{handler: func(name string, args []string, stdin string) (Result, error) {
		if name == "runuser" {
			return Result{}, io.ErrUnexpectedEOF
		}
		if name == "id" {
			return Result{ExitCode: 0, Output: "alice wheel"}, nil
		}
		return Result{ExitCode: 0}, nil
	}}
	gate := &Gate{Service: "nixconnect", Sudo: "sudo", Runner: runner}
	ok, err := gate.Authorize(context.Background(), "alice", "secret")
	if err != nil || !ok {
		t.Fatalf("probe error was not ignored: %v %v", ok, err)
	}
}

// INVENTORY: consent.4.1
func TestProbePassesTheAccountAsAnArgument(t *testing.T) {
	runner := authorizingRunner()
	gate := &Gate{Service: "nixconnect", Sudo: "sudo", Runner: runner}
	if _, err := gate.Authorize(context.Background(), "nixos", ""); err != nil {
		t.Fatal(err)
	}
	calls := runner.snapshot()
	if len(calls) == 0 || calls[0].name != "runuser" {
		t.Fatalf("unexpected calls: %+v", calls)
	}
	want := []string{"-u", "nixos", "--", "sudo", "-n", "true"}
	if len(calls[0].args) != len(want) {
		t.Fatalf("unexpected arguments: %v", calls[0].args)
	}
	for index, argument := range want {
		if calls[0].args[index] != argument {
			t.Fatalf("argument %d is %q, want %q", index, calls[0].args[index], argument)
		}
	}
	if calls[0].name == "sh" || calls[0].name == "bash" {
		t.Fatal("the probe used a shell")
	}
}

// INVENTORY: consent.4.2
func TestProbeHasNoStdin(t *testing.T) {
	runner := authorizingRunner()
	gate := &Gate{Service: "nixconnect", Sudo: "sudo", Runner: runner}
	if _, err := gate.Authorize(context.Background(), "nixos", ""); err != nil {
		t.Fatal(err)
	}
	calls := runner.snapshot()
	if len(calls) == 0 || calls[0].stdin != "" {
		t.Fatalf("unexpected probe stdin %q", calls[0].stdin)
	}
}

// INVENTORY: consent.4.3
func TestProbeUsesTheNonInteractiveFlag(t *testing.T) {
	runner := authorizingRunner()
	gate := &Gate{Service: "nixconnect", Sudo: "sudo", Runner: runner}
	if _, err := gate.Authorize(context.Background(), "nixos", ""); err != nil {
		t.Fatal(err)
	}
	calls := runner.snapshot()
	if len(calls) == 0 {
		t.Fatal("no probe call")
	}
	found := false
	for _, argument := range calls[0].args {
		if argument == "-n" {
			found = true
		}
	}
	if !found {
		t.Fatalf("no -n in %v", calls[0].args)
	}
}

type contextKey struct{}

// INVENTORY: consent.4.4
func TestProbeUsesTheRequestContext(t *testing.T) {
	runner := authorizingRunner()
	gate := &Gate{Service: "nixconnect", Sudo: "sudo", Runner: runner}
	ctx := context.WithValue(context.Background(), contextKey{}, "marker")
	if _, err := gate.Authorize(ctx, "nixos", ""); err != nil {
		t.Fatal(err)
	}
	calls := runner.snapshot()
	if len(calls) == 0 || calls[0].context.Value(contextKey{}) != "marker" {
		t.Fatal("the probe did not receive the request context")
	}
}

// INVENTORY: consent.5.2
func TestEmptyPasswordSkipsPAM(t *testing.T) {
	runner := authorizingRunner()
	gate := &Gate{Service: "nixconnect", Sudo: "sudo", Runner: runner}
	if ok, err := gate.Authorize(context.Background(), "alice", ""); err != nil || ok {
		t.Fatalf("unexpected result: %v %v", ok, err)
	}
	for _, call := range runner.snapshot() {
		if call.name == "pamtester" {
			t.Fatal("pamtester was called for an empty password")
		}
	}
}

// INVENTORY: consent.5.4
func TestWhitespacePasswordReachesPAM(t *testing.T) {
	runner := authorizingRunner()
	gate := &Gate{Service: "nixconnect", Sudo: "sudo", Runner: runner}
	ok, err := gate.Authorize(context.Background(), "alice", " ")
	if err != nil || !ok {
		t.Fatalf("unexpected result: %v %v", ok, err)
	}
	found := false
	for _, call := range runner.snapshot() {
		if call.name == "pamtester" {
			found = true
		}
	}
	if !found {
		t.Fatal("whitespace password did not reach PAM")
	}
}

// INVENTORY: consent.6.2
func TestNonWheelAccountSkipsPAM(t *testing.T) {
	runner := &recordingRunner{handler: func(name string, args []string, stdin string) (Result, error) {
		if name == "id" {
			return Result{ExitCode: 0, Output: "users wheelbase"}, nil
		}
		if name == "pamtester" {
			return Result{ExitCode: 0}, nil
		}
		return Result{ExitCode: 1}, nil
	}}
	gate := &Gate{Service: "nixconnect", Sudo: "sudo", Runner: runner}
	ok, err := gate.Authorize(context.Background(), "alice", "pw")
	if err != nil || ok {
		t.Fatalf("non-wheel account was authorized: %v %v", ok, err)
	}
	for _, call := range runner.snapshot() {
		if call.name == "pamtester" {
			t.Fatal("pamtester was called for a non-wheel account")
		}
	}
}

// INVENTORY: consent.6.3
func TestFailingIDReturnsFalse(t *testing.T) {
	runner := &recordingRunner{handler: func(name string, args []string, stdin string) (Result, error) {
		if name == "runuser" {
			return Result{ExitCode: 1}, nil
		}
		if name == "id" {
			return Result{ExitCode: 1}, nil
		}
		return Result{ExitCode: 0}, nil
	}}
	gate := &Gate{Service: "nixconnect", Sudo: "sudo", Runner: runner}
	ok, err := gate.Authorize(context.Background(), "alice", "pw")
	if err != nil || ok {
		t.Fatalf("unexpected result: %v %v", ok, err)
	}
}

// INVENTORY: consent.6.4
func TestWheelbaseIsNotWheel(t *testing.T) {
	runner := &recordingRunner{handler: func(name string, args []string, stdin string) (Result, error) {
		if name == "runuser" {
			return Result{ExitCode: 1}, nil
		}
		if name == "id" {
			return Result{ExitCode: 0, Output: "wheelbase"}, nil
		}
		return Result{ExitCode: 0}, nil
	}}
	gate := &Gate{Service: "nixconnect", Sudo: "sudo", Runner: runner}
	ok, err := gate.Authorize(context.Background(), "alice", "pw")
	if err != nil || ok {
		t.Fatalf("wheelbase was treated as wheel: %v %v", ok, err)
	}
}

// INVENTORY: consent.6.5
func TestWheelCheckRunsBeforePAM(t *testing.T) {
	runner := authorizingRunner()
	gate := &Gate{Service: "nixconnect", Sudo: "sudo", Runner: runner}
	if _, err := gate.Authorize(context.Background(), "alice", "pw"); err != nil {
		t.Fatal(err)
	}
	calls := runner.snapshot()
	idIndex := -1
	pamIndex := -1
	for index, call := range calls {
		if call.name == "id" {
			idIndex = index
		}
		if call.name == "pamtester" {
			pamIndex = index
		}
	}
	if idIndex < 0 || pamIndex < 0 || idIndex > pamIndex {
		t.Fatalf("unexpected call order: %+v", calls)
	}
}

// INVENTORY: consent.7.2
func TestPAMReceivesThePasswordWithANewline(t *testing.T) {
	runner := authorizingRunner()
	gate := &Gate{Service: "nixconnect", Sudo: "sudo", Runner: runner}
	if _, err := gate.Authorize(context.Background(), "alice", "pw"); err != nil {
		t.Fatal(err)
	}
	for _, call := range runner.snapshot() {
		if call.name == "pamtester" {
			if call.stdin != "pw\n" {
				t.Fatalf("unexpected stdin %q", call.stdin)
			}
			return
		}
	}
	t.Fatal("pamtester was not called")
}

// INVENTORY: consent.8.1
func TestEmptyServiceDefaultsToNixconnect(t *testing.T) {
	runner := authorizingRunner()
	gate := &Gate{Service: "", Sudo: "sudo", Runner: runner}
	if _, err := gate.Authorize(context.Background(), "alice", "pw"); err != nil {
		t.Fatal(err)
	}
	for _, call := range runner.snapshot() {
		if call.name == "pamtester" {
			if len(call.args) < 1 || call.args[0] != "nixconnect" {
				t.Fatalf("unexpected service %v", call.args)
			}
			return
		}
	}
	t.Fatal("pamtester was not called")
}

// INVENTORY: consent.8.2
func TestCustomServiceReachesPAM(t *testing.T) {
	runner := authorizingRunner()
	gate := &Gate{Service: "custom-pam", Sudo: "sudo", Runner: runner}
	if _, err := gate.Authorize(context.Background(), "alice", "pw"); err != nil {
		t.Fatal(err)
	}
	for _, call := range runner.snapshot() {
		if call.name == "pamtester" {
			if len(call.args) < 1 || call.args[0] != "custom-pam" {
				t.Fatalf("unexpected service %v", call.args)
			}
			return
		}
	}
	t.Fatal("pamtester was not called")
}

// INVENTORY: consent.8.3
func TestServiceNameIsNotValidated(t *testing.T) {
	runner := authorizingRunner()
	gate := &Gate{Service: "a b", Sudo: "sudo", Runner: runner}
	if _, err := gate.Authorize(context.Background(), "alice", "pw"); err != nil {
		t.Fatal(err)
	}
	for _, call := range runner.snapshot() {
		if call.name == "pamtester" {
			if len(call.args) < 1 || call.args[0] != "a b" {
				t.Fatalf("service was altered: %v", call.args)
			}
			return
		}
	}
	t.Fatal("pamtester was not called")
}

// INVENTORY: consent.8.4
func TestMissingPAMServiceReturnsFalse(t *testing.T) {
	runner := &recordingRunner{handler: func(name string, args []string, stdin string) (Result, error) {
		if name == "id" {
			return Result{ExitCode: 0, Output: "alice wheel"}, nil
		}
		return Result{ExitCode: 1}, nil
	}}
	gate := &Gate{Service: "missing-service", Sudo: "sudo", Runner: runner}
	ok, err := gate.Authorize(context.Background(), "alice", "pw")
	if err != nil || ok {
		t.Fatalf("unexpected result: %v %v", ok, err)
	}
}

// INVENTORY: consent.9.1
func TestExecRunnerReturnsCombinedOutput(t *testing.T) {
	result, err := (ExecRunner{}).Run(context.Background(), "/bin/sh", []string{"-c", "echo out; echo err 1>&2; exit 0"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if result.ExitCode != 0 {
		t.Fatalf("unexpected exit code %d", result.ExitCode)
	}
	if !strings.Contains(result.Output, "out") || !strings.Contains(result.Output, "err") {
		t.Fatalf("stderr or stdout was lost: %q", result.Output)
	}
}

// INVENTORY: consent.9.2
func TestExecRunnerReturnsNonZeroExitWithoutAnError(t *testing.T) {
	result, err := (ExecRunner{}).Run(context.Background(), "/bin/sh", []string{"-c", "exit 3"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if result.ExitCode != 3 {
		t.Fatalf("unexpected exit code %d", result.ExitCode)
	}
}

// INVENTORY: consent.9.3
func TestExecRunnerStartFailureReturnsMinusOne(t *testing.T) {
	result, err := (ExecRunner{}).Run(context.Background(), "/nonexistent/binary", nil, nil)
	if err == nil {
		t.Fatal("missing binary did not return an error")
	}
	if result.ExitCode != -1 {
		t.Fatalf("unexpected exit code %d", result.ExitCode)
	}
}

// INVENTORY: consent.9.4
func TestExecRunnerCombinesBothStreams(t *testing.T) {
	result, err := (ExecRunner{}).Run(context.Background(), "/bin/sh", []string{"-c", "echo stdout; echo stderr 1>&2"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(result.Output, "stdout") || !strings.Contains(result.Output, "stderr") {
		t.Fatalf("streams were not combined: %q", result.Output)
	}
}

// INVENTORY: consent.9.5
func TestExecRunnerForwardsStdinOnlyWhenProvided(t *testing.T) {
	result, err := (ExecRunner{}).Run(context.Background(), "/bin/sh", []string{"-c", "cat"}, strings.NewReader("payload"))
	if err != nil {
		t.Fatal(err)
	}
	if result.Output != "payload" {
		t.Fatalf("stdin was not forwarded: %q", result.Output)
	}
	result, err = (ExecRunner{}).Run(context.Background(), "/bin/sh", []string{"-c", "true"}, nil)
	if err != nil || result.ExitCode != 0 {
		t.Fatalf("nil stdin failed: %v %+v", err, result)
	}
}

// INVENTORY: consent.10.1
func TestEveryFailedAttemptCallsPAM(t *testing.T) {
	runner := &recordingRunner{handler: func(name string, args []string, stdin string) (Result, error) {
		if name == "id" {
			return Result{ExitCode: 0, Output: "alice wheel"}, nil
		}
		return Result{ExitCode: 1}, nil
	}}
	gate := &Gate{Service: "nixconnect", Sudo: "sudo", Runner: runner}
	for attempt := 0; attempt < 10; attempt++ {
		if ok, err := gate.Authorize(context.Background(), "alice", "wrong"); err != nil || ok {
			t.Fatalf("attempt %d: %v %v", attempt, ok, err)
		}
	}
	count := 0
	for _, call := range runner.snapshot() {
		if call.name == "pamtester" {
			count++
		}
	}
	if count != 10 {
		t.Fatalf("unexpected PAM call count %d", count)
	}
}

// INVENTORY: consent.10.2
func TestGateAppliesNoDelayOrLockout(t *testing.T) {
	runner := &recordingRunner{handler: func(name string, args []string, stdin string) (Result, error) {
		if name == "id" {
			return Result{ExitCode: 0, Output: "alice wheel"}, nil
		}
		return Result{ExitCode: 1}, nil
	}}
	gate := &Gate{Service: "nixconnect", Sudo: "sudo", Runner: runner}
	started := time.Now()
	for attempt := 0; attempt < 10; attempt++ {
		_, _ = gate.Authorize(context.Background(), "alice", "wrong")
	}
	if elapsed := time.Since(started); elapsed > time.Second {
		t.Fatalf("the gate delayed attempts: %v", elapsed)
	}
	if len(runner.snapshot()) < 20 {
		t.Fatalf("the gate skipped calls: %+v", runner.snapshot())
	}
}

// INVENTORY: consent.10.3
func TestTenFailuresMakeTenPAMCalls(t *testing.T) {
	runner := &recordingRunner{handler: func(name string, args []string, stdin string) (Result, error) {
		if name == "id" {
			return Result{ExitCode: 0, Output: "alice wheel"}, nil
		}
		return Result{ExitCode: 1}, nil
	}}
	gate := &Gate{Service: "nixconnect", Sudo: "sudo", Runner: runner}
	for attempt := 0; attempt < 10; attempt++ {
		_, _ = gate.Authorize(context.Background(), "alice", "wrong")
	}
	pamCalls := 0
	for _, call := range runner.snapshot() {
		if call.name == "pamtester" {
			pamCalls++
		}
	}
	if pamCalls != 10 {
		t.Fatalf("unexpected PAM call count %d", pamCalls)
	}
}

// INVENTORY: consent.10.4
func TestPAMLockoutComesFromTheRunner(t *testing.T) {
	attempts := 0
	runner := &recordingRunner{handler: func(name string, args []string, stdin string) (Result, error) {
		if name == "id" {
			return Result{ExitCode: 0, Output: "alice wheel"}, nil
		}
		attempts++
		if attempts >= 6 {
			return Result{ExitCode: 1}, nil
		}
		return Result{ExitCode: 0}, nil
	}}
	gate := &Gate{Service: "nixconnect", Sudo: "sudo", Runner: runner}
	for attempt := 0; attempt < 5; attempt++ {
		if ok, err := gate.Authorize(context.Background(), "alice", "pw"); err != nil || !ok {
			t.Fatalf("attempt %d was blocked by the gate: %v %v", attempt, ok, err)
		}
	}
	if ok, err := gate.Authorize(context.Background(), "alice", "pw"); err != nil || ok {
		t.Fatalf("the sixth attempt did not use the runner result: %v %v", ok, err)
	}
}
