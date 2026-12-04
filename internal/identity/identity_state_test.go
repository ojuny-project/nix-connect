package identity_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/ojuny-project/nix-connect/internal/state"
)

// INVENTORY: identity.1.3
func TestStateStoresIdentityInItsOwnSubdirectory(t *testing.T) {
	directory := filepath.Join(t.TempDir(), "state")
	if _, err := state.Open(directory); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"identity.key", "identity.pub"} {
		path := filepath.Join(directory, "identity", name)
		if _, err := os.Stat(path); err != nil {
			t.Fatalf("missing %s: %v", path, err)
		}
	}
}
