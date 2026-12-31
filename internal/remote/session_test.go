package remote

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// INVENTORY: remote.1.1
func TestValidateRequestAndCast(t *testing.T) {
	if err := ValidateRequest(Request{SessionID: "abc-123_XYZ", Pin: "1234"}); err != nil {
		t.Fatalf("valid request rejected: %v", err)
	}
	for _, id := range []string{"", strings.Repeat("a", 65), "bad/id", "bad id"} {
		if err := ValidateSessionID(id); err == nil {
			t.Fatalf("session id %q accepted", id)
		}
	}
	for _, pin := range []string{"", "123", "12345", "12a4"} {
		if err := ValidatePin(pin); err == nil {
			t.Fatalf("pin %q accepted", pin)
		}
	}
	if err := ValidateCastRequest(CastRequest{SessionID: "s", Pin: "1234", Host: "10.0.0.1"}); err != nil {
		t.Fatal(err)
	}
	if err := ValidateCastRequest(CastRequest{SessionID: "s", Pin: "1234", Host: ""}); err == nil {
		t.Fatal("empty host accepted")
	}
	if err := ValidateCastRequest(CastRequest{SessionID: "s", Pin: "1234", Host: "host", Port: 1234}); err == nil {
		t.Fatal("non-standard port accepted")
	}
}

// INVENTORY: remote.1.2
func TestSessionTransitions(t *testing.T) {
	session := Session{SessionID: "s"}
	if err := session.SetState(StateConnected); err == nil {
		t.Fatal("start skipped")
	}
	for _, state := range []string{StateStarting, StateWaitingPairing, StateConnected, StateStopping, StateEnded} {
		if err := session.SetState(state); err != nil {
			t.Fatalf("%s: %v", state, err)
		}
	}
	if session.Active() {
		t.Fatal("ended session is active")
	}
}

// INVENTORY: remote.1.3
func TestClipboardValidation(t *testing.T) {
	if err := ValidateClipboardText("hello"); err != nil {
		t.Fatal(err)
	}
	if err := ValidateClipboardText(strings.Repeat("a", MaxClipboardBytes+1)); err == nil {
		t.Fatal("oversized clipboard accepted")
	}
	if err := ValidateClipboardText("bad\x00text"); err == nil {
		t.Fatal("NUL clipboard accepted")
	}
	if err := ValidateClipboardText(string([]byte{0xff, 0xfe})); err == nil {
		t.Fatal("invalid UTF-8 clipboard accepted")
	}
}

// INVENTORY: remote.1.4
func TestDiscoverParsesSessionsAndDisplay(t *testing.T) {
	list := "1 1000 admin seat0 1456 user tty1 yes 2 days ago\n2 1000 admin - 1456 manager - no -\n3 1001 other - 2000 user - no -\n"
	graphical, tty, account := parseSessions(list)
	if graphical != "3" || tty != "1" || account != "admin" {
		t.Fatalf("unexpected sessions graphical=%q tty=%q account=%q", graphical, tty, account)
	}
	props := "Type=wayland\nClass=user\nActive=yes\nState=active\nDisplay=\nTTY=tty1\nRemote=no\nName=admin\nUser=1000\nLeader=1456\n"
	fields := parseKeyValues(props)
	if fields["Type"] != "wayland" || fields["Name"] != "admin" {
		t.Fatalf("unexpected properties %v", fields)
	}
	root := t.TempDir()
	connector := filepath.Join(root, "card0-Virtual-1")
	if err := os.MkdirAll(connector, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(connector, "status"), []byte("connected\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(connector, "enabled"), []byte("enabled\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if !DisplayPresent(root) {
		t.Fatal("connected enabled display not detected")
	}
	if err := os.WriteFile(filepath.Join(connector, "enabled"), []byte("disabled\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if DisplayPresent(root) {
		t.Fatal("disabled display reported present")
	}
}

func TestDiscoverPrefersLocalGraphicalSessionOverRemoteSession(t *testing.T) {
	run := func(_ context.Context, name string, args ...string) (string, error) {
		if name == "loginctl" && len(args) > 0 && args[0] == "list-sessions" {
			return "1 1000 user seat0 1709 user tty1 no -\n15 1000 user - 153672 user - no -\n2 1000 user - 1737 manager - no -\n", nil
		}
		if name == "loginctl" && len(args) > 0 && args[0] == "show-session" {
			switch args[1] {
			case "1":
				return "Type=wayland\nClass=user\nActive=yes\nState=active\nDisplay=\nTTY=tty1\nRemote=no\nName=user\nUser=1000\nLeader=1709\n", nil
			case "15":
				return "Type=tty\nClass=user\nActive=yes\nState=active\nDisplay=\nTTY=\nRemote=yes\nName=user\nUser=1000\nLeader=153672\n", nil
			}
		}
		return "", nil
	}
	discovery, err := Discover(context.Background(), run)
	if err != nil {
		t.Fatal(err)
	}
	if discovery.SessionID != "1" || discovery.Account != "user" || discovery.SessionType != "wayland" || !discovery.Graphical {
		t.Fatalf("wrong session selected: %+v", discovery)
	}
}

// INVENTORY: remote.1.5
func TestDiscoverUsesActiveSession(t *testing.T) {
	run := func(_ context.Context, name string, args ...string) (string, error) {
		if name == "loginctl" && len(args) > 0 && args[0] == "list-sessions" {
			return "1 1000 admin seat0 1456 user tty1 no -\n", nil
		}
		if name == "loginctl" && len(args) > 0 && args[0] == "show-session" {
			return "Type=tty\nClass=user\nActive=yes\nState=active\nDisplay=\nTTY=tty1\nRemote=no\nName=admin\nUser=1000\nLeader=1456\n", nil
		}
		return "", nil
	}
	discovery, err := Discover(context.Background(), run)
	if err != nil {
		t.Fatal(err)
	}
	if discovery.Account != "admin" || discovery.SessionType != "tty" || discovery.Graphical {
		t.Fatalf("unexpected discovery %+v", discovery)
	}
	fallback := Fallback("nixos")
	if fallback.Account != "nixos" {
		t.Fatal("fallback account missing")
	}
}
