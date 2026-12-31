package state

import (
	"crypto"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/ojuny-project/nix-connect/internal/identity"
	"github.com/ojuny-project/nix-connect/internal/registration"
	"github.com/ojuny-project/nix-connect/internal/trust"
	"github.com/ojuny-project/nix-connect/internal/vpn"
)

const (
	ConfigFile             = "config.json"
	RegistrationFile       = "registration.json"
	TrustFile              = "trust.json"
	ServerAssociationFile  = "server.json"
	ManagerDevicesFile     = "manager_devices.json"
	AdminKeyFile           = "admin_ssh.key"
	AdminPublicKeyFile     = "admin_ssh.pub"
	AuthorizedManagersFile = "admin_authorized_keys"
	ManagementDir          = "management"
	SelectedKeyFile        = "management/selected"
	ManagementKeySuffix    = ".key"
	JobsDir                = "jobs"
	ISOdir                 = "iso"
	// DefaultISOSource is the deploytarget ISO template used until the local
	// operator changes it at runtime.
	DefaultISOSource = "github:ojuny-project/nix-connect"
)

type DiscoveryConfig struct {
	Auto     bool     `json:"auto"`
	Ranges   []string `json:"ranges"`
	Interval int      `json:"interval"`
	Timeout  int      `json:"timeout"`
	Workers  int      `json:"workers"`
}

type MagicRollbackConfig struct {
	Enable           bool   `json:"enable"`
	Mode             string `json:"mode"`
	AutomaticTimeout int    `json:"automaticTimeout"`
	ManualTimeout    int    `json:"manualTimeout"`
}

type RemoteConfig struct {
	Enable         bool   `json:"enable"`
	Clipboard      bool   `json:"clipboard"`
	AutoAcceptCast bool   `json:"autoAcceptCast"`
	IdleTimeout    int    `json:"idleTimeout"`
	Capture        string `json:"capture"`
	Output         string `json:"output"`
}

type ServerModeConfig struct {
	Enable           bool              `json:"enable"`
	ClientEnable     bool              `json:"clientEnable"`
	VPNInterface     string            `json:"vpnInterface"`
	VPNSocket        string            `json:"vpnSocket"`
	DirectoryPort    int               `json:"directoryPort"`
	ExtraTraffic     []vpn.TrafficPort `json:"extraTraffic,omitempty"`
	MaintainInterval int               `json:"maintainInterval"`
}

// ServerAssociation is the client-side record of a server VPN join.
type ServerAssociation struct {
	ServerID              string            `json:"serverId"`
	ServerIdentityKey     string            `json:"serverIdentityKey"`
	PrimaryKeyFingerprint string            `json:"primaryKeyFingerprint"`
	VPNPublicKey          string            `json:"vpnPublicKey"`
	EndpointHost          string            `json:"endpointHost"`
	EndpointPort          int               `json:"endpointPort"`
	OverlayAddress        string            `json:"overlayAddress"`
	OverlayCIDR           string            `json:"overlayCidr"`
	ServerAddress         string            `json:"serverAddress"`
	DirectoryPort         int               `json:"directoryPort"`
	InfoPort              int               `json:"infoPort"`
	ControlPort           int               `json:"controlPort"`
	SSHPort               int               `json:"sshPort"`
	Traffic               []vpn.TrafficPort `json:"traffic,omitempty"`
	ClientPrivateKey      string            `json:"clientPrivateKey"`
	JoinedAt              time.Time         `json:"joinedAt"`
}

