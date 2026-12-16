package state

import (
	"crypto/ed25519"
	"crypto/rand"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/ojuny-project/nix-connect/internal/trust"
)

func foreignKey(t *testing.T) (ed25519.PrivateKey, string) {
	t.Helper()
	_, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	public, err := ssh.NewPublicKey(private.Public())
	if err != nil {
		t.Fatal(err)
	}
	return private, strings.TrimSpace(string(ssh.MarshalAuthorizedKey(public)))
}

func TestOpenInitializesState(t *testing.T) {
	dir := t.TempDir()
	store, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if store.Identity == nil {
		t.Fatal("identity is missing")
	}
	keys := store.ManagementKeys()
	if len(keys) != 1 || !keys[0].Selected {
		t.Fatalf("unexpected management keys: %+v", keys)
	}
	if store.Config.InfoPort != 5060 || store.Config.ControlPort != 5061 {
		t.Fatalf("unexpected ports: %+v", store.Config)
	}
	if _, err := os.Stat(filepath.Join(dir, "identity", "identity.key")); err != nil {
		t.Fatal(err)
	}
	selected, err := store.SelectedAuthorizedKey()
	if err != nil || selected == "" {
		t.Fatalf("missing selected key: %q %v", selected, err)
	}
	data, err := os.ReadFile(store.AuthorizedKeysFile())
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), selected) {
		t.Fatalf("own key is not authorized: %q", data)
	}
}

// INVENTORY: state.13.2
// INVENTORY: state.14.2
func TestRegistrationAndTrustPersist(t *testing.T) {
	dir := t.TempDir()
	store, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	store.Registration.Apply("https://example.invalid/flake", "main", "host", true, "", "abc")
	if err := store.SaveRegistration(); err != nil {
		t.Fatal(err)
	}
	store.Trust.AddTarget(trust.Target{Fingerprint: "peer", Hostname: "peer"})
	store.Trust.AddManager(trust.Manager{Fingerprint: "manager", PublicKey: "ssh-ed25519 MANAGER"})
	if err := store.SaveTrust(); err != nil {
		t.Fatal(err)
	}

	reopened, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if reopened.Registration.Repository != "https://example.invalid/flake" {
		t.Fatalf("registration was not persisted: %+v", reopened.Registration)
	}
	if !reopened.Trust.HasTarget("peer") {
		t.Fatal("target was not persisted")
	}
	if !reopened.Trust.HasManager("manager") {
		t.Fatal("manager key was not persisted")
	}
}

// INVENTORY: state.7.5
func TestConfigNormalize(t *testing.T) {
	config := Config{}
	config.Normalize()
	defaults := DefaultConfig()
	if config.InfoPort != defaults.InfoPort || config.ControlPort != defaults.ControlPort {
		t.Fatalf("ports were not defaulted: %+v", config)
	}
	if config.Discovery.Interval != defaults.Discovery.Interval || config.Discovery.Workers != defaults.Discovery.Workers {
		t.Fatalf("discovery was not defaulted: %+v", config.Discovery)
	}
	if config.MagicRollback.Mode != defaults.MagicRollback.Mode || config.MagicRollback.AutomaticTimeout != defaults.MagicRollback.AutomaticTimeout {
		t.Fatalf("magic rollback was not defaulted: %+v", config.MagicRollback)
	}
	if config.WebGUIPort != defaults.WebGUIPort {
		t.Fatalf("web GUI port was not defaulted: %+v", config)
	}
	config = Config{Account: "alice", Discovery: DiscoveryConfig{Workers: -1}}
	config.Normalize()
	if config.SSHUser != "alice" {
		t.Fatalf("SSH user did not follow the account: %q", config.SSHUser)
	}
	if config.Discovery.Workers != defaults.Discovery.Workers {
		t.Fatalf("negative worker count was not defaulted: %d", config.Discovery.Workers)
	}
}

