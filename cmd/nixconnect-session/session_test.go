package main

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ojuny-project/nix-connect/internal/remote"
)

// INVENTORY: session.1.1
func TestSunshineConfigAndApps(t *testing.T) {
	configDir := t.TempDir()
	stateDir := t.TempDir()
	config := filepath.Join(configDir, "sunshine.conf")
	if err := writeSunshineConfig(config, configDir, stateDir, "192.168.2.10", "kms", "DP-1"); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(config)
	if err != nil {
		t.Fatal(err)
	}
	text := string(raw)
	for _, expected := range []string{
		"port = 47989",
		"capture = kms",
		"bind_address = 192.168.2.10",
		"address_family = ipv4",
		"output_name = DP-1",
		"file_apps = " + filepath.Join(configDir, "apps.json"),
	} {
		if !strings.Contains(text, expected) {
			t.Fatalf("missing %q in config:\n%s", expected, text)
		}
	}
	apps := filepath.Join(configDir, "apps.json")
	if err := writeSunshineApps(apps); err != nil {
		t.Fatal(err)
	}
	raw, err = os.ReadFile(apps)
	if err != nil {
		t.Fatal(err)
	}
	var payload struct {
		Apps []struct {
			Name string `json:"name"`
		} `json:"apps"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		t.Fatal(err)
	}
	if len(payload.Apps) != 1 || payload.Apps[0].Name != remote.DefaultApp {
		t.Fatalf("unexpected apps %+v", payload)
	}
}

// INVENTORY: session.1.2
func TestCredentialsFileIsPrivate(t *testing.T) {
	path := filepath.Join(t.TempDir(), "web.json")
	first, err := loadOrCreateCredentials(path)
	if err != nil {
		t.Fatal(err)
	}
	second, err := loadOrCreateCredentials(path)
	if err != nil {
		t.Fatal(err)
	}
	if first.Username != second.Username || first.Password != second.Password || len(first.Password) < 16 {
		t.Fatalf("credentials not stable: %+v %+v", first, second)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("credentials mode %o", info.Mode().Perm())
	}
}

// INVENTORY: session.1.3
func TestPairerApprovesMatchingPendingRequest(t *testing.T) {
	var posted map[string]any
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-CSRF-Token") != "token-1" && r.URL.Path != "/api/csrf-token" {
			http.Error(w, "missing csrf", http.StatusBadRequest)
			return
		}
		switch {
		case r.URL.Path == "/api/csrf-token":
			_ = json.NewEncoder(w).Encode(map[string]string{"token": "token-1"})
		case r.Method == http.MethodGet && r.URL.Path == "/api/pin":
			_ = json.NewEncoder(w).Encode(map[string]any{"status": true, "pairings": []map[string]string{
				{"id": "p1", "name": "other", "address": "192.168.2.99"},
				{"id": "p2", "name": "receiver", "address": "192.168.2.50"},
			}})
		case r.Method == http.MethodPost && r.URL.Path == "/api/pin":
			data, _ := io.ReadAll(r.Body)
			_ = json.Unmarshal(data, &posted)
			_ = json.NewEncoder(w).Encode(map[string]bool{"status": true})
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	client := newHTTPClient()
	pairer := &pairer{baseURL: server.URL, username: "nix-connect", password: "x",
		peer: "192.168.2.50", clientName: "nix-connect", client: &client}
	approved, err := pairer.approve(context.Background(), "1234")
	if err != nil {
		t.Fatal(err)
	}
	if !approved {
		t.Fatal("pairing not approved")
	}
	if posted["pin"] != "1234" || posted["pairing_id"] != "p2" {
		t.Fatalf("unexpected pairing post %+v", posted)
	}
}

// INVENTORY: session.1.4
func TestMoonlightSystemKeyCaptureSetting(t *testing.T) {
	configRoot := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", configRoot)
	path := filepath.Join(configRoot, "Moonlight Game Streaming Project", "Moonlight.conf")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	original := "[General]\nlanguage=en\n"
	if err := os.WriteFile(path, []byte(original), 0o600); err != nil {
		t.Fatal(err)
	}
	restore := prepareMoonlightConfig()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), "capturesyskeys=2") || !strings.Contains(string(raw), "language=en") {
		t.Fatalf("unexpected config:\n%s", raw)
	}
	restore()
	raw, err = os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(raw) != original {
		t.Fatalf("config not restored:\n%s", raw)
	}
}

// INVENTORY: session.1.5
func TestSocketRoundTrip(t *testing.T) {
	socket := filepath.Join(t.TempDir(), "session.sock")
	server, err := startSocket(socket, func(request remote.SocketRequest) remote.SocketResponse {
		if request.Op != remote.ClipboardOpPin {
			return remote.SocketResponse{Error: "bad op"}
		}
		return remote.SocketResponse{Connected: true}
	})
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	connection, err := net.Dial("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	defer connection.Close()
	_ = connection.SetDeadline(time.Now().Add(2 * time.Second))
	data, err := remote.EncodeSocket(remote.SocketRequest{Op: remote.ClipboardOpPin, Pin: "1234"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := connection.Write(data); err != nil {
		t.Fatal(err)
	}
	var response remote.SocketResponse
	if err := remote.DecodeSocket(connection, &response); err != nil {
		t.Fatal(err)
	}
	if !response.Connected || response.Error != "" {
		t.Fatalf("unexpected response %+v", response)
	}
}
