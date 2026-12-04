package state

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/crypto/ssh"
)

func openWithManagementKeys(t *testing.T) (*Store, string) {
	t.Helper()
	store, directory := openStore(t)
	return store, directory
}

func managementKeyFiles(t *testing.T, directory string) []string {
	t.Helper()
	entries, err := os.ReadDir(filepath.Join(directory, ManagementDir))
	if err != nil {
		t.Fatal(err)
	}
	var paths []string
	for _, entry := range entries {
		if !entry.IsDir() && strings.HasSuffix(entry.Name(), ManagementKeySuffix) {
			paths = append(paths, filepath.Join(directory, ManagementDir, entry.Name()))
		}
	}
	return paths
}

// INVENTORY: state.8.1
func TestManagementKeyFileMode(t *testing.T) {
	_, directory := openWithManagementKeys(t)
	paths := managementKeyFiles(t, directory)
	if len(paths) == 0 {
		t.Fatal("no management key file")
	}
	info, err := os.Stat(paths[0])
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o400 {
		t.Fatalf("unexpected mode %o", info.Mode().Perm())
	}
}

// INVENTORY: state.8.2
func TestManagementKeyPEM(t *testing.T) {
	_, directory := openWithManagementKeys(t)
	data, err := os.ReadFile(managementKeyFiles(t, directory)[0])
	if err != nil {
		t.Fatal(err)
	}
	block, _ := pem.Decode(data)
	if block == nil || block.Type != "PRIVATE KEY" {
		t.Fatalf("unexpected block: %+v", block)
	}
	key, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := key.(ed25519.PrivateKey); !ok {
		t.Fatal("key is not Ed25519")
	}
}

// INVENTORY: state.8.3
func TestManagementKeyReload(t *testing.T) {
	first, directory := openWithManagementKeys(t)
	firstKeys := first.ManagementKeys()
	second, err := Open(directory)
	if err != nil {
		t.Fatal(err)
	}
	secondKeys := second.ManagementKeys()
	if len(firstKeys) != len(secondKeys) {
		t.Fatalf("key count changed: %d %d", len(firstKeys), len(secondKeys))
	}
	for index := range firstKeys {
		if firstKeys[index].Fingerprint != secondKeys[index].Fingerprint {
			t.Fatal("management key was regenerated")
		}
	}
}

// INVENTORY: state.8.4
func TestManagementKeyStable(t *testing.T) {
	first, directory := openWithManagementKeys(t)
	line, err := first.SelectedAuthorizedKey()
	if err != nil {
		t.Fatal(err)
	}
	second, err := Open(directory)
	if err != nil {
		t.Fatal(err)
	}
	again, err := second.SelectedAuthorizedKey()
	if err != nil {
		t.Fatal(err)
	}
	if line != again {
		t.Fatal("selected key changed across Opens")
	}
}

// INVENTORY: state.8.5
func TestManagementKeyWrittenBeforeRegistrationLoad(t *testing.T) {
	first, directory := openWithManagementKeys(t)
	_ = first
	if err := os.WriteFile(filepath.Join(directory, RegistrationFile), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(directory); err == nil {
		t.Fatal("malformed registration was accepted")
	}
	if len(managementKeyFiles(t, directory)) == 0 {
		t.Fatal("management key was not written before the load failure")
	}
	if _, err := os.Stat(filepath.Join(directory, "identity", "identity.key")); err != nil {
		t.Fatal(err)
	}
}

func managementDirectory(t *testing.T) string {
	t.Helper()
	directory := filepath.Join(t.TempDir(), "state")
	if err := os.MkdirAll(filepath.Join(directory, ManagementDir), 0o700); err != nil {
		t.Fatal(err)
	}
	return directory
}

// INVENTORY: state.9.1
func TestManagementKeyNotPEM(t *testing.T) {
	directory := managementDirectory(t)
	if err := os.WriteFile(filepath.Join(directory, ManagementDir, "abc.key"), []byte("garbage"), 0o400); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(directory); err == nil || err.Error() != "state: invalid management key" {
		t.Fatalf("unexpected error: %v", err)
	}
}

// INVENTORY: state.9.2
func TestManagementKeyNotEd25519(t *testing.T) {
	private, err := rsa.GenerateKey(rand.Reader, 1024)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKCS8PrivateKey(private)
	if err != nil {
		t.Fatal(err)
	}
	directory := managementDirectory(t)
	block := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})
	if err := os.WriteFile(filepath.Join(directory, ManagementDir, "abc.key"), block, 0o400); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(directory); err == nil || err.Error() != "state: management key is not Ed25519" {
		t.Fatalf("unexpected error: %v", err)
	}
}

