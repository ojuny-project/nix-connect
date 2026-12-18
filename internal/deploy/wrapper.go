package deploy

import (
	"fmt"
	"os"
	"path/filepath"
)

type WrapperSpec struct {
	TargetURL string
	Host      string
	Hostname  string
	System    string
	Account   string
}

func hostnameModule(hostname string) string {
	if hostname == "" {
		return ""
	}
	return fmt.Sprintf("          ({ lib, ... }: { networking.hostName = lib.mkForce %q; })\n", hostname)
}

func InstallWrapper(spec WrapperSpec) string {
	return fmt.Sprintf(`{
  inputs = {
    target.url = %q;
    deploy-rs.url = "github:serokell/deploy-rs";
  };

  outputs = { self, target, deploy-rs }:
    let
      configuration = target.nixosConfigurations.%q.extendModules {
        modules = [
%s        ];
      };
    in {
      nixosConfigurations.%q = configuration;
      deploy.nodes.%q = {
        hostname = "127.0.0.1";
        sshUser = %q;
        user = "root";
        profiles.system = {
          user = "root";
          path = deploy-rs.lib.%q.activate.nixos configuration;
        };
      };
    };
}
`, spec.TargetURL, spec.Host, hostnameModule(spec.Hostname), spec.Host, spec.Host, spec.Account, spec.System)
}

func UpdateWrapper(spec WrapperSpec) string {
	if spec.Hostname != "" {
		return fmt.Sprintf(`{
  inputs = {
    target.url = %q;
    deploy-rs.url = "github:serokell/deploy-rs";
  };

  outputs = { self, target, deploy-rs }:
    let
      base = target.nixosConfigurations.%q;
      configuration = base.extendModules {
        modules = [
%s        ];
      };
    in {
      nixosConfigurations.%q = configuration;
      deploy.nodes.%q = {
        hostname = "127.0.0.1";
        sshUser = %q;
        user = "root";
        profiles.system = {
          user = "root";
          path = deploy-rs.lib.%q.activate.nixos configuration;
        };
      };
    };
}
`, spec.TargetURL, spec.Host, hostnameModule(spec.Hostname), spec.Host, spec.Host, spec.Account, spec.System)
	}
	return fmt.Sprintf(`{
  inputs = {
    target.url = %q;
    deploy-rs.url = "github:serokell/deploy-rs";
  };

  outputs = { self, target, deploy-rs }:
    let
      configuration = target.nixosConfigurations.%q;
    in {
      nixosConfigurations.%q = configuration;
      deploy.nodes.%q = {
        hostname = "127.0.0.1";
        sshUser = %q;
        user = "root";
        profiles.system = {
          user = "root";
          path = deploy-rs.lib.%q.activate.nixos configuration;
        };
      };
    };
}
`, spec.TargetURL, spec.Host, spec.Host, spec.Host, spec.Account, spec.System)
}

func WriteWrapper(dir string, spec WrapperSpec, install bool) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	flake := UpdateWrapper(spec)
	if install {
		flake = InstallWrapper(spec)
	}
	return os.WriteFile(filepath.Join(dir, "flake.nix"), []byte(flake), 0o600)
}