// ManagerDevice is a remembered device that authenticated as a server manager.
type ManagerDevice struct {
	Fingerprint   string    `json:"fingerprint"`
	Hostname      string    `json:"hostname,omitempty"`
	Model         string    `json:"model,omitempty"`
	Kind          string    `json:"kind,omitempty"`
	Address       string    `json:"address,omitempty"`
	LocalAddress  string    `json:"localAddress,omitempty"`
	VPNAddress    string    `json:"vpnAddress,omitempty"`
	SSHPort       int       `json:"sshPort,omitempty"`
	ControlPort   int       `json:"controlPort,omitempty"`
	WebGUI        bool      `json:"webGui,omitempty"`
	WebGUIPort    int       `json:"webGuiPort,omitempty"`
	ServerWeb     bool      `json:"serverWeb,omitempty"`
	ServerWebPort int       `json:"serverWebPort,omitempty"`
	Registered    bool      `json:"registered,omitempty"`
	Capabilities  []string  `json:"capabilities,omitempty"`
	Job           string    `json:"job,omitempty"`
	LastSeen      time.Time `json:"lastSeen,omitempty"`
}

type Config struct {
	Kind               string              `json:"kind"`
	InfoPort           int                 `json:"infoPort"`
	ControlPort        int                 `json:"controlPort"`
	Discovery          DiscoveryConfig     `json:"discovery"`
	TrustedNetworks    []string            `json:"trustedNetworks"`
	PublicIPURL        string              `json:"publicIpUrl"`
	PAMService         string              `json:"pamService"`
	Account            string              `json:"account"`
	SSHUser            string              `json:"sshUser"`
	SSHPort            int                 `json:"sshPort"`
	WebGUI             bool                `json:"webGui"`
	WebGUIPort         int                 `json:"webGuiPort"`
	ServerWeb          bool                `json:"serverWeb"`
	ServerWebPort      int                 `json:"serverWebPort"`
	AuthorizedKeysFile string              `json:"authorizedKeysFile,omitempty"`
	ISOSource          string              `json:"isoSource,omitempty"`
	MagicRollback      MagicRollbackConfig `json:"magicRollback"`
	Remote             RemoteConfig        `json:"remote"`
	Server             ServerModeConfig    `json:"server"`
}

func DefaultConfig() Config {
	return Config{
		Kind:        "installed",
		InfoPort:    5060,
		ControlPort: 5061,
		Discovery: DiscoveryConfig{
			Auto:     true,
			Interval: 60,
			Timeout:  2,
			Workers:  64,
		},
		PAMService: "nixconnect",
		Account:    "nixos",
		SSHUser:    "nixos",
		SSHPort:    22,
		WebGUIPort: 8787,
		ISOSource:  DefaultISOSource,
		MagicRollback: MagicRollbackConfig{
			Enable:           true,
			Mode:             "automatic",
			AutomaticTimeout: 60,
			ManualTimeout:    600,
		},
		Remote: RemoteConfig{
			Clipboard:   true,
			IdleTimeout: 120,
			Capture:     "kms",
		},
		Server: ServerModeConfig{
			VPNInterface:     vpn.DefaultInterface,
			VPNSocket:        "/run/nix-connect/vpn.sock",
			DirectoryPort:    vpn.DefaultDirectoryPort,
			MaintainInterval: 10,
		},
	}
}

