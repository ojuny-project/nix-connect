package state

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/ojuny-project/nix-connect/internal/trust"
)

func openStore(t *testing.T) (*Store, string) {
	t.Helper()
	directory := filepath.Join(t.TempDir(), "state")
	store, err := Open(directory)
	if err != nil {
		t.Fatal(err)
	}
	return store, directory
}

// INVENTORY: state.1.1
func TestStateFileNames(t *testing.T) {
	cases := map[string]string{
		ConfigFile:       "config.json",
		RegistrationFile: "registration.json",
		TrustFile:        "trust.json",
		AdminKeyFile:     "admin_ssh.key",
	}
	for got, want := range cases {
		if got != want {
			t.Fatalf("constant %q, want %q", got, want)
		}
	}
}

// INVENTORY: state.1.2
func TestStateDirectoryNames(t *testing.T) {
	if JobsDir != "jobs" || ISOdir != "iso" {
		t.Fatalf("unexpected directory names %q %q", JobsDir, ISOdir)
	}
}

// INVENTORY: state.1.3
func TestOpenCreatesStatePaths(t *testing.T) {
	_, directory := openStore(t)
	for _, path := range []string{
		filepath.Join(directory, "identity", "identity.key"),
		filepath.Join(directory, "identity", "identity.pub"),
		filepath.Join(directory, JobsDir),
		filepath.Join(directory, ISOdir),
		filepath.Join(directory, ManagementDir),
	} {
		if _, err := os.Stat(path); err != nil {
			t.Fatalf("missing %s: %v", path, err)
		}
	}
	if _, err := os.Stat(filepath.Join(directory, ConfigFile)); !os.IsNotExist(err) {
		t.Fatalf("config.json exists before SaveConfig: %v", err)
	}
}

// INVENTORY: state.1.4
func TestStatePathsAreRelativeToTheStateDirectory(t *testing.T) {
	working := t.TempDir()
	t.Chdir(working)
	directory := filepath.Join(t.TempDir(), "state")
	if _, err := Open(directory); err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(working)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("state was written to the working directory: %v", entries)
	}
}

// INVENTORY: state.2.1
func TestFreshStateDirectoryMode(t *testing.T) {
	directory := filepath.Join(t.TempDir(), "state")
	if _, err := Open(directory); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(directory)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o700 {
		t.Fatalf("unexpected mode %o", info.Mode().Perm())
	}
}

// INVENTORY: state.2.2
func TestJobsAndISODirectoryMode(t *testing.T) {
	_, directory := openStore(t)
	for _, name := range []string{JobsDir, ISOdir} {
		info, err := os.Stat(filepath.Join(directory, name))
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm() != 0o700 {
			t.Fatalf("%s mode %o", name, info.Mode().Perm())
		}
	}
}

