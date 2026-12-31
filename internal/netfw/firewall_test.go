package netfw

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/ojuny-project/nix-connect/internal/remote"
)

type recordingRunner struct {
	calls []string
	fail  func(call string) error
}

func (r *recordingRunner) Run(_ context.Context, _ string, _ []string, name string, args ...string) (string, error) {
	call := name + " " + strings.Join(args, " ")
	r.calls = append(r.calls, call)
	if r.fail != nil {
		if err := r.fail(call); err != nil {
			return "", err
		}
	}
	if strings.Contains(call, "iptables -w -n -L nixos-fw") {
		return "", nil
	}
	return "", nil
}

// INVENTORY: netfw.1.1
func TestIPTablesSourceScopedRules(t *testing.T) {
	runner := &recordingRunner{}
	manager := &Manager{Runner: runner, Backend: BackendIPTables}
	if err := manager.Apply(context.Background(), "192.168.2.50"); err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(runner.calls, "\n")
	for _, expected := range []string{
		"iptables -w -N NIXCONNECT_SESSION",
		"NIXCONNECT_SESSION -i lo",
		"-s 192.168.2.50 -p tcp",
		"-s 192.168.2.50 -p udp",
		"-j DROP",
		"-I INPUT 1 -w -p tcp -m multiport --dports 47984,47989,48010,47990",
		"-I INPUT 1 -w -p udp -m multiport --dports 47998,47999,48000,48002,48010",
	} {
		if !strings.Contains(joined, expected) {
			t.Fatalf("missing %q in:\n%s", expected, joined)
		}
	}
	if !manager.Active() || manager.Peer() != "192.168.2.50" {
		t.Fatal("manager state not recorded")
	}
	runner.calls = nil
	if err := manager.Remove(context.Background()); err != nil {
		t.Fatal(err)
	}
	joined = strings.Join(runner.calls, "\n")
	if !strings.Contains(joined, "-D INPUT") || !strings.Contains(joined, "-X NIXCONNECT_SESSION") {
		t.Fatalf("remove did not delete rules:\n%s", joined)
	}
	if manager.Active() {
		t.Fatal("manager still active")
	}
}

// INVENTORY: netfw.1.2
func TestIPv6UsesIP6Tables(t *testing.T) {
	runner := &recordingRunner{}
	manager := &Manager{Runner: runner, Backend: BackendIPTables}
	if err := manager.Apply(context.Background(), "fd00::5"); err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(runner.calls, "\n")
	if !strings.Contains(joined, "ip6tables -w -N NIXCONNECT_SESSION") {
		t.Fatalf("ip6tables not used:\n%s", joined)
	}
	if !strings.Contains(joined, "-s fd00::5 -p tcp") {
		t.Fatalf("peer not scoped:\n%s", joined)
	}
}

// INVENTORY: netfw.1.3
func TestRollbackOnFailure(t *testing.T) {
	runner := &recordingRunner{fail: func(call string) error {
		if strings.Contains(call, "-I INPUT 1") && strings.Contains(call, "tcp") {
			return errors.New("boom")
		}
		return nil
	}}
	manager := &Manager{Runner: runner, Backend: BackendIPTables}
	if err := manager.Apply(context.Background(), "192.168.2.50"); err == nil {
		t.Fatal("expected apply failure")
	}
	if manager.Active() {
		t.Fatal("manager active after failure")
	}
	joined := strings.Join(runner.calls, "\n")
	if !strings.Contains(joined, "-X NIXCONNECT_SESSION") {
		t.Fatalf("no rollback cleanup:\n%s", joined)
	}
}

// INVENTORY: netfw.1.4
func TestNFTablesRules(t *testing.T) {
	runner := &recordingRunner{}
	manager := &Manager{Runner: runner, Backend: BackendNFTables}
	if err := manager.Apply(context.Background(), "192.168.2.50"); err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(runner.calls, "\n")
	for _, expected := range []string{
		"nft add table inet nixconnect_session",
		"nixconnect_session input ip saddr 192.168.2.50 tcp dport { " + strings.Join(ints(remote.StreamTCP), ",") + " } accept",
		"nixconnect_session input tcp dport { " + strings.Join(ints(remote.TCPPorts), ",") + " } drop",
	} {
		if !strings.Contains(joined, expected) {
			t.Fatalf("missing %q in:\n%s", expected, joined)
		}
	}
}

func ints(values []int) []string {
	result := make([]string, len(values))
	for index, value := range values {
		result[index] = itoa(value)
	}
	return result
}

func itoa(value int) string {
	if value == 0 {
		return "0"
	}
	digits := ""
	for value > 0 {
		digits = string(rune('0'+value%10)) + digits
		value /= 10
	}
	return digits
}