func (c *Config) Normalize() {
	defaults := DefaultConfig()
	if c.Kind == "" {
		c.Kind = defaults.Kind
	}
	if c.InfoPort == 0 {
		c.InfoPort = defaults.InfoPort
	}
	if c.ControlPort == 0 {
		c.ControlPort = defaults.ControlPort
	}
	if c.Discovery.Interval <= 0 {
		c.Discovery.Interval = defaults.Discovery.Interval
	}
	if c.Discovery.Timeout <= 0 {
		c.Discovery.Timeout = defaults.Discovery.Timeout
	}
	if c.Discovery.Workers <= 0 {
		c.Discovery.Workers = defaults.Discovery.Workers
	}
	if c.PAMService == "" {
		c.PAMService = defaults.PAMService
	}
	if c.Account == "" {
		c.Account = defaults.Account
	}
	if c.SSHUser == "" {
		c.SSHUser = c.Account
	}
	if c.SSHPort == 0 {
		c.SSHPort = defaults.SSHPort
	}
	if c.WebGUIPort <= 0 {
		c.WebGUIPort = defaults.WebGUIPort
	}
	if c.ISOSource == "" {
		c.ISOSource = DefaultISOSource
	}
	if c.MagicRollback.Mode == "" {
		c.MagicRollback.Mode = defaults.MagicRollback.Mode
	}
	if c.MagicRollback.AutomaticTimeout <= 0 {
		c.MagicRollback.AutomaticTimeout = defaults.MagicRollback.AutomaticTimeout
	}
	if c.MagicRollback.ManualTimeout <= 0 {
		c.MagicRollback.ManualTimeout = defaults.MagicRollback.ManualTimeout
	}
	if c.Remote.IdleTimeout <= 0 {
		c.Remote.IdleTimeout = defaults.Remote.IdleTimeout
	}
	if c.Remote.Capture == "" {
		c.Remote.Capture = defaults.Remote.Capture
	}
	if c.Server.VPNInterface == "" {
		c.Server.VPNInterface = defaults.Server.VPNInterface
	}
	if c.Server.VPNSocket == "" {
		c.Server.VPNSocket = "/run/nix-connect/vpn.sock"
	}
	if c.Server.DirectoryPort <= 0 {
		c.Server.DirectoryPort = defaults.Server.DirectoryPort
	}
	if c.Server.MaintainInterval <= 0 {
		c.Server.MaintainInterval = defaults.Server.MaintainInterval
	}
}

// KeyInfo describes one management key held by this device.
type KeyInfo struct {
	Fingerprint string    `json:"fingerprint"`
	PublicKey   string    `json:"publicKey"`
	Selected    bool      `json:"selected"`
	AddedAt     time.Time `json:"addedAt,omitempty"`
}

type Store struct {
	Dir               string
	Config            Config
	Identity          *identity.Identity
	Registration      registration.Record
	ServerAssociation ServerAssociation
	Trust             *trust.Store

	keys           map[string]ed25519.PrivateKey
	added          map[string]time.Time
	selected       string
	managerDevices map[string]ManagerDevice

	mutex sync.Mutex
}

func Open(dir string) (*Store, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Join(dir, JobsDir), 0o700); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Join(dir, ISOdir), 0o700); err != nil {
		return nil, err
	}

	store := &Store{
		Dir:            dir,
		Trust:          trust.New(),
		keys:           make(map[string]ed25519.PrivateKey),
		added:          make(map[string]time.Time),
		managerDevices: make(map[string]ManagerDevice),
	}
	if err := store.loadConfig(); err != nil {
		return nil, err
	}
	if store.Config.AuthorizedKeysFile == "" {
		store.Config.AuthorizedKeysFile = filepath.Join(dir, AuthorizedManagersFile)
	}
	device, err := identity.LoadOrCreate(filepath.Join(dir, "identity"))
	if err != nil {
		return nil, err
	}
	store.Identity = device
	if err := store.loadManagementKeys(); err != nil {
		return nil, err
	}
	if err := store.loadRegistration(); err != nil {
		return nil, err
	}
	if err := store.loadServerAssociation(); err != nil {
		return nil, err
	}
	if err := store.loadManagerDevices(); err != nil {
		return nil, err
	}
	if err := store.loadTrust(); err != nil {
		return nil, err
	}
	if err := store.seedManagers(); err != nil {
		return nil, err
	}
	if err := store.RewriteAuthorizedKeys(); err != nil {
		return nil, err
	}
	return store, nil
}

func (s *Store) loadConfig() error {
	s.Config = DefaultConfig()
	path := filepath.Join(s.Dir, ConfigFile)
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if err := json.Unmarshal(data, &s.Config); err != nil {
		return fmt.Errorf("state: parse %s: %w", ConfigFile, err)
	}
	s.Config.Normalize()
	return nil
}

