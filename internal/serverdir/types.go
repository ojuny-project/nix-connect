package serverdir

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/ojuny-project/nix-connect/internal/identity"
	"github.com/ojuny-project/nix-connect/internal/info"
)

const (
	Version = 1
	Path    = "/.nix-connect/v1/directory"
)

type Entry struct {
	ID       string    `json:"id"`
	Address  string    `json:"address"`
	Info     string    `json:"info"`
	LastSeen time.Time `json:"lastSeen"`
}

type Snapshot struct {
	Version   int     `json:"version"`
	ServerID  string  `json:"serverId"`
	Timestamp int64   `json:"timestamp"`
	Entries   []Entry `json:"entries"`
	Signature string  `json:"signature,omitempty"`
}

func unsignedBytes(snapshot Snapshot) ([]byte, error) {
	copy := snapshot
	copy.Signature = ""
	return json.Marshal(copy)
}

// SignSnapshot signs a directory snapshot with the server device identity.
func SignSnapshot(snapshot *Snapshot, private ed25519.PrivateKey) error {
	if len(private) != ed25519.PrivateKeySize {
		return errors.New("serverdir: invalid signing key")
	}
	if snapshot.Timestamp == 0 {
		snapshot.Timestamp = time.Now().Unix()
	}
	if snapshot.Version == 0 {
		snapshot.Version = Version
	}
	data, err := unsignedBytes(*snapshot)
	if err != nil {
		return err
	}
	snapshot.Signature = base64.StdEncoding.EncodeToString(ed25519.Sign(private, data))
	return nil
}

// VerifySnapshot verifies a snapshot signature against the server public key.
func VerifySnapshot(snapshot Snapshot, public ed25519.PublicKey) error {
	if snapshot.Version != Version {
		return fmt.Errorf("serverdir: unsupported version %d", snapshot.Version)
	}
	if len(public) != ed25519.PublicKeySize {
		return errors.New("serverdir: invalid server public key")
	}
	if snapshot.ServerID != "" && snapshot.ServerID != identity.Fingerprint(public) {
		return errors.New("serverdir: snapshot server id does not match key")
	}
	raw, err := base64.StdEncoding.DecodeString(snapshot.Signature)
	if err != nil || len(raw) != ed25519.SignatureSize {
		return errors.New("serverdir: invalid snapshot signature encoding")
	}
	data, err := unsignedBytes(snapshot)
	if err != nil {
		return err
	}
	if !ed25519.Verify(public, data, raw) {
		return errors.New("serverdir: snapshot signature verification failed")
	}
	return nil
}

// DecodeEntry verifies and decodes one embedded signed info payload.
func DecodeEntry(entry Entry) (info.Payload, error) {
	payload, err := info.Decode([]byte(entry.Info))
	if err != nil {
		return info.Payload{}, fmt.Errorf("serverdir: decode device info: %w", err)
	}
	if entry.ID != "" && payload.ID != entry.ID {
		return info.Payload{}, errors.New("serverdir: entry id does not match device payload")
	}
	if entry.Address == "" {
		return info.Payload{}, errors.New("serverdir: entry has no address")
	}
	return payload, nil
}
