package agent

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"net"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/agent"
)

// INVENTORY: agent.1.2
func TestServeListsTheAdministrationKeyAndCleansUp(t *testing.T) {
	directory := t.TempDir()
	path := filepath.Join(directory, "agent.sock")
	_, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	cleanup, err := Serve(path, []ed25519.PrivateKey{private})
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()

	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o660 {
		t.Fatalf("unexpected socket mode %o", info.Mode().Perm())
	}

	connection, err := net.Dial("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	defer connection.Close()
	client := agent.NewClient(connection)
	keys, err := client.List()
	if err != nil {
		t.Fatal(err)
	}
	if len(keys) != 1 {
		t.Fatalf("unexpected key count %d", len(keys))
	}
	if keys[0].Type() != "ssh-ed25519" {
		t.Fatalf("unexpected key type %q", keys[0].Type())
	}

	cleanup()
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("socket still exists after cleanup: %v", err)
	}
}

func TestSyncReplacesTheAdministrationKeys(t *testing.T) {
	directory := t.TempDir()
	path := filepath.Join(directory, "agent.sock")
	_, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	server, err := Start(path, []ed25519.PrivateKey{private})
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()

	_, replacement, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	if err := server.Sync([]ed25519.PrivateKey{private, replacement}); err != nil {
		t.Fatal(err)
	}

	connection, err := net.Dial("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	defer connection.Close()
	keys, err := agent.NewClient(connection).List()
	if err != nil {
		t.Fatal(err)
	}
	if len(keys) != 2 {
		t.Fatalf("unexpected key count %d", len(keys))
	}
	expected, err := ssh.NewPublicKey(replacement.Public())
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, key := range keys {
		if bytes.Equal(key.Marshal(), expected.Marshal()) {
			found = true
		}
	}
	if !found {
		t.Fatal("added key was not served")
	}
}

// INVENTORY: agent.1.4
func TestServePanicsOnAnInvalidPrivateKey(t *testing.T) {
	path := filepath.Join(t.TempDir(), "agent.sock")
	recovered := func() (value any) {
		defer func() { value = recover() }()
		_, _ = Serve(path, []ed25519.PrivateKey{ed25519.PrivateKey([]byte{1, 2, 3})})
		return nil
	}()
	if recovered == nil {
		t.Fatal("invalid key did not panic")
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("socket path is missing after the panic: %v", err)
	}
}

// INVENTORY: agent.1.1
func TestSignReturnsASignatureThatVerifies(t *testing.T) {
	directory := t.TempDir()
	path := filepath.Join(directory, "agent.sock")
	public, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	cleanup, err := Serve(path, []ed25519.PrivateKey{private})
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()

	sshPublic, err := ssh.NewPublicKey(public)
	if err != nil {
		t.Fatal(err)
	}
	connection, err := net.Dial("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	defer connection.Close()
	signature, err := agent.NewClient(connection).Sign(sshPublic, []byte("probe"))
	if err != nil {
		t.Fatal(err)
	}
	if err := sshPublic.Verify([]byte("probe"), signature); err != nil {
		t.Fatalf("signature did not verify: %v", err)
	}
}

// INVENTORY: agent.1.3
func TestServeReplacesAStaleSocket(t *testing.T) {
	directory := t.TempDir()
	path := filepath.Join(directory, "agent.sock")
	if err := os.WriteFile(path, []byte("stale"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	cleanup, err := Serve(path, []ed25519.PrivateKey{private})
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()
	connection, err := net.Dial("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	connection.Close()
}