func TestConfigPersists(t *testing.T) {
	directory := t.TempDir()
	store, err := Open(directory)
	if err != nil {
		t.Fatal(err)
	}
	store.Config.InfoPort = 16060
	store.Config.ControlPort = 16061
	store.Config.Kind = "live"
	store.Config.WebGUI = true
	store.Config.WebGUIPort = 9123
	store.Config.Discovery.Ranges = []string{"10.0.0.0/24"}
	if err := store.SaveConfig(); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(directory)
	if err != nil {
		t.Fatal(err)
	}
	if reopened.Config.InfoPort != 16060 || reopened.Config.ControlPort != 16061 || reopened.Config.Kind != "live" {
		t.Fatalf("config was not persisted: %+v", reopened.Config)
	}
	if !reopened.Config.WebGUI || reopened.Config.WebGUIPort != 9123 {
		t.Fatalf("web GUI config was not persisted: %+v", reopened.Config)
	}
	if len(reopened.Config.Discovery.Ranges) != 1 || reopened.Config.Discovery.Ranges[0] != "10.0.0.0/24" {
		t.Fatalf("ranges were not persisted: %+v", reopened.Config.Discovery.Ranges)
	}
}

// INVENTORY: state.11.3
// INVENTORY: state.12.1
func TestManagementKeyPermissionsAndFormats(t *testing.T) {
	directory := t.TempDir()
	store, err := Open(directory)
	if err != nil {
		t.Fatal(err)
	}
	fingerprint := store.SelectedFingerprint()
	entries, err := os.ReadDir(filepath.Join(directory, ManagementDir))
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, entry := range entries {
		if !strings.HasSuffix(entry.Name(), ManagementKeySuffix) {
			continue
		}
		found = true
		info, err := entry.Info()
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm() != 0o400 {
			t.Fatalf("unexpected key mode %o", info.Mode().Perm())
		}
	}
	if !found {
		t.Fatal("no management key file was written")
	}
	selected, err := store.SelectedAuthorizedKey()
	if err != nil || !strings.HasPrefix(selected, "ssh-ed25519 ") {
		t.Fatalf("unexpected authorized key %q %v", selected, err)
	}
	publicData, err := os.ReadFile(filepath.Join(directory, AdminPublicKeyFile))
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(string(publicData)) != selected {
		t.Fatalf("public key file does not match the selected key: %q", publicData)
	}
	publicInfo, err := os.Stat(filepath.Join(directory, AdminPublicKeyFile))
	if err != nil {
		t.Fatal(err)
	}
	if publicInfo.Mode().Perm() != 0o644 {
		t.Fatalf("unexpected public key mode %o", publicInfo.Mode().Perm())
	}
	pem, err := store.ManagementKeyPEM(fingerprint)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ParseManagementKeyPEM(pem); err != nil {
		t.Fatal(err)
	}
	signers, err := store.ManagementSigners()
	if err != nil || len(signers) != 1 {
		t.Fatalf("unexpected signers: %d %v", len(signers), err)
	}
}

func TestLegacyStateMigrates(t *testing.T) {
	directory := t.TempDir()
	if _, err := Open(directory); err != nil {
		t.Fatal(err)
	}
	private, selected := foreignKey(t)
	legacyPEM := encodePrivateKey(private)
	if err := writeFile(filepath.Join(directory, AdminKeyFile), legacyPEM, 0o400); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(filepath.Join(directory, ManagementDir)); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{AuthorizedManagersFile, AdminPublicKeyFile} {
		if err := os.Remove(filepath.Join(directory, name)); err != nil {
			t.Fatal(err)
		}
	}
	legacyTrust := `{"peer":{"fingerprint":"peer","publicKey":"ssh-ed25519 PEER","hostname":"peer","address":"10.0.0.9","pairedAt":"2025-01-01T00:00:00Z"}}`
	if err := os.WriteFile(filepath.Join(directory, TrustFile), []byte(legacyTrust), 0o600); err != nil {
		t.Fatal(err)
	}

	store, err := Open(directory)
	if err != nil {
		t.Fatal(err)
	}
	if len(store.ManagementKeys()) != 1 {
		t.Fatalf("legacy key was not migrated: %+v", store.ManagementKeys())
	}
	if got, _ := store.SelectedAuthorizedKey(); got != selected {
		t.Fatalf("migrated key %q does not match %q", got, selected)
	}
	if store.Trust.HasTarget("peer") {
		t.Fatal("legacy mutual record was guessed to be a target")
	}
	if store.Trust.HasManager("peer") {
		t.Fatal("legacy mutual record was guessed to be a manager key")
	}
	if len(store.Trust.ListTargets()) != 0 || len(store.Trust.ListManagers()) != 0 {
		t.Fatalf("legacy records survived migration: %+v", store.Trust.Snapshot())
	}
	if _, err := os.Stat(filepath.Join(directory, "trust.v1.json")); err != nil {
		t.Fatalf("legacy trust file was not kept: %v", err)
	}
}

