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

func TestISOPrepairedModuleEmbedsOnlyTheManagementKey(t *testing.T) {
	module := ISOPrepairedModule(ISOSpec{
		AdminAuthorizedKey: "ssh-ed25519 AAAA",
	})
	for _, expected := range []string{
		`adminAuthorizedKey = lib.mkForce "ssh-ed25519 AAAA"`,
	} {
		if !strings.Contains(module, expected) {
			t.Fatalf("module is missing %q:\n%s", expected, module)
		}
	}
	for _, unexpected := range []string{"prepairedFingerprint", "prepairedPublicKey", "adminAuthorizedKeyFile"} {
		if strings.Contains(module, unexpected) {
			t.Fatalf("module still sets %q:\n%s", unexpected, module)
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

func TestFlakeReference(t *testing.T) {
	cases := map[string]string{
		"https://github.com/SDG-Den/ojuny-ci-server-test":           "github:SDG-Den/ojuny-ci-server-test",
		"https://github.com/SDG-Den/ojuny-ci-server-test.git":       "github:SDG-Den/ojuny-ci-server-test",
		"https://github.com/SDG-Den/ojuny-ci-server-test/tree/main": "github:SDG-Den/ojuny-ci-server-test/main",
		"https://gitlab.com/SDG-Den/ojuny-ci-server-test":           "gitlab:SDG-Den/ojuny-ci-server-test",
		"github:SDG-Den/ojuny-ci-server-test":                       "github:SDG-Den/ojuny-ci-server-test",
		"path:/home/den/repos/ojuny-ci-server-test":                 "path:/home/den/repos/ojuny-ci-server-test",
		"https://example.invalid/flake.tar.gz":                      "https://example.invalid/flake.tar.gz",
	}
	for input, expected := range cases {
		if got := FlakeReference(input); got != expected {
			t.Fatalf("FlakeReference(%q) = %q, want %q", input, got, expected)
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
