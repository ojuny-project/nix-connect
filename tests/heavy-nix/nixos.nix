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
    adminPublicKey
    ;
  discovery = {
    services.nix-connect.discovery.auto = false;
    services.nix-connect.discovery.ranges = [ "192.168.1.0/24" ];
    services.nix-connect.discovery.interval = 1;
  };
in
{
  # INVENTORY: nixos.1.6
  heavy-nix-nixos-1-6 = single "nixos.1.6" { } ''
    machine.wait_for_unit("nix-connect.service")
    machine.wait_for_open_port(5060)
    machine.succeed("curl -fsS http://127.0.0.1:5060/.nix-connect/v1/info")
  '';

  # INVENTORY: nixos.2.2
  heavy-nix-nixos-2-2 =
    single "nixos.2.2"
      {
        services.nix-connect.adminAuthorizedKey = adminPublicKey;
      }
      ''
        machine.wait_for_unit("nix-connect.service")
        mode = machine.succeed("stat -c %a /var/lib/nix-connect/admin_authorized_keys").strip()
        assert mode == "644"
      '';

  # INVENTORY: nixos.2.3
  heavy-nix-nixos-2-3 =
    single "nixos.2.3"
      {
        services.nix-connect.adminAuthorizedKey = adminPublicKey;
      }
      ''
        machine.wait_for_unit("nix-connect.service")
        before = machine.succeed("grep -c '^ssh-' /var/lib/nix-connect/admin_authorized_keys").strip()
        machine.succeed("systemctl restart nix-connect.service")
        machine.wait_for_unit("nix-connect.service")
        after = machine.succeed("grep -c '^ssh-' /var/lib/nix-connect/admin_authorized_keys").strip()
        assert before == after == "1"
      '';

  # INVENTORY: nixos.2.4
  heavy-nix-nixos-2-4 =
    single "nixos.2.4"
      {
        services.nix-connect.adminAuthorizedKey = adminPublicKey;
      }
      ''
        machine.wait_for_unit("nix-connect.service")
        machine.succeed("systemctl stop nix-connect.service")
        machine.succeed("echo 'not json' > /var/lib/nix-connect/trust.json")
        machine.succeed("systemctl start nix-connect.service || true")
        machine.wait_until_succeeds("systemctl is-failed nix-connect.service", timeout=30)
        machine.succeed("machine_content=$(cat /var/lib/nix-connect/trust.json); test \"$machine_content\" = 'not json'")
        machine.succeed("journalctl -u nix-connect.service | grep -q 'parse trust.json'")
      '';

  # INVENTORY: nixos.2.6
  heavy-nix-nixos-2-6 =
    single "nixos.2.6"
      {
        services.nix-connect.adminAuthorizedKey = adminPublicKey;
        services.nix-connect.adminAuthorizedKeyFile = "/proc/nonexistent/admin_authorized_keys";
      }
      ''
        machine.wait_until_succeeds("systemctl is-failed nix-connect.service", timeout=60)
        assert machine.succeed("systemctl show -p MainPID --value nix-connect.service").strip() == "0"
      '';

  # INVENTORY: nixos.3.1
  heavy-nix-nixos-3-1 = single "nixos.3.1" { } ''
    machine.wait_for_unit("nix-connect.service")
    stat = machine.succeed("stat -c '%U:%G %a' /var/lib/nix-connect").strip()
    assert stat == "root:nix-connect 755"
  '';

  # INVENTORY: nixos.3.2
  heavy-nix-nixos-3-2 = single "nixos.3.2" { } ''
    machine.wait_for_unit("nix-connect.service")
    assert machine.succeed("stat -c %a /run/nix-connect").strip() == "750"
  '';

  # INVENTORY: nixos.3.3
  heavy-nix-nixos-3-3 = single "nixos.3.3" { } ''
    machine.wait_for_unit("nix-connect.service")
    machine.succeed("systemctl stop nix-connect.service")
    machine.succeed("test ! -e /run/nix-connect")
  '';

  # INVENTORY: nixos.3.4
  heavy-nix-nixos-3-4 = single "nixos.3.4" { } ''
    machine.wait_for_unit("nix-connect.service")
    machine.wait_until_succeeds("test -S /run/nix-connect/control.sock")
    machine.succeed("! journalctl -u nix-connect.service | grep -qi permission")
  '';

  # INVENTORY: nixos.3.5
  heavy-nix-nixos-3-5 =
    single "nixos.3.5"
      {
        services.nix-connect.registration = {
          repository = "path:/tmp/registration";
          branch = "main";
          host = "machine";
        };
      }
      ''
        machine.wait_for_unit("nix-connect.service")
        before = machine.succeed("sha256sum /var/lib/nix-connect/registration.json").strip()
        machine.succeed("systemctl restart nix-connect.service")
        machine.wait_for_unit("nix-connect.service")
        after = machine.succeed("sha256sum /var/lib/nix-connect/registration.json").strip()
        assert before.split()[0] == after.split()[0]
      '';

  # INVENTORY: nixos.4.1
  heavy-nix-nixos-4-1 = single "nixos.4.1" { } ''
    machine.wait_for_unit("nix-connect.service")
    pid = machine.succeed("systemctl show -p MainPID --value nix-connect.service").strip()
    machine.succeed("kill -9 " + pid)
    machine.wait_until_succeeds("test $(systemctl show -p MainPID --value nix-connect.service) != " + pid, timeout=30)
    machine.wait_until_succeeds("systemctl is-active nix-connect.service", timeout=30)
    newpid = machine.succeed("systemctl show -p MainPID --value nix-connect.service").strip()
    assert pid != newpid
  '';

  # INVENTORY: nixos.4.2
  heavy-nix-nixos-4-2 = single "nixos.4.2" { } ''
    machine.wait_for_unit("nix-connect.service")
    machine.succeed("systemctl stop nix-connect.service")
    assert machine.succeed("systemctl show -p ActiveState --value nix-connect.service").strip() == "inactive"
    assert machine.succeed("systemctl show -p NRestarts --value nix-connect.service").strip() == "0"
  '';

  # INVENTORY: nixos.4.3
  heavy-nix-nixos-4-3 = single "nixos.4.3" { } ''
    machine.wait_for_unit("nix-connect.service")
    before = machine.succeed("nixconnect status | jq -r .id").strip()
    machine.succeed("systemctl restart nix-connect.service")
    machine.wait_for_unit("nix-connect.service")
    machine.wait_until_succeeds("test -S /run/nix-connect/control.sock")
    after = machine.succeed("nixconnect status | jq -r .id").strip()
    assert before == after
  '';

  # INVENTORY: nixos.4.4
  heavy-nix-nixos-4-4 =
    single "nixos.4.4"
      {
        services.nix-connect.package = pkgs.writeShellScriptBin "nixconnect-daemon" "exit 1";
      }
      ''
        machine.wait_until_succeeds("systemctl is-failed nix-connect.service", timeout=90)
        machine.succeed("journalctl -u nix-connect.service | grep -qi 'start request repeated too quickly'")
      '';

  # INVENTORY: nixos.5.1
  heavy-nix-nixos-5-1 = single "nixos.5.1" { } ''
    machine.wait_for_unit("nix-connect.service")
    machine.succeed("getent group nix-connect")
  '';

  # INVENTORY: nixos.5.4
  heavy-nix-nixos-5-4 = single "nixos.5.4" { } ''
    machine.wait_for_unit("nix-connect.service")
    machine.wait_until_succeeds("test -S /run/nix-connect/control.sock")
    assert machine.succeed("stat -c %G /run/nix-connect/control.sock").strip() == "nix-connect"
  '';

  # INVENTORY: nixos.6.4
  heavy-nix-nixos-6-4 =
    single "nixos.6.4"
      {
        services.nix-connect.members = [ "alice" ];
        users.users.alice = {
          isNormalUser = true;
          extraGroups = [ "wheel" ];
          initialPassword = "secret";
        };
        users.users.bob = {
          isNormalUser = true;
          initialPassword = "secret";
        };
      }
      ''
        machine.wait_for_unit("nix-connect.service")
        machine.wait_for_file("/run/nix-connect/control.sock")
        machine.succeed("sudo -u alice curl -fsS --unix-socket /run/nix-connect/control.sock http://localhost/v1/status")
        machine.fail("sudo -u bob curl -fsS --unix-socket /run/nix-connect/control.sock http://localhost/v1/status")
      '';

  # INVENTORY: nixos.7.4
  heavy-nix-nixos-7-4 =
    single "nixos.7.4"
      {
        services.nix-connect.adminAuthorizedKey = adminPublicKey;
      }
      ''
        machine.wait_for_unit("nix-connect.service")
        before = machine.succeed("grep -c '^ssh-' /var/lib/nix-connect/admin_authorized_keys").strip()
        machine.succeed("systemctl restart nix-connect.service")
        machine.wait_for_unit("nix-connect.service")
        after = machine.succeed("grep -c '^ssh-' /var/lib/nix-connect/admin_authorized_keys").strip()
        assert before == after
      '';

  # INVENTORY: nixos.8.4
  heavy-nix-nixos-8-4 = two "nixos.8.4" discovery discovery ''
    admin.wait_for_unit("nix-connect.service")
    target.wait_for_unit("nix-connect.service")
    admin.wait_until_succeeds("nixconnect devices | grep -q target", timeout=60)
    target_id = admin.succeed(
        "nixconnect devices | jq -r '.[] | select(.hostname == \"target\") | .id'"
    ).strip()
    response = admin.succeed("nixconnect pair start " + target_id)
    pair_id = admin.succeed("echo '" + response + "' | jq -r .id").strip()
    code = admin.succeed("echo '" + response + "' | jq -r .code").strip()
    target.succeed("nixconnect pair pending | jq -e '.[] | select(.id == \"" + pair_id + "\")'")
    target.succeed("nixconnect pair confirm " + pair_id + " " + code)
    admin.succeed("nixconnect pair confirm " + pair_id + " " + code)
    admin.succeed("nixconnect key redeploy " + target_id)
  '';

  # INVENTORY: nixos.9.3
  heavy-nix-nixos-9-3 = single "nixos.9.3" { } ''
    machine.wait_for_unit("nix-connect.service")
    machine.succeed("echo secret | pamtester nixconnect nixos authenticate")
  '';

  # INVENTORY: nixos.9.4
  heavy-nix-nixos-9-4 = single "nixos.9.4" { } ''
    machine.wait_for_unit("nix-connect.service")
    machine.fail("echo wrong | pamtester nixconnect nixos authenticate")
  '';
}