func TestIsoSeedBecomesAManagerKey(t *testing.T) {
	directory := t.TempDir()
	_, line := foreignKey(t)
	if err := os.WriteFile(filepath.Join(directory, AuthorizedManagersFile), []byte(line+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	store, err := Open(directory)
	if err != nil {
		t.Fatal(err)
	}
	managers := store.Trust.ListManagers()
	if len(managers) != 1 || managers[0].PublicKey != line || managers[0].Source != "iso" {
		t.Fatalf("unexpected seeded managers: %+v", managers)
	}
	data, err := os.ReadFile(store.AuthorizedKeysFile())
	if err != nil {
		t.Fatal(err)
	}
	selected, err := store.SelectedAuthorizedKey()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), line) || !strings.Contains(string(data), selected) {
		t.Fatalf("authorized keys do not contain both keys: %q", data)
	}
}

func TestOwnKeyIsNeverSeededAsAManager(t *testing.T) {
	directory := t.TempDir()
	store, err := Open(directory)
	if err != nil {
		t.Fatal(err)
	}
	selected, err := store.SelectedAuthorizedKey()
	if err != nil {
		t.Fatal(err)
	}
	store.Trust.SetManagers(nil)
	if err := os.WriteFile(filepath.Join(directory, AuthorizedManagersFile), []byte(selected+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(directory)
	if err != nil {
		t.Fatal(err)
	}
	if len(reopened.Trust.ListManagers()) != 0 {
		t.Fatalf("own key was seeded as a manager: %+v", reopened.Trust.ListManagers())
	}
}

func TestRotateAddsAKeyAndKeepsTheOldOne(t *testing.T) {
	directory := t.TempDir()
	store, err := Open(directory)
	if err != nil {
		t.Fatal(err)
	}
	before := store.SelectedFingerprint()
	rotated, err := store.GenerateManagementKey(true)
	if err != nil {
		t.Fatal(err)
	}
	if rotated == before {
		t.Fatal("rotation did not create a new key")
	}
	if store.SelectedFingerprint() != rotated {
		t.Fatal("rotation did not select the new key")
	}
	if !store.HasManagementKey(before) {
		t.Fatal("rotation destroyed the old key")
	}
	if len(store.ManagementKeys()) != 2 {
		t.Fatalf("unexpected key count %d", len(store.ManagementKeys()))
	}
	reopened, err := Open(directory)
	if err != nil {
		t.Fatal(err)
	}
	if reopened.SelectedFingerprint() != rotated || !reopened.HasManagementKey(before) {
		t.Fatal("rotation was not persisted")
	}
}

func TestSelectManagementKey(t *testing.T) {
	store, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	first := store.SelectedFingerprint()
	second, err := store.GenerateManagementKey(false)
	if err != nil {
		t.Fatal(err)
	}
	if store.SelectedFingerprint() != first {
		t.Fatal("adding a key changed the selection")
	}
	if err := store.SelectManagementKey(second); err != nil {
		t.Fatal(err)
	}
	if store.SelectedFingerprint() != second {
		t.Fatal("selection did not change")
	}
	if err := store.SelectManagementKey("missing"); err == nil {
		t.Fatal("unknown key was selected")
	}
}

func TestRewriteAuthorizedKeysLeavesOwnKeysAfterPanic(t *testing.T) {
	store, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	_, line := foreignKey(t)
	store.Trust.SetManagers([]trust.Manager{{Fingerprint: "foreign", PublicKey: line}})
	if err := store.RewriteAuthorizedKeys(); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(store.AuthorizedKeysFile())
	if err != nil {
		t.Fatal(err)
	}
	own := store.OwnAuthorizedKeys()
	if !strings.Contains(string(data), line) {
		t.Fatal("manager key was not authorized")
	}
	for _, key := range own {
		if !strings.Contains(string(data), key) {
			t.Fatal("own key was not authorized")
		}
	}
	store.Trust.SetManagers(nil)
	if err := store.RewriteAuthorizedKeys(); err != nil {
		t.Fatal(err)
	}
	data, err = os.ReadFile(store.AuthorizedKeysFile())
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), line) {
		t.Fatal("panic did not remove the manager key")
	}
	for _, key := range own {
		if !strings.Contains(string(data), key) {
			t.Fatal("panic removed an own key")
		}
	}
}