// INVENTORY: state.2.3
func TestExistingStateDirectoryModeIsPreserved(t *testing.T) {
	directory := filepath.Join(t.TempDir(), "state")
	if err := os.Mkdir(directory, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(directory, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(directory); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(directory)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o755 {
		t.Fatalf("unexpected mode %o", info.Mode().Perm())
	}
}

// INVENTORY: state.2.4
func TestUnwritableParentIsAnError(t *testing.T) {
	store, err := Open("/proc/nonexistent/state")
	if err == nil || store != nil {
		t.Fatalf("unexpected result %v %v", store, err)
	}
}

// INVENTORY: state.3.1
func TestMissingConfigUsesDefaults(t *testing.T) {
	store, directory := openStore(t)
	expected := DefaultConfig()
	expected.AuthorizedKeysFile = filepath.Join(directory, AuthorizedManagersFile)
	if !reflect.DeepEqual(store.Config, expected) {
		t.Fatalf("unexpected config: %+v", store.Config)
	}
}

// INVENTORY: state.3.2
func TestPartialConfigKeepsDefaults(t *testing.T) {
	directory := filepath.Join(t.TempDir(), "state")
	if err := os.MkdirAll(directory, 0o700); err != nil {
		t.Fatal(err)
	}
	data := []byte(`{"kind":"live","infoPort":6060}`)
	if err := os.WriteFile(filepath.Join(directory, ConfigFile), data, 0o600); err != nil {
		t.Fatal(err)
	}
	store, err := Open(directory)
	if err != nil {
		t.Fatal(err)
	}
	if store.Config.Kind != "live" || store.Config.InfoPort != 6060 || store.Config.ControlPort != 5061 {
		t.Fatalf("unexpected config: %+v", store.Config)
	}
}

// INVENTORY: state.3.3
func TestMalformedConfigIsRejected(t *testing.T) {
	directory := filepath.Join(t.TempDir(), "state")
	if err := os.MkdirAll(directory, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(directory, ConfigFile), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(directory); err == nil || !strings.HasPrefix(err.Error(), "state: parse config.json:") {
		t.Fatalf("unexpected error: %v", err)
	}
}

// INVENTORY: state.3.4
func TestUnknownConfigKeysAreIgnored(t *testing.T) {
	directory := filepath.Join(t.TempDir(), "state")
	if err := os.MkdirAll(directory, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(directory, ConfigFile), []byte(`{"unknownKey":1,"kind":"live"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	store, err := Open(directory)
	if err != nil {
		t.Fatal(err)
	}
	if store.Config.Kind != "live" {
		t.Fatalf("unexpected kind %q", store.Config.Kind)
	}
}

// INVENTORY: state.3.5
func TestLoadedConfigIsNormalized(t *testing.T) {
	directory := filepath.Join(t.TempDir(), "state")
	if err := os.MkdirAll(directory, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(directory, ConfigFile), []byte(`{"account":"admin","sshUser":""}`), 0o600); err != nil {
		t.Fatal(err)
	}
	store, err := Open(directory)
	if err != nil {
		t.Fatal(err)
	}
	if store.Config.SSHUser != "admin" {
		t.Fatalf("unexpected ssh user %q", store.Config.SSHUser)
	}
}

// INVENTORY: state.4.1
func TestSaveConfigMode(t *testing.T) {
	store, directory := openStore(t)
	if err := store.SaveConfig(); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(filepath.Join(directory, ConfigFile))
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("unexpected mode %o", info.Mode().Perm())
	}
}

// INVENTORY: state.4.2
func TestSecondSaveReplacesTheContent(t *testing.T) {
	store, directory := openStore(t)
	store.Config.Kind = "live"
	if err := store.SaveConfig(); err != nil {
		t.Fatal(err)
	}
	store.Config.Kind = "installed"
	if err := store.SaveConfig(); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(directory, ConfigFile))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), `"kind": "installed"`) || strings.Contains(string(data), `"kind": "live"`) {
		t.Fatalf("unexpected config: %s", data)
	}
}

// INVENTORY: state.4.3
func TestSavedJSONIsIndented(t *testing.T) {
	store, directory := openStore(t)
	if err := store.SaveConfig(); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(directory, ConfigFile))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "\n  \"kind\"") {
		t.Fatalf("config is not indented with two spaces: %s", data)
	}
	if !strings.HasSuffix(string(data), "\n") {
		t.Fatal("config does not end with a newline")
	}
}

// INVENTORY: state.4.4
func TestSaveConfigInReadOnlyDirectory(t *testing.T) {
	store, directory := openStore(t)
	if err := os.Chmod(directory, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(directory, 0o700) })
	if err := store.SaveConfig(); err == nil {
		t.Fatal("save into a read-only directory succeeded")
	}
}

// INVENTORY: state.4.5
func TestFailedSaveLeavesNoTemporaryFile(t *testing.T) {
	store, directory := openStore(t)
	store.Config.Kind = "live"
	if err := store.SaveConfig(); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(filepath.Join(directory, ConfigFile))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(directory, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(directory, 0o700) })
	if err := store.SaveConfig(); err == nil {
		t.Fatal("save succeeded")
	}
	after, err := os.ReadFile(filepath.Join(directory, ConfigFile))
	if err != nil {
		t.Fatal(err)
	}
	if string(after) != string(before) {
		t.Fatal("old config changed")
	}
	matches, err := filepath.Glob(filepath.Join(directory, ".tmp-*"))
	if err != nil {
		t.Fatal(err)
	}
	if len(matches) != 0 {
		t.Fatalf("temporary files left: %v", matches)
	}
}

func configKeys(t *testing.T, value any) map[string]json.RawMessage {
	t.Helper()
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		t.Fatal(err)
	}
	return fields
}

// INVENTORY: state.5.1
func TestConfigSchemaKeys(t *testing.T) {
	fields := configKeys(t, DefaultConfig())
	for _, key := range []string{"kind", "infoPort", "controlPort", "discovery", "trustedNetworks", "publicIpUrl", "pamService", "account", "sshUser", "sshPort", "webGui", "webGuiPort", "serverWeb", "serverWebPort", "magicRollback"} {
		if _, ok := fields[key]; !ok {
			t.Fatalf("missing key %q", key)
		}
	}
}

// INVENTORY: state.5.2
func TestDiscoverySchemaKeys(t *testing.T) {
	fields := configKeys(t, DefaultConfig().Discovery)
	for _, key := range []string{"auto", "ranges", "interval", "timeout", "workers"} {
		if _, ok := fields[key]; !ok {
			t.Fatalf("missing key %q", key)
		}
	}
}

// INVENTORY: state.5.3
func TestMagicRollbackSchemaKeys(t *testing.T) {
	fields := configKeys(t, DefaultConfig().MagicRollback)
	for _, key := range []string{"enable", "mode", "automaticTimeout", "manualTimeout"} {
		if _, ok := fields[key]; !ok {
			t.Fatalf("missing key %q", key)
		}
	}
}

func TestRemoteConfigDefaults(t *testing.T) {
	config := DefaultConfig().Remote
	if config.Enable || !config.Clipboard || config.IdleTimeout != 120 || config.Capture != "kms" {
		t.Fatalf("unexpected remote defaults: %+v", config)
	}
}

// INVENTORY: state.5.4
func TestConfigRoundTrip(t *testing.T) {
	store, directory := openStore(t)
	store.Config = Config{
		Kind:               "live",
		InfoPort:           6060,
		ControlPort:        6061,
		Discovery:          DiscoveryConfig{Auto: false, Ranges: []string{"10.0.0.0/24"}, Interval: 15, Timeout: 5, Workers: 8},
		TrustedNetworks:    []string{"10.0.0.0/8"},
		PublicIPURL:        "http://example.invalid/ip",
		PAMService:         "custom-pam",
		Account:            "alice",
		SSHUser:            "ops",
		SSHPort:            2222,
		WebGUI:             true,
		WebGUIPort:         9123,
		AuthorizedKeysFile: filepath.Join(directory, "authorized"),
		ISOSource:          "github:example/iso",
		MagicRollback:      MagicRollbackConfig{Enable: false, Mode: "manual", AutomaticTimeout: 45, ManualTimeout: 900},
		Remote:             RemoteConfig{Enable: false, Clipboard: true, IdleTimeout: 120, Capture: "kms"},
		Server:             DefaultConfig().Server,
	}
	if err := store.SaveConfig(); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(directory)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(reopened.Config, store.Config) {
		t.Fatalf("config changed: %+v", reopened.Config)
	}
}

// INVENTORY: state.6.1
func TestDefaultConfigBasic(t *testing.T) {
	config := DefaultConfig()
	if config.Kind != "installed" || config.InfoPort != 5060 || config.ControlPort != 5061 {
		t.Fatalf("unexpected defaults: %+v", config)
	}
}

// INVENTORY: state.6.2
func TestDefaultDiscoveryConfig(t *testing.T) {
	config := DefaultConfig().Discovery
	if !config.Auto || config.Interval != 60 || config.Timeout != 2 || config.Workers != 64 {
		t.Fatalf("unexpected discovery defaults: %+v", config)
	}
}

// INVENTORY: state.6.3
func TestDefaultAccountConfig(t *testing.T) {
	config := DefaultConfig()
	if config.PAMService != "nixconnect" || config.Account != "nixos" || config.SSHUser != "nixos" || config.SSHPort != 22 {
		t.Fatalf("unexpected account defaults: %+v", config)
	}
}

// INVENTORY: state.6.4
func TestDefaultMagicRollbackConfig(t *testing.T) {
	config := DefaultConfig().MagicRollback
	if !config.Enable || config.Mode != "automatic" || config.AutomaticTimeout != 60 || config.ManualTimeout != 600 {
		t.Fatalf("unexpected magic defaults: %+v", config)
	}
}

// INVENTORY: state.7.1
func TestNormalizeEmptyKind(t *testing.T) {
	config := Config{}
	config.Normalize()
	if config.Kind != "installed" {
		t.Fatalf("unexpected kind %q", config.Kind)
	}
}

// INVENTORY: state.7.2
func TestNormalizeZeroPorts(t *testing.T) {
	config := Config{}
	config.Normalize()
	if config.InfoPort != 5060 || config.ControlPort != 5061 {
		t.Fatalf("unexpected ports %d %d", config.InfoPort, config.ControlPort)
	}
}

// INVENTORY: module.20.3
// INVENTORY: state.7.3
func TestNormalizeDiscoveryValues(t *testing.T) {
	config := Config{Discovery: DiscoveryConfig{Interval: -1, Timeout: 0, Workers: -5}}
	config.Normalize()
	if config.Discovery.Interval != 60 || config.Discovery.Timeout != 2 || config.Discovery.Workers != 64 {
		t.Fatalf("unexpected discovery: %+v", config.Discovery)
	}
}

// INVENTORY: module.13.4
// INVENTORY: state.7.4
func TestNormalizeAccountValues(t *testing.T) {
	config := Config{}
	config.Normalize()
	if config.PAMService != "nixconnect" || config.Account != "nixos" {
		t.Fatalf("unexpected account values: %+v", config)
	}
}

// INVENTORY: state.7.6
func TestNormalizeSSHPort(t *testing.T) {
	config := Config{}
	config.Normalize()
	if config.SSHPort != 22 {
		t.Fatalf("zero port became %d", config.SSHPort)
	}
	config = Config{SSHPort: -1}
	config.Normalize()
	if config.SSHPort != -1 {
		t.Fatalf("negative port became %d", config.SSHPort)
	}
}

// INVENTORY: state.7.7
func TestNormalizeMagicRollbackValues(t *testing.T) {
	config := Config{MagicRollback: MagicRollbackConfig{}}
	config.Normalize()
	if config.MagicRollback.Mode != "automatic" || config.MagicRollback.AutomaticTimeout != 60 || config.MagicRollback.ManualTimeout != 600 {
		t.Fatalf("unexpected magic: %+v", config.MagicRollback)
	}
}

// INVENTORY: state.13.1
func TestMissingRegistrationIsZero(t *testing.T) {
	store, _ := openStore(t)
	if store.Registration.Registered() {
		t.Fatalf("unexpected registration: %+v", store.Registration)
	}
}

// INVENTORY: state.13.3
func TestRegistrationFileMode(t *testing.T) {
	store, directory := openStore(t)
	store.Registration.Apply("repo", "main", "host", true, "", "rev")
	if err := store.SaveRegistration(); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(filepath.Join(directory, RegistrationFile))
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("unexpected mode %o", info.Mode().Perm())
	}
}

// INVENTORY: state.13.4
func TestMalformedRegistrationIsRejected(t *testing.T) {
	directory := filepath.Join(t.TempDir(), "state")
	if err := os.MkdirAll(directory, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(directory, RegistrationFile), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(directory); err == nil {
		t.Fatal("malformed registration was accepted")
	}
}

// INVENTORY: state.13.5
func TestUnregisteredSaveRoundTrip(t *testing.T) {
	store, directory := openStore(t)
	if err := store.SaveRegistration(); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(directory)
	if err != nil {
		t.Fatal(err)
	}
	if reopened.Registration.Registered() {
		t.Fatalf("unexpected registration: %+v", reopened.Registration)
	}
}

// INVENTORY: state.14.1
func TestMissingTrustIsEmpty(t *testing.T) {
	store, _ := openStore(t)
	snapshot := store.Trust.Snapshot()
	if len(snapshot.Managers) != 0 || len(snapshot.Targets) != 0 {
		t.Fatalf("unexpected trust: %+v", snapshot)
	}
}

// INVENTORY: state.14.3
func TestTrustFileMode(t *testing.T) {
	store, directory := openStore(t)
	store.Trust.AddTarget(trust.Target{Fingerprint: "peer", Hostname: "peer"})
	if err := store.SaveTrust(); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(filepath.Join(directory, TrustFile))
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("unexpected mode %o", info.Mode().Perm())
	}
}

// INVENTORY: state.14.4
func TestMalformedTrustIsRejected(t *testing.T) {
	directory := filepath.Join(t.TempDir(), "state")
	if err := os.MkdirAll(directory, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(directory, TrustFile), []byte("not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(directory); err == nil {
		t.Fatal("malformed trust was accepted")
	}
}

// INVENTORY: state.14.5
func TestTrustRoundTrip(t *testing.T) {
	store, directory := openStore(t)
	added := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	store.Trust.AddTarget(trust.Target{
		Fingerprint: "peer",
		PublicKey:   "ssh-ed25519 KEY",
		Hostname:    "peer",
		Address:     "10.0.0.1",
		AddedAt:     added,
	})
	if err := store.SaveTrust(); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(directory)
	if err != nil {
		t.Fatal(err)
	}
	record, ok := reopened.Trust.Target("peer")
	if !ok {
		t.Fatal("target was not loaded")
	}
	if record.PublicKey != "ssh-ed25519 KEY" || record.Hostname != "peer" || record.Address != "10.0.0.1" || !record.AddedAt.Equal(added) {
		t.Fatalf("unexpected record: %+v", record)
	}
}

// INVENTORY: state.15.1
func TestJobDir(t *testing.T) {
	store := &Store{Dir: "/srv/nc"}
	if got := store.JobDir("abc"); got != "/srv/nc/jobs/abc" {
		t.Fatalf("unexpected path %q", got)
	}
}

// INVENTORY: module.8.5
func TestSavedConfigRecordsACustomInfoPort(t *testing.T) {
	store, directory := openStore(t)
	store.Config.InfoPort = 6100
	if err := store.SaveConfig(); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(directory, ConfigFile))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), `"infoPort": 6100`) {
		t.Fatalf("unexpected config: %s", data)
	}
}

// INVENTORY: state.15.2
func TestJobDirUsesJoin(t *testing.T) {
	store := &Store{Dir: "/srv/nc/"}
	want := filepath.Join("/srv/nc/", JobsDir, "abc")
	if got := store.JobDir("abc"); got != want {
		t.Fatalf("unexpected path %q, want %q", got, want)
	}
}

// INVENTORY: state.15.3
func TestJobDirWithEmptyID(t *testing.T) {
	store := &Store{Dir: "/srv/nc"}
	if got := store.JobDir(""); got != "/srv/nc/jobs" {
		t.Fatalf("unexpected path %q", got)
	}
}

// INVENTORY: state.16.1
func TestAtomicWriteLeavesNoTemporaryFile(t *testing.T) {
	store, directory := openStore(t)
	if err := store.SaveConfig(); err != nil {
		t.Fatal(err)
	}
	matches, err := filepath.Glob(filepath.Join(directory, ".tmp-*"))
	if err != nil {
		t.Fatal(err)
	}
	if len(matches) != 0 {
		t.Fatalf("temporary files left: %v", matches)
	}
}

// INVENTORY: state.16.2
func TestAtomicWriteUsesTheRequestedMode(t *testing.T) {
	store, directory := openStore(t)
	if err := store.SaveConfig(); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(filepath.Join(directory, ConfigFile))
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("unexpected mode %o", info.Mode().Perm())
	}
}

// INVENTORY: state.16.3
func TestAtomicWriteProducesACompleteFile(t *testing.T) {
	store, directory := openStore(t)
	for index := 0; index < 5; index++ {
		store.Config.InfoPort = 6000 + index
		if err := store.SaveConfig(); err != nil {
			t.Fatal(err)
		}
		data, err := os.ReadFile(filepath.Join(directory, ConfigFile))
		if err != nil {
			t.Fatal(err)
		}
		var decoded Config
		if err := json.Unmarshal(data, &decoded); err != nil {
			t.Fatalf("partial file: %v", err)
		}
	}
}

// INVENTORY: state.16.4
func TestAtomicReplace(t *testing.T) {
	store, directory := openStore(t)
	store.Config.Kind = "live"
	if err := store.SaveConfig(); err != nil {
		t.Fatal(err)
	}
	store.Config.Kind = "installed"
	if err := store.SaveConfig(); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(directory, ConfigFile))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), `"kind": "installed"`) {
		t.Fatalf("unexpected config: %s", data)
	}
}

// INVENTORY: state.16.5
func TestAtomicCleanupOnRenameFailure(t *testing.T) {
	store, directory := openStore(t)
	path := filepath.Join(directory, ConfigFile)
	if err := os.Mkdir(path, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := store.SaveConfig(); err == nil {
		t.Fatal("save onto a directory succeeded")
	}
	matches, err := filepath.Glob(filepath.Join(directory, ".tmp-*"))
	if err != nil {
		t.Fatal(err)
	}
	if len(matches) != 0 {
		t.Fatalf("temporary files left: %v", matches)
	}
}

// INVENTORY: state.16.6
func TestFailedWriteKeepsOldContent(t *testing.T) {
	store, directory := openStore(t)
	published := filepath.Join(t.TempDir(), "config.json")
	store.Dir = filepath.Dir(published)
	if err := store.SaveConfig(); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(published)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(filepath.Dir(published), 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(filepath.Dir(published), 0o700) })
	if err := store.SaveConfig(); err == nil {
		t.Fatal("save succeeded")
	}
	after, err := os.ReadFile(published)
	if err != nil {
		t.Fatal(err)
	}
	if string(after) != string(before) {
		t.Fatal("old content changed")
	}
	_ = directory
}

// INVENTORY: state.17.1
func TestOpenUncreatableDirectory(t *testing.T) {
	store, err := Open("/proc/nonexistent/state")
	if err == nil || store != nil {
		t.Fatalf("unexpected result %v %v", store, err)
	}
}

// INVENTORY: state.17.2
func TestJobsPathAsAFileIsFatal(t *testing.T) {
	directory := filepath.Join(t.TempDir(), "state")
	if err := os.MkdirAll(directory, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(directory, JobsDir), []byte("file"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(directory); err == nil {
		t.Fatal("Open accepted a file at the jobs path")
	}
}

// INVENTORY: state.17.3
func TestLoadFailuresAreFatal(t *testing.T) {
	cases := map[string]string{
		ConfigFile:       "{",
		RegistrationFile: "{",
		TrustFile:        "not json",
	}
	for name, content := range cases {
		directory := filepath.Join(t.TempDir(), "state")
		if err := os.MkdirAll(directory, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(directory, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := Open(directory); err == nil {
			t.Fatalf("%s failure was accepted", name)
		}
	}
}

// INVENTORY: state.17.4
func TestConfigErrorText(t *testing.T) {
	directory := filepath.Join(t.TempDir(), "state")
	if err := os.MkdirAll(directory, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(directory, ConfigFile), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := Open(directory)
	if err == nil || !strings.HasPrefix(err.Error(), "state: parse config.json:") {
		t.Fatalf("unexpected error: %v", err)
	}
}

// INVENTORY: state.17.5
func TestPartialStateIsReused(t *testing.T) {
	store, directory := openStore(t)
	fingerprint := store.Identity.Fingerprint()
	if err := os.WriteFile(filepath.Join(directory, RegistrationFile), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(directory); err == nil {
		t.Fatal("malformed registration was accepted")
	}
	if err := os.Remove(filepath.Join(directory, RegistrationFile)); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(directory)
	if err != nil {
		t.Fatal(err)
	}
	if reopened.Identity.Fingerprint() != fingerprint {
		t.Fatal("identity was regenerated")
	}
}