func (s *Store) SaveConfig() error {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	return writeJSON(filepath.Join(s.Dir, ConfigFile), s.Config, 0o600)
}

func (s *Store) loadServerAssociation() error {
	path := filepath.Join(s.Dir, ServerAssociationFile)
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if err := json.Unmarshal(data, &s.ServerAssociation); err != nil {
		return fmt.Errorf("state: parse %s: %w", ServerAssociationFile, err)
	}
	return nil
}

// SaveServerAssociation persists the client server association with restricted permissions.
func (s *Store) SaveServerAssociation(association ServerAssociation) error {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	path := filepath.Join(s.Dir, ServerAssociationFile)
	if err := writeJSON(path, association, 0o600); err != nil {
		return err
	}
	s.ServerAssociation = association
	return nil
}

// ClearServerAssociation removes the persisted client server association.
func (s *Store) ClearServerAssociation() error {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	path := filepath.Join(s.Dir, ServerAssociationFile)
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	s.ServerAssociation = ServerAssociation{}
	return nil
}

func (s *Store) loadManagerDevices() error {
	path := filepath.Join(s.Dir, ManagerDevicesFile)
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var records []ManagerDevice
	if err := json.Unmarshal(data, &records); err != nil {
		return fmt.Errorf("state: parse %s: %w", ManagerDevicesFile, err)
	}
	for _, record := range records {
		if record.Fingerprint != "" {
			s.managerDevices[record.Fingerprint] = record
		}
	}
	return nil
}

// IsManagerDevice reports whether a device has enrolled as a manager of the
// server on this node.
func (s *Store) IsManagerDevice(fingerprint string) bool {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	_, ok := s.managerDevices[fingerprint]
	return ok
}

func (s *Store) ManagerDevice(fingerprint string) (ManagerDevice, bool) {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	record, ok := s.managerDevices[fingerprint]
	return record, ok
}

func (s *Store) ListManagerDevices() []ManagerDevice {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	result := make([]ManagerDevice, 0, len(s.managerDevices))
	for _, record := range s.managerDevices {
		result = append(result, record)
	}
	sort.Slice(result, func(i, j int) bool {
		return result[i].Fingerprint < result[j].Fingerprint
	})
	return result
}

// SaveManagerDevice remembers a server manager device across scans.
func (s *Store) SaveManagerDevice(record ManagerDevice) error {
	if record.Fingerprint == "" {
		return errors.New("state: manager device fingerprint is required")
	}
	s.mutex.Lock()
	defer s.mutex.Unlock()
	s.managerDevices[record.Fingerprint] = record
	records := make([]ManagerDevice, 0, len(s.managerDevices))
	for _, entry := range s.managerDevices {
		records = append(records, entry)
	}
	sort.Slice(records, func(i, j int) bool {
		return records[i].Fingerprint < records[j].Fingerprint
	})
	return writeJSON(filepath.Join(s.Dir, ManagerDevicesFile), records, 0o600)
}

func (s *Store) loadManagementKeys() error {
	directory := filepath.Join(s.Dir, ManagementDir)
	if err := os.MkdirAll(directory, 0o700); err != nil {
		return err
	}
	entries, err := os.ReadDir(directory)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ManagementKeySuffix) {
			continue
		}
		path := filepath.Join(directory, entry.Name())
		private, err := readPrivateKey(path)
		if err != nil {
			return err
		}
		s.keys[sshFingerprint(private.Public())] = private
		if stat, err := entry.Info(); err == nil {
			s.added[sshFingerprint(private.Public())] = stat.ModTime().UTC()
		}
	}
	if len(s.keys) == 0 {
		if err := s.importLegacyKey(); err != nil {
			return err
		}
	}
	if len(s.keys) == 0 {
		if _, err := s.GenerateManagementKey(true); err != nil {
			return err
		}
	}
	selected, err := os.ReadFile(filepath.Join(s.Dir, SelectedKeyFile))
	if err == nil {
		candidate := strings.TrimSpace(string(selected))
		if _, ok := s.keys[candidate]; ok {
			s.selected = candidate
		}
	}
	if s.selected == "" {
		fingerprints := make([]string, 0, len(s.keys))
		for fingerprint := range s.keys {
			fingerprints = append(fingerprints, fingerprint)
		}
		sort.Strings(fingerprints)
		s.selected = fingerprints[0]
		if err := s.writeSelected(); err != nil {
			return err
		}
	}
	return s.writeAdminPublicKey()
}

