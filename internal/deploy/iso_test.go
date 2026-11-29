package deploy

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestISOWrapperUsesTheConfiguredURL(t *testing.T) {
	wrapper := ISOWrapper(ISOSpec{Flake: "github:ojuny-project/nix-connect#deploytarget"})
	if !strings.Contains(wrapper, `inputs.template.url = "github:ojuny-project/nix-connect";`) {
		t.Fatalf("wrapper is missing the flake URL:\n%s", wrapper)
	}
	if !strings.Contains(wrapper, "template.nixosConfigurations.deploytarget.extendModules") {
		t.Fatalf("wrapper does not extend deploytarget:\n%s", wrapper)
	}
}

func TestISOPrepairedModuleUsesForce(t *testing.T) {
	module := ISOPrepairedModule(ISOSpec{
		Fingerprint:        "fingerprint",
		PublicKey:          "public-key",
		AdminAuthorizedKey: "ssh-ed25519 AAAA",
	})
	for _, expected := range []string{
		`prepairedFingerprint = lib.mkForce "fingerprint"`,
		`prepairedPublicKey = lib.mkForce "public-key"`,
		`adminAuthorizedKey = lib.mkForce "ssh-ed25519 AAAA"`,
		`adminAuthorizedKeyFile = lib.mkForce ""`,
	} {
		if !strings.Contains(module, expected) {
			t.Fatalf("module is missing %q:\n%s", expected, module)
		}
	}
}

func TestWriteISOWrapper(t *testing.T) {
	directory := t.TempDir()
	if err := WriteISOWrapper(directory, ISOSpec{Flake: "path:/tmp/nix-connect"}); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"flake.nix", "prepaired.nix"} {
		if _, err := os.Stat(filepath.Join(directory, name)); err != nil {
			t.Fatal(err)
		}
	}
}

func TestNormalizeISOFlake(t *testing.T) {
	if got := NormalizeISOFlake(" github:example/nix-connect#deploytarget "); got != "github:example/nix-connect" {
		t.Fatalf("unexpected normalized flake %q", got)
	}
	if got := NormalizeISOFlake("path:/tmp/flake"); got != "path:/tmp/flake" {
		t.Fatalf("path flake was changed: %q", got)
	}
}