func TestAtomicWriteLeavesNoTemporaryFiles(t *testing.T) {
	directory := t.TempDir()
	store, err := Open(directory)
	if err != nil {
		t.Fatal(err)
	}
	store.Registration.Apply("https://example.invalid/flake", "main", "host", true, "", "")
	if err := store.SaveRegistration(); err != nil {
		t.Fatal(err)
	}
	matches, err := filepath.Glob(filepath.Join(directory, ".tmp-*"))
	if err != nil {
		t.Fatal(err)
	}
	if len(matches) != 0 {
		t.Fatalf("temporary files were left behind: %v", matches)
	}
}

func TestTrustReplaceAndSnapshot(t *testing.T) {
	directory := t.TempDir()
	store, err := Open(directory)
	if err != nil {
		t.Fatal(err)
	}
	store.Trust.AddTarget(trust.Target{Fingerprint: "one"})
	store.Trust.AddTarget(trust.Target{Fingerprint: "two"})
	if err := store.SaveTrust(); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(directory)
	if err != nil {
		t.Fatal(err)
	}
	snapshot := reopened.Trust.Snapshot()
	if len(snapshot.Targets) != 2 || !reopened.Trust.HasTarget("one") || !reopened.Trust.HasTarget("two") {
		t.Fatalf("unexpected trust snapshot: %+v", snapshot)
	}
	reopened.Trust.Replace(trust.Snapshot{
		Version:  trust.Version,
		Managers: map[string]trust.Manager{},
		Targets:  map[string]trust.Target{"three": {Fingerprint: "three"}},
	})
	if reopened.Trust.HasTarget("one") || !reopened.Trust.HasTarget("three") {
		t.Fatalf("replace did not replace: %+v", reopened.Trust.Snapshot())
	}
}

func TestRemoveSystemAuthorizedKeysKeepsPersonalKeys(t *testing.T) {
	directory := t.TempDir()
	previous := systemAuthorizedKeysDir
	systemAuthorizedKeysDir = directory
	t.Cleanup(func() { systemAuthorizedKeysDir = previous })

	store, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	store.Config.Account = "alice"
	_, managerLine := foreignKey(t)
	_, personalLine := foreignKey(t)
	path := filepath.Join(directory, "alice")
	if err := os.WriteFile(path, []byte(personalLine+"\n"+managerLine+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := store.RemoveSystemAuthorizedKeys([]string{managerLine}); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), managerLine) {
		t.Fatal("the management key was not removed from the account file")
	}
	if !strings.Contains(string(data), personalLine) {
		t.Fatal("the personal key was removed from the account file")
	}
	if err := store.RemoveSystemAuthorizedKeys([]string{managerLine}); err != nil {
		t.Fatal(err)
	}
	if err := store.RemoveSystemAuthorizedKeys(nil); err != nil {
		t.Fatal(err)
	}
}

func TestSelectionFileIsWritten(t *testing.T) {
	directory := t.TempDir()
	store, err := Open(directory)
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(directory, SelectedKeyFile))
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(string(data)) != store.SelectedFingerprint() {
		t.Fatalf("selection file does not match: %q", data)
	}
	if time.Since(store.ManagementKeys()[0].AddedAt) > time.Minute {
		t.Fatal("key timestamp is not recent")
	}
}
