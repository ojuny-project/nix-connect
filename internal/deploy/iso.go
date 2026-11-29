package deploy

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

type ISOSpec struct {
	Flake              string
	AdminAuthorizedKey string
}

func NormalizeISOFlake(value string) string {
	value = strings.TrimSpace(value)
	if index := strings.IndexByte(value, '#'); index >= 0 {
		value = strings.TrimSpace(value[:index])
	}
	return value
}

func ISOWrapper(spec ISOSpec) string {
	return fmt.Sprintf(`{
  inputs.template.url = %q;

  outputs = { self, template }: {
    nixosConfigurations.deploytarget =
      template.nixosConfigurations.deploytarget.extendModules {
        modules = [ ./prepaired.nix ];
      };
  };
}
`, NormalizeISOFlake(spec.Flake))
}

// ISOPrepairedModule compiles the management public key into the image. It is
// the only trust anchor the target needs, and it carries no private material.
func ISOPrepairedModule(spec ISOSpec) string {
	return fmt.Sprintf(`{ lib, ... }:
{
  services.nix-connect.adminAuthorizedKey = lib.mkForce %q;
}
`, spec.AdminAuthorizedKey)
}

func WriteISOWrapper(dir string, spec ISOSpec) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dir, "flake.nix"), []byte(ISOWrapper(spec)), 0o600); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, "prepaired.nix"), []byte(ISOPrepairedModule(spec)), 0o600)
}
