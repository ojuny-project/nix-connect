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
    live
    liveTwo
    adminKey
    ;
  discovery = {
    services.nix-connect.discovery.auto = false;
    services.nix-connect.discovery.ranges = [ "192.168.1.0/24" ];
    services.nix-connect.discovery.interval = 1;
  };
  liveDiscovery = {
    services.nix-connect.discovery.ranges = lib.mkForce [ "192.168.1.0/24" ];
  };
in
{
  # INVENTORY: iso.1.3
  heavy-nix-iso-1-3 = live "iso.1.3" { } ''
    machine.wait_for_unit("multi-user.target")
    machine.wait_for_unit("getty@tty1.service")
    machine.succeed("test -c /dev/tty1")
  '';

  # INVENTORY: iso.1.4
  heavy-nix-iso-1-4 = live "iso.1.4" { } ''
    machine.wait_for_unit("nix-connect.service")
    machine.succeed("systemctl cat nix-connect.service | grep -q nixconnect-daemon")
  '';

  # INVENTORY: iso.2.1
  heavy-nix-iso-2-1 = liveTwo "iso.2.1" { } discovery ''
    live.wait_for_unit("nix-connect.service")
    peer.wait_for_unit("nix-connect.service")
    peer.wait_for_open_port(5060)
    peer.succeed("curl -fsS http://deploy-target:5060/.nix-connect/v1/info | grep -q 'kind=live'")
  '';

  # INVENTORY: iso.2.2
  heavy-nix-iso-2-2 = liveTwo "iso.2.2" liveDiscovery discovery ''
    live.wait_for_unit("nix-connect.service")
    peer.wait_for_unit("nix-connect.service")
    peer.wait_until_succeeds("nixconnect devices | grep -q deploy-target", timeout=90)
  '';

  # INVENTORY: iso.2.5
  heavy-nix-iso-2-5 = liveTwo "iso.2.5" { } { } ''
    live.wait_for_unit("nix-connect.service")
    peer.wait_for_unit("nix-connect.service")
    peer.succeed("nc -z -w 2 deploy-target 5060")
    peer.succeed("nc -z -w 2 deploy-target 5061")
  '';

  # INVENTORY: iso.3.3
  heavy-nix-iso-3-3 = liveTwo "iso.3.3" { } { } ''
    live.wait_for_unit("nix-connect.service")
    peer.wait_for_open_port(22)
    peer.fail("sshpass -p x ssh -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null root@deploy-target true")
  '';

  # INVENTORY: iso.3.4
  heavy-nix-iso-3-4 = liveTwo "iso.3.4" { } { } ''
    live.wait_for_unit("nix-connect.service")
    peer.succeed("install -m 600 ${adminKey}/id_ed25519 /tmp/unrelated_key")
    peer.fail("ssh -i /tmp/unrelated_key -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null root@deploy-target true")
  '';

  # INVENTORY: iso.3.5
  heavy-nix-iso-3-5 = liveTwo "iso.3.5" { } { } ''
    live.wait_for_unit("nix-connect.service")
    live.wait_for_unit("sshd.service")
    live.wait_for_open_port(22)
    peer.wait_for_unit("network-online.target")
    peer.wait_until_succeeds("timeout 5 nc -w 2 deploy-target 22 | grep -q 'SSH-2.0-OpenSSH_'", timeout=30)
  '';

  # INVENTORY: iso.4.2
  heavy-nix-iso-4-2 = live "iso.4.2" { } ''
    machine.wait_for_unit("nix-connect.service")
    machine.succeed("command -v nmtui")
  '';

  # INVENTORY: iso.4.4
  heavy-nix-iso-4-4 = live "iso.4.4" { } ''
    machine.wait_for_unit("network-online.target")
    machine.succeed("ip -4 -brief addr show | grep -q '192.168.1.'")
  '';

  # INVENTORY: iso.5.1
  heavy-nix-iso-5-1 = live "iso.5.1" { } ''
    machine.wait_for_unit("getty@tty1.service")
    machine.succeed("systemctl cat getty@tty1.service | grep -q -- '--autologin'")
    machine.succeed("systemctl cat getty@tty1.service | grep -q nixos")
  '';

  # INVENTORY: iso.5.2
  heavy-nix-iso-5-2 = live "iso.5.2" { } ''
    machine.wait_for_unit("getty@tty1.service")
    machine.succeed("systemctl cat getty@tty1.service | grep -q -- '--autologin nixos'")
    machine.succeed("su - nixos -c true")
  '';

  # INVENTORY: iso.5.3
  heavy-nix-iso-5-3 = live "iso.5.3" { } ''
    machine.wait_for_unit("getty@tty1.service")
    assert machine.succeed("systemctl is-active getty@tty1.service").strip() == "active"
    assert machine.succeed("systemctl is-active getty@tty2.service || true").strip() != "active"
  '';

  # INVENTORY: iso.5.4
  heavy-nix-iso-5-4 = live "iso.5.4" { } ''
    machine.wait_for_unit("nix-connect.service")
    assert machine.succeed("su - nixos -c 'sudo -n id -u'").strip() == "0"
  '';

  # INVENTORY: iso.6.3
  heavy-nix-iso-6-3 = live "iso.6.3" { } ''
    machine.wait_for_unit("nix-connect.service")
    machine.succeed("su - nixos -c 'sudo true'")
  '';

  # INVENTORY: iso.8.2
  heavy-nix-iso-8-2 = live "iso.8.2" { } ''
    machine.wait_for_unit("nix-connect.service")
    machine.succeed("test ! -e /var/lib/nix-connect/trust.json")
  '';

  # INVENTORY: iso.8.3
  heavy-nix-iso-8-3 = live "iso.8.3" { } ''
    machine.wait_for_unit("nix-connect.service")
    machine.succeed("! grep -rq '^ssh-' /etc/ssh/authorized_keys.d 2>/dev/null")
  '';

  # INVENTORY: iso.8.4
  heavy-nix-iso-8-4 = liveTwo "iso.8.4" liveDiscovery discovery ''
    live.wait_for_unit("nix-connect.service")
    peer.wait_for_unit("nix-connect.service")
    peer.wait_until_succeeds("nixconnect devices | grep -q deploy-target", timeout=90)
    live_id = peer.succeed(
        "nixconnect devices | jq -r '.[] | select(.hostname == \"deploy-target\") | .id'"
    ).strip()
    peer.succeed("nixconnect targets | jq -e 'length == 0'")
    response = peer.succeed("nixconnect pair start " + live_id)
    pair_id = peer.succeed("echo '" + response + "' | jq -r .id").strip()
    code = peer.succeed("echo '" + response + "' | jq -r .code").strip()
    live.succeed("nixconnect pair pending | jq -e '.[] | select(.id == \"" + pair_id + "\")'")
    live.succeed("nixconnect pair confirm " + pair_id + " " + code)
    peer.succeed("nixconnect pair confirm " + pair_id + " " + code)
    peer.succeed("nixconnect targets | jq -e 'length == 1'")
  '';

  # INVENTORY: iso.8.5
  heavy-nix-iso-8-5 =
    live "iso.8.5"
      {
        services.nix-connect.stateDir = lib.mkForce "/run/nc-live";
      }
      ''
        machine.wait_for_unit("nix-connect.service")
        before = machine.succeed("nixconnect status | jq -r .id").strip()
        machine.shutdown()
        machine.start()
        machine.wait_for_unit("nix-connect.service")
        after = machine.succeed("nixconnect status | jq -r .id").strip()
        assert before != after
      '';

  # INVENTORY: iso.9.1
  heavy-nix-iso-9-1 = live "iso.9.1" { } ''
    machine.wait_for_unit("nix-connect.service")
    machine.fail("command -v disko")
  '';

  # INVENTORY: iso.9.3
  heavy-nix-iso-9-3 = live "iso.9.3" { } ''
    machine.wait_for_unit("nix-connect.service")
    machine.fail("nixconnect deploy doesnotexist")
    machine.succeed("! journalctl -u nix-connect.service | grep -qi disko")
  '';

  # INVENTORY: iso.10.1
  heavy-nix-iso-10-1 = live "iso.10.1" { } ''
    machine.wait_for_unit("multi-user.target")
    machine.succeed("! grep -rqi nix-connect /etc/issue /etc/issue.d 2>/dev/null")
  '';
}