func (s *Store) importLegacyKey() error {
	legacy := filepath.Join(s.Dir, AdminKeyFile)
	if _, err := os.Stat(legacy); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	private, err := readPrivateKey(legacy)
	if err != nil {
		return err
	}
	s.keys[sshFingerprint(private.Public())] = private
	s.added[sshFingerprint(private.Public())] = time.Now().UTC()
	if err := writeFile(filepath.Join(s.Dir, ManagementDir, keyFileName(private.Public())), encodePrivateKey(private), 0o400); err != nil {
		return err
	}
	s.selected = sshFingerprint(private.Public())
	if err := s.writeSelected(); err != nil {
		return err
	}
	return os.Rename(legacy, filepath.Join(s.Dir, ManagementDir, keyFileName(private.Public())+".migrated"))
}

func readPrivateKey(path string) (ed25519.PrivateKey, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return ParseManagementKeyPEM(data)
}

// ParseManagementKeyPEM decodes a PKCS#8 Ed25519 private key in PEM form.
func ParseManagementKeyPEM(data []byte) (ed25519.PrivateKey, error) {
	block, _ := pem.Decode(data)
	if block == nil {
		return nil, errors.New("state: invalid management key")
	}
	key, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return nil, err
	}
	private, ok := key.(ed25519.PrivateKey)
	if !ok {
		return nil, errors.New("state: management key is not Ed25519")
	}
	return private, nil
}

func encodePrivateKey(private ed25519.PrivateKey) []byte {
	der, err := x509.MarshalPKCS8PrivateKey(private)
	if err != nil {
		return nil
	}
	return pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})
}

func keyFileName(public crypto.PublicKey) string {
	ed, ok := public.(ed25519.PublicKey)
	if !ok {
		return ""
	}
	sum := sha256.Sum256(ed)
	return hex.EncodeToString(sum[:]) + ManagementKeySuffix
}

func sshFingerprint(public crypto.PublicKey) string {
	key, err := ssh.NewPublicKey(public)
	if err != nil {
		return ""
	}
	return ssh.FingerprintSHA256(key)
}

func authorizedKey(private ed25519.PrivateKey) (string, error) {
	public, err := ssh.NewPublicKey(private.Public())
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(ssh.MarshalAuthorizedKey(public))), nil
}

func (s *Store) writeSelected() error {
	return writeFile(filepath.Join(s.Dir, SelectedKeyFile), []byte(s.selected+"\n"), 0o600)
}

func (s *Store) writeAdminPublicKey() error {
	key, ok := s.keys[s.selected]
	if !ok {
		return errors.New("state: selected management key is missing")
	}
	line, err := authorizedKey(key)
	if err != nil {
		return err
	}
	return writeFile(filepath.Join(s.Dir, AdminPublicKeyFile), []byte(line+"\n"), 0o644)
}

func (s *Store) ManagementKeys() []KeyInfo {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	result := make([]KeyInfo, 0, len(s.keys))
	for fingerprint, private := range s.keys {
		line, err := authorizedKey(private)
		if err != nil {
			continue
		}
		result = append(result, KeyInfo{
			Fingerprint: fingerprint,
			PublicKey:   line,
			Selected:    fingerprint == s.selected,
			AddedAt:     s.added[fingerprint],
		})
	}
	sort.Slice(result, func(i, j int) bool {
		if result[i].Selected != result[j].Selected {
			return result[i].Selected
		}
		return result[i].Fingerprint < result[j].Fingerprint
	})
	return result
}

