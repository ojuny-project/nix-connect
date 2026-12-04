package tui

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/ojuny-project/nix-connect/internal/httpapi"
)

func loadServer(t *testing.T, paths *[]string) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if paths != nil {
			*paths = append(*paths, r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/v1/devices":
			_, _ = w.Write([]byte(`[]`))
		case "/v1/status":
			_, _ = w.Write([]byte(`{"hostname":"host"}`))
		case "/v1/jobs", "/v1/managers", "/v1/targets", "/v1/keys", "/v1/pair/pending":
			_, _ = w.Write([]byte(`[]`))
		default:
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"error":"not found"}`))
		}
	}))
}

func remoteClient(server *httptest.Server) *httpapi.Client {
	return httpapi.NewRemote(server.URL, nil, nil)
}

// INVENTORY: tui.2.1
func TestLoadOrder(t *testing.T) {
	var paths []string
	server := loadServer(t, &paths)
	defer server.Close()
	message := loadNow(remoteClient(server), time.Second)
	if loaded, ok := message.(loadedMsg); !ok || loaded.err != nil {
		t.Fatalf("unexpected message %+v", message)
	}
	if len(paths) < 2 || paths[0] != "/v1/devices" || paths[1] != "/v1/status" {
		t.Fatalf("unexpected order %v", paths)
	}
}

// INVENTORY: tui.2.2
// INVENTORY: tui.2.4
func TestLoadTimeout(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(300 * time.Millisecond)
		_, _ = w.Write([]byte(`[]`))
	}))
	defer server.Close()
	started := time.Now()
	message := loadNow(remoteClient(server), 50*time.Millisecond)
	loaded, ok := message.(loadedMsg)
	if !ok || loaded.err == nil || !strings.Contains(loaded.err.Error(), "context deadline exceeded") {
		t.Fatalf("unexpected message %+v", message)
	}
	if elapsed := time.Since(started); elapsed > time.Second {
		t.Fatalf("load took %v", elapsed)
	}
}

// INVENTORY: tui.2.3
func TestDevicesErrorFirst(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/devices" {
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte(`{"error":"devices-err"}`))
			return
		}
		_, _ = w.Write([]byte(`[]`))
	}))
	defer server.Close()
	loaded := loadNow(remoteClient(server), time.Second).(loadedMsg)
	if loaded.err == nil || !strings.Contains(loaded.err.Error(), "devices-err") {
		t.Fatalf("unexpected error %v", loaded.err)
	}
}

// INVENTORY: tui.2.5
func TestLoadCommand(t *testing.T) {
	if (model{}).Init() == nil {
		t.Fatal("Init returned a nil command")
	}
}