// INVENTORY: state.9.3
func TestManagementKeyTruncated(t *testing.T) {
	_, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKCS8PrivateKey(private)
	if err != nil {
		t.Fatal(err)
	}
	directory := managementDirectory(t)
	block := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der[:len(der)-8]})
	if err := os.WriteFile(filepath.Join(directory, ManagementDir, "abc.key"), block, 0o400); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(directory); err == nil {
		t.Fatal("truncated key was accepted")
	}
}

// INVENTORY: state.9.4
func TestManagementKeyUnreadable(t *testing.T) {
	store, directory := openWithManagementKeys(t)
	_ = store
	path := managementKeyFiles(t, directory)[0]
	if err := os.Chmod(path, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(path, 0o400) })
	if _, err := Open(directory); !os.IsPermission(err) {
		t.Fatalf("unexpected error: %v", err)
	}
}

// INVENTORY: state.10.1
func TestSelectedSigner(t *testing.T) {
	store, _ := openWithManagementKeys(t)
	signer, err := store.SelectedSigner()
	if err != nil || signer == nil {
		t.Fatalf("unexpected result %v %v", signer, err)
	}
}

// INVENTORY: state.10.2
func TestSelectedSignerKey(t *testing.T) {
	store, directory := openWithManagementKeys(t)
	signer, err := store.SelectedSigner()
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(directory, AdminPublicKeyFile))
	if err != nil {
		t.Fatal(err)
	}
	public, _, _, _, err := ssh.ParseAuthorizedKey(data)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(public.Marshal(), signer.PublicKey().Marshal()) {
		t.Fatal("signer does not match admin_ssh.pub")
	}
}

// INVENTORY: state.10.3
func TestSelectedSignature(t *testing.T) {
	store, _ := openWithManagementKeys(t)
	signer, err := store.SelectedSigner()
	if err != nil {
		t.Fatal(err)
	}
	signature, err := signer.Sign(rand.Reader, []byte("probe"))
	if err != nil {
		t.Fatal(err)
	}
	if err := signer.PublicKey().Verify([]byte("probe"), signature); err != nil {
		t.Fatal(err)
	}
}

// INVENTORY: state.11.1
func TestManagementPEM(t *testing.T) {
	store, _ := openWithManagementKeys(t)
	data, err := store.ManagementKeyPEM(store.SelectedFingerprint())
	if err != nil {
		t.Fatal(err)
	}
	block, _ := pem.Decode(data)
	if block == nil || block.Type != "PRIVATE KEY" {
		t.Fatalf("unexpected block: %+v", block)
	}
	key, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		t.Fatal(err)
	}
	selected, _ := store.SelectedKey()
	if !bytes.Equal(key.(ed25519.PrivateKey), selected) {
		t.Fatal("PEM does not parse to the selected key")
	}
}

// INVENTORY: state.11.2
func TestManagementPEMDisk(t *testing.T) {
	store, directory := openWithManagementKeys(t)
	data, err := store.ManagementKeyPEM(store.SelectedFingerprint())
	if err != nil {
		t.Fatal(err)
	}
	selected, _ := store.SelectedKey()
	for _, path := range managementKeyFiles(t, directory) {
		disk, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		block, _ := pem.Decode(disk)
		key, err := x509.ParsePKCS8PrivateKey(block.Bytes)
		if err != nil {
			continue
		}
		if bytes.Equal(key.(ed25519.PrivateKey), selected) {
			if !bytes.Equal(data, disk) {
				t.Fatal("PEM differs from the disk file")
			}
			return
		}
	}
	t.Fatal("selected key file was not found")
}

// INVENTORY: state.12.2
func TestSelectedAuthorizedKeyTrim(t *testing.T) {
	store, _ := openWithManagementKeys(t)
	line, err := store.SelectedAuthorizedKey()
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(line) != line {
		t.Fatalf("unexpected whitespace: %q", line)
	}
	if strings.HasSuffix(line, "\n") {
		t.Fatal("authorized key ends with a newline")
	}
}

// INVENTORY: state.12.3
func TestSelectedAuthorizedKeyParse(t *testing.T) {
	store, _ := openWithManagementKeys(t)
	line, err := store.SelectedAuthorizedKey()
	if err != nil {
		t.Fatal(err)
	}
	if _, _, _, _, err := ssh.ParseAuthorizedKey([]byte(line)); err != nil {
		t.Fatal(err)
	}
}

// INVENTORY: state.12.4
func TestSelectedAuthorizedKeyMatch(t *testing.T) {
	store, directory := openWithManagementKeys(t)
	line, err := store.SelectedAuthorizedKey()
	if err != nil {
		t.Fatal(err)
	}
	public, _, _, _, err := ssh.ParseAuthorizedKey([]byte(line))
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(directory, AdminPublicKeyFile))
	if err != nil {
		t.Fatal(err)
	}
	stored, _, _, _, err := ssh.ParseAuthorizedKey(data)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(public.Marshal(), stored.Marshal()) {
		t.Fatal("parsed key does not match admin_ssh.pub")
	}
}