func (s *Store) SelectedFingerprint() string {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	return s.selected
}

func (s *Store) SelectedKey() (ed25519.PrivateKey, bool) {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	key, ok := s.keys[s.selected]
	return key, ok
}

func (s *Store) SelectedAuthorizedKey() (string, error) {
	key, ok := s.SelectedKey()
	if !ok {
		return "", errors.New("state: selected management key is missing")
	}
	return authorizedKey(key)
}

func (s *Store) SelectedSigner() (ssh.Signer, error) {
	key, ok := s.SelectedKey()
	if !ok {
		return nil, errors.New("state: selected management key is missing")
	}
	return ssh.NewSignerFromKey(key)
}

func (s *Store) ManagementSigners() ([]ssh.Signer, error) {
	privateKeys := s.ManagementPrivateKeys()
	result := make([]ssh.Signer, 0, len(privateKeys))
	for _, private := range privateKeys {
		signer, err := ssh.NewSignerFromKey(private)
		if err != nil {
			return nil, err
		}
		result = append(result, signer)
	}
	return result, nil
}

func (s *Store) ManagementPrivateKeys() []ed25519.PrivateKey {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	result := make([]ed25519.PrivateKey, 0, len(s.keys))
	fingerprints := make([]string, 0, len(s.keys))
	for fingerprint := range s.keys {
		fingerprints = append(fingerprints, fingerprint)
	}
	sort.Strings(fingerprints)
	for _, fingerprint := range fingerprints {
		result = append(result, s.keys[fingerprint])
	}
	return result
}

func (s *Store) HasManagementKey(fingerprint string) bool {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	_, ok := s.keys[fingerprint]
	return ok
}

func (s *Store) ManagementKeyPEM(fingerprint string) ([]byte, error) {
	private, ok := s.ManagementPrivateKey(fingerprint)
	if !ok {
		return nil, errors.New("state: unknown management key")
	}
	return encodePrivateKey(private), nil
}

func (s *Store) ManagementPrivateKey(fingerprint string) (ed25519.PrivateKey, bool) {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	key, ok := s.keys[fingerprint]
	return key, ok
}

// AddManagementKey stores a management private key. Selecting it also makes it
// the key used for pairing and ISO builds. Existing keys are never removed.
func (s *Store) AddManagementKey(private ed25519.PrivateKey, selectKey bool) (string, error) {
	if len(private) != ed25519.PrivateKeySize {
		return "", errors.New("state: invalid management key")
	}
	fingerprint := sshFingerprint(private.Public())
	s.mutex.Lock()
	defer s.mutex.Unlock()
	path := filepath.Join(s.Dir, ManagementDir, keyFileName(private.Public()))
	if err := writeFile(path, encodePrivateKey(private), 0o400); err != nil {
		return "", err
	}
	if _, existed := s.keys[fingerprint]; !existed {
		s.added[fingerprint] = time.Now().UTC()
	}
	s.keys[fingerprint] = private
	if selectKey {
		s.selected = fingerprint
		if err := s.writeSelected(); err != nil {
			return "", err
		}
		if err := s.writeAdminPublicKey(); err != nil {
			return "", err
		}
	}
	return fingerprint, nil
}

func (s *Store) GenerateManagementKey(selectKey bool) (string, error) {
	_, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return "", err
	}
	return s.AddManagementKey(private, selectKey)
}

func (s *Store) SelectManagementKey(fingerprint string) error {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	if _, ok := s.keys[fingerprint]; !ok {
		return errors.New("state: unknown management key")
	}
	s.selected = fingerprint
	if err := s.writeSelected(); err != nil {
		return err
	}
	return s.writeAdminPublicKey()
}

