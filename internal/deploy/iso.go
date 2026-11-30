package deploy

import (
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
)

type ISOSpec struct {
	Flake              string
	AdminAuthorizedKey string
}

// FlakeReference turns a browser URL into a flake reference. A plain
// https://github.com/owner/repo URL is not a flake: Nix treats it as a tarball
// and fails with "Unrecognized archive format".
func FlakeReference(value string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return value
	}
	parsed, err := url.Parse(value)
	if err != nil || (parsed.Scheme != "https" && parsed.Scheme != "http") {
		return value
	}
	host := strings.TrimPrefix(parsed.Host, "www.")
	segments := strings.Split(strings.Trim(parsed.Path, "/"), "/")
	if len(segments) < 2 {
		return value
	}
	owner := segments[0]
	repo := strings.TrimSuffix(segments[1], ".git")
	switch host {
	case "github.com":
		reference := "github:" + owner + "/" + repo
		if len(segments) >= 4 && (segments[2] == "tree" || segments[2] == "blob") {
			reference += "/" + segments[3]
		}
		return reference
	case "gitlab.com":
		return "gitlab:" + owner + "/" + repo
	}
	return value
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
