package deploy

import (
	"context"
	"os/exec"
	"syscall"
	"testing"
)

func TestSignalDeathIsClassified(t *testing.T) {
	if _, err := exec.LookPath("sh"); err != nil {
		t.Skip("sh is not available")
	}
	output, err := (ExecRunner{}).Run(context.Background(), "", nil, "sh", "-c", "kill -TERM $$")
	if err == nil {
		t.Fatal("expected the command to fail")
	}
	signal, ok := SignalOf(err)
	if !ok {
		t.Fatalf("error %v (%q) was not classified as a signal death", err, output)
	}
	if signal != syscall.SIGTERM {
		t.Fatalf("signal is %v, want %v", signal, syscall.SIGTERM)
	}
}

func TestOrdinaryFailureIsNotASignalDeath(t *testing.T) {
	if _, err := exec.LookPath("sh"); err != nil {
		t.Skip("sh is not available")
	}
	_, err := (ExecRunner{}).Run(context.Background(), "", nil, "sh", "-c", "exit 1")
	if err == nil {
		t.Fatal("expected the command to fail")
	}
	if _, ok := SignalOf(err); ok {
		t.Fatalf("ordinary failure %v was classified as a signal death", err)
	}
}
