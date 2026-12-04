package consent

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"
)

type fakeRunner struct {
	results map[string]Result
}

func (f fakeRunner) Run(ctx context.Context, name string, args []string, stdin io.Reader) (Result, error) {
	key := name + " " + strings.Join(args, " ")
	if result, ok := f.results[key]; ok {
		return result, nil
	}
	return Result{ExitCode: 1}, nil
}

// INVENTORY: consent.3.1
// INVENTORY: consent.3.2
func TestPasswordlessSudo(t *testing.T) {
	gate := &Gate{Service: "nixconnect", Sudo: "sudo", Runner: fakeRunner{results: map[string]Result{
		"runuser -u nixos -- sudo -n true": {ExitCode: 0},
	}}}
	ok, err := gate.Authorize(context.Background(), "nixos", "")
	if err != nil {
		t.Fatal(err)
	}
	if !ok {
		t.Fatal("expected passwordless authorization")
	}
}

// INVENTORY: daemon.12.3
func TestConfiguredSudoPathIsUsed(t *testing.T) {
	gate := &Gate{Service: "nixconnect", Sudo: "/run/wrappers/bin/sudo", Runner: fakeRunner{results: map[string]Result{
		"runuser -u nixos -- /run/wrappers/bin/sudo -n true": {ExitCode: 0},
	}}}
	ok, err := gate.Authorize(context.Background(), "nixos", "")
	if err != nil {
		t.Fatal(err)
	}
	if !ok {
		t.Fatal("the configured sudo path was not used")
	}
}

// INVENTORY: consent.6.1
// INVENTORY: consent.7.1
// INVENTORY: consent.7.3
func TestRequiresWheelAndPAM(t *testing.T) {
	gate := &Gate{Service: "nixconnect", Sudo: "sudo", Runner: fakeRunner{results: map[string]Result{
		"runuser -u alice -- sudo -n true":        {ExitCode: 1},
		"id -nG alice":                            {ExitCode: 0, Output: "alice wheel\n"},
		"pamtester nixconnect alice authenticate": {ExitCode: 0},
	}}}
	ok, err := gate.Authorize(context.Background(), "alice", "secret")
	if err != nil {
		t.Fatal(err)
	}
	if !ok {
		t.Fatal("expected PAM authorization")
	}
}

// INVENTORY: limitations.19.1
func TestRejectsNonWheel(t *testing.T) {
	gate := &Gate{Service: "nixconnect", Sudo: "sudo", Runner: fakeRunner{results: map[string]Result{
		"runuser -u bob -- sudo -n true": {ExitCode: 1},
		"id -nG bob":                     {ExitCode: 0, Output: "bob users\n"},
	}}}
	ok, err := gate.Authorize(context.Background(), "bob", "secret")
	if err != nil {
		t.Fatal(err)
	}
	if ok {
		t.Fatal("non-wheel account was authorized")
	}
}

// INVENTORY: consent.2.1
func TestInvalidAccountName(t *testing.T) {
	gate := &Gate{Service: "nixconnect", Sudo: "sudo", Runner: fakeRunner{}}
	ok, err := gate.Authorize(context.Background(), "bad name", "secret")
	if err != nil || ok {
		t.Fatalf("invalid account was accepted: %v %v", ok, err)
	}
}

// INVENTORY: consent.5.1
// INVENTORY: consent.5.3
func TestEmptyPasswordWithoutNOPASSWD(t *testing.T) {
	gate := &Gate{Service: "nixconnect", Sudo: "sudo", Runner: fakeRunner{results: map[string]Result{
		"runuser -u alice -- sudo -n true": {ExitCode: 1},
	}}}
	ok, err := gate.Authorize(context.Background(), "alice", "")
	if err != nil || ok {
		t.Fatalf("empty password was accepted: %v %v", ok, err)
	}
}

// INVENTORY: consent.7.4
func TestPAMFailure(t *testing.T) {
	gate := &Gate{Service: "nixconnect", Sudo: "sudo", Runner: fakeRunner{results: map[string]Result{
		"runuser -u alice -- sudo -n true":        {ExitCode: 1},
		"id -nG alice":                            {ExitCode: 0, Output: "alice wheel\n"},
		"pamtester nixconnect alice authenticate": {ExitCode: 1},
	}}}
	ok, err := gate.Authorize(context.Background(), "alice", "wrong")
	if err != nil {
		t.Fatal(err)
	}
	if ok {
		t.Fatal("failed PAM authentication was accepted")
	}
}

type failingRunner struct{}

func (failingRunner) Run(_ context.Context, name string, args []string, stdin io.Reader) (Result, error) {
	if name == "id" {
		return Result{ExitCode: 0, Output: "alice wheel\n"}, nil
	}
	if name == "pamtester" {
		return Result{}, errors.New("pam failed")
	}
	return Result{ExitCode: 1}, nil
}

// INVENTORY: consent.7.5
func TestRunnerErrorPropagates(t *testing.T) {
	gate := &Gate{Service: "nixconnect", Sudo: "sudo", Runner: failingRunner{}}
	if _, err := gate.Authorize(context.Background(), "alice", "secret"); err == nil || err.Error() != "pam failed" {
		t.Fatalf("unexpected error: %v", err)
	}
}
