{
  pkgs,
  lib,
  nixpkgs,
  self,
  system,
  nix-cache-discovery,
}:
let
  h = import ./lib.nix {
    inherit
      pkgs
      lib
      nixpkgs
      self
      system
      nix-cache-discovery
      ;
  };
  inherit (h)
    single
    two
    adminKey
    adminPublicKey
    ;
in
{
  # INVENTORY: module.12.4
  heavy-nix-module-12-4 =
    single "module.12.4"
      {
        services.nix-connect.stateDir = "/srv/nc";
      }
      ''
        machine.wait_for_unit("nix-connect.service")
        machine.wait_for_open_port(5060)
        assert machine.succeed("systemctl is-active nix-connect.service").strip() == "active"
        machine.succeed("test -f /srv/nc/config.json")
      '';

  # INVENTORY: module.17.4
  heavy-nix-module-17-4 =
    single "module.17.4"
      {
        services.nix-connect.pamService = "custom-pam";
      }
      ''
        machine.wait_for_unit("nix-connect.service")
        machine.succeed("echo secret | pamtester custom-pam nixos authenticate")
      '';

  # INVENTORY: module.29.4
  heavy-nix-module-29-4 =
    two "module.29.4" { }
      {
        services.nix-connect.openFirewall = false;
      }
      ''
        admin.wait_for_unit("nix-connect.service")
        target.wait_for_unit("nix-connect.service")
        target.wait_for_open_port(5060)
        admin.fail("curl --max-time 2 -fsS http://target:5060/.nix-connect/v1/info")
      '';

  # INVENTORY: module.30.3
  heavy-nix-module-30-3 =
    single "module.30.3"
      {
        services.nix-connect.adminAuthorizedKey = adminPublicKey;
      }
      ''
        machine.wait_for_unit("nix-connect.service")
        before = machine.succeed("sha256sum /var/lib/nix-connect/admin_authorized_keys").strip()
        machine.shutdown()
        machine.start()
        machine.wait_for_unit("nix-connect.service")
        after = machine.succeed("sha256sum /var/lib/nix-connect/admin_authorized_keys").strip()
        assert before.split()[0] == after.split()[0]
      '';

  # INVENTORY: module.32.4
  heavy-nix-module-32-4 =
    two "module.32.4" { }
      {
        services.nix-connect.adminAuthorizedKey = adminPublicKey;
      }
      ''
        target.wait_for_unit("nix-connect.service")
        target.wait_until_succeeds("test -s /var/lib/nix-connect/admin_authorized_keys")
        target.wait_for_unit("sshd.service")
        target.wait_for_open_port(22)
        admin.wait_for_unit("network-online.target")
        admin.succeed("install -m 600 ${adminKey}/id_ed25519 /tmp/admin_key")
        admin.succeed("ssh -i /tmp/admin_key -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null nixos@target true")
      '';
}