// OwnAuthorizedKeys returns the authorized_keys lines for every management key
// held by this device. They are always authorized for local SSH.
func (s *Store) OwnAuthorizedKeys() []string {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	result := make([]string, 0, len(s.keys))
	for _, private := range s.keys {
		line, err := authorizedKey(private)
		if err != nil {
			continue
		}
		result = append(result, line)
	}
	sort.Strings(result)
	return result
}

func (s *Store) AuthorizedKeysFile() string {
	path := strings.TrimSpace(s.Config.AuthorizedKeysFile)
	if path == "" {
		return filepath.Join(s.Dir, AuthorizedManagersFile)
	}
	return path
}

// SetAuthorizedKeysFile points the daemon at the file sshd reads. The module
// passes the same path it adds to services.openssh.authorizedKeysFiles.
func (s *Store) SetAuthorizedKeysFile(path string) error {
	path = strings.TrimSpace(path)
	if path == "" {
		return nil
	}
	s.Config.AuthorizedKeysFile = path
	if len(s.Trust.ListManagers()) == 0 {
		if err := s.seedManagers(); err != nil {
			return err
		}
	}
	return s.RewriteAuthorizedKeys()
}

// RewriteAuthorizedKeys writes the sshd authorized_keys file from the accepted
// manager keys plus this device's own keys. Panic leaves only the own keys.
func (s *Store) RewriteAuthorizedKeys() error {
	lines := make([]string, 0, 8)
	seen := make(map[string]bool)
	for _, manager := range s.Trust.ListManagers() {
		line := strings.TrimSpace(manager.PublicKey)
		if line == "" || seen[line] {
			continue
		}
		seen[line] = true
		lines = append(lines, line)
	}
	for _, line := range s.OwnAuthorizedKeys() {
		if seen[line] {
			continue
		}
		seen[line] = true
		lines = append(lines, line)
	}
	data := ""
	if len(lines) > 0 {
		data = strings.Join(lines, "\n") + "\n"
	}
	return writeFile(s.AuthorizedKeysFile(), []byte(data), 0o644)
}

// seedManagers imports accepted manager keys from the ISO seed files when no
// manager key is recorded yet. Keys held by this device are never imported.
// systemAuthorizedKeysDir is overridden in tests.
var systemAuthorizedKeysDir = filepath.Join("/etc", "ssh", "authorized_keys.d")

// RemoveSystemAuthorizedKeys drops the given management key lines from the
// per-account sshd file. Templates may have written the same key there, and
// panic must remove every path that still authorizes it.
func (s *Store) RemoveSystemAuthorizedKeys(lines []string) error {
	if len(lines) == 0 {
		return nil
	}
	account := strings.TrimSpace(s.Config.Account)
	if account == "" {
		return nil
	}
	path := filepath.Join(systemAuthorizedKeysDir, account)
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	remove := make(map[string]bool, len(lines))
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		remove[line] = true
		if fingerprint := sshKeyLineFingerprint(line); fingerprint != "" {
			remove[fingerprint] = true
		}
	}
	kept := make([]string, 0, 8)
	changed := false
	for _, line := range strings.Split(string(data), "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		if remove[trimmed] || remove[sshKeyLineFingerprint(trimmed)] {
			changed = true
			continue
		}
		kept = append(kept, line)
	}
	if !changed {
		return nil
	}
	content := ""
	if len(kept) > 0 {
		content = strings.Join(kept, "\n") + "\n"
	}
	return writeFile(path, []byte(content), 0o644)
}

func (s *Store) seedManagers() error {
	if len(s.Trust.ListManagers()) > 0 {
		return nil
	}
	own := make(map[string]bool)
	for _, line := range s.OwnAuthorizedKeys() {
		own[sshKeyLineFingerprint(line)] = true
	}
	changed := false
	for _, path := range []string{s.AuthorizedKeysFile(), filepath.Join(s.Dir, AdminPublicKeyFile)} {
		data, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		for _, line := range strings.Split(string(data), "\n") {
			line = strings.TrimSpace(line)
			if line == "" || strings.HasPrefix(line, "#") {
				continue
			}
			fingerprint := sshKeyLineFingerprint(line)
			if fingerprint == "" || own[fingerprint] || s.Trust.HasManager(fingerprint) {
				continue
			}
			s.Trust.AddManager(trust.Manager{
				Fingerprint: fingerprint,
				PublicKey:   line,
				Source:      "iso",
			})
			changed = true
		}
	}
	if !changed {
		return nil
	}
	return s.SaveTrust()
}

func sshKeyLineFingerprint(line string) string {
	public, _, _, _, err := ssh.ParseAuthorizedKey([]byte(line))
	if err != nil {
		return ""
	}
	return ssh.FingerprintSHA256(public)
}

func (s *Store) loadRegistration() error {
	path := filepath.Join(s.Dir, RegistrationFile)
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	return json.Unmarshal(data, &s.Registration)
}

func (s *Store) SaveRegistration() error {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	return writeJSON(filepath.Join(s.Dir, RegistrationFile), s.Registration, 0o600)
}

type legacyTrustRecord struct {
	Fingerprint string    `json:"fingerprint"`
	PublicKey   string    `json:"publicKey"`
	Hostname    string    `json:"hostname"`
	Address     string    `json:"address"`
	PairedAt    time.Time `json:"pairedAt"`
}

func (s *Store) loadTrust() error {
	path := filepath.Join(s.Dir, TrustFile)
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var snapshot trust.Snapshot
	if err := json.Unmarshal(data, &snapshot); err == nil && snapshot.Version >= trust.Version {
		s.Trust.Replace(snapshot)
		return nil
	}
	var legacy map[string]legacyTrustRecord
	if err := json.Unmarshal(data, &legacy); err != nil {
		return fmt.Errorf("state: parse %s: %w", TrustFile, err)
	}
	// The first model was mutual. A legacy record cannot be assigned a direction
	// without guessing, and guessing turns a former manager into a managed
	// device on a target. Keep the file for reference and start with an empty
	// directional store; devices are paired again explicitly.
	if err := os.Rename(path, filepath.Join(s.Dir, "trust.v1.json")); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	s.Trust.Replace(trust.Snapshot{
		Version:  trust.Version,
		Managers: make(map[string]trust.Manager),
		Targets:  make(map[string]trust.Target),
	})
	return s.SaveTrust()
}

func (s *Store) SaveTrust() error {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	snapshot := s.Trust.Snapshot()
	targets := make(map[string]trust.Target, len(snapshot.Targets))
	for fingerprint, target := range snapshot.Targets {
		if target.Kind == "live" {
			continue
		}
		targets[fingerprint] = target
	}
	snapshot.Targets = targets
	return writeJSON(filepath.Join(s.Dir, TrustFile), snapshot, 0o600)
}

func (s *Store) JobDir(id string) string {
	return filepath.Join(s.Dir, JobsDir, id)
}

func (s *Store) ISODir() string {
	return filepath.Join(s.Dir, ISOdir)
}

func writeJSON(path string, value any, mode os.FileMode) error {
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	return writeFile(path, data, mode)
}

func writeFile(path string, data []byte, mode os.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	temp, err := os.CreateTemp(dir, ".tmp-*")
	if err != nil {
		return err
	}
	tempName := temp.Name()
	defer os.Remove(tempName)

	if err := temp.Chmod(mode); err != nil {
		temp.Close()
		return err
	}
	if _, err := temp.Write(data); err != nil {
		temp.Close()
		return err
	}
	if err := temp.Sync(); err != nil {
		temp.Close()
		return err
	}
	if err := temp.Close(); err != nil {
		return err
	}
	return os.Rename(tempName, path)
}
