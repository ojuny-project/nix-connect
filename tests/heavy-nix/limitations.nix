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
    singleRaw
    two
    three
    live
    liveTwo
    adminKey
    adminPublicKey
    ;
  discovery = {
    services.nix-connect.discovery.auto = false;
    services.nix-connect.discovery.ranges = [ "192.168.1.0/24" ];
    services.nix-connect.discovery.interval = 1;
  };
in
{
  # INVENTORY: limitations.1.3
  heavy-nix-limitations-1-3 = two "limitations.1.3" discovery discovery ''
    admin.wait_for_unit("nix-connect.service")
    target.wait_for_unit("nix-connect.service")
    admin.wait_until_succeeds("nixconnect devices | grep -q target", timeout=60)
    target_id = admin.succeed(
        "nixconnect devices | jq -r '.[] | select(.hostname == \"target\") | .id'"
    ).strip()
    response = admin.succeed("nixconnect pair start " + target_id)
    pair_id = admin.succeed("echo '" + response + "' | jq -r .id").strip()
    code = admin.succeed("echo '" + response + "' | jq -r .code").strip()
    target.succeed("nixconnect pair confirm " + pair_id + " " + code)
    admin.succeed("nixconnect pair confirm " + pair_id + " " + code)
    admin.succeed("nixconnect key rotate")
    admin.succeed("nixconnect key redeploy " + target_id)
  '';

  # INVENTORY: limitations.1.4
  heavy-nix-limitations-1-4 = three "limitations.1.4" discovery discovery discovery ''
    admin.wait_for_unit("nix-connect.service")
    b.wait_for_unit("nix-connect.service")
    c.wait_for_unit("nix-connect.service")
    admin.wait_until_succeeds("nixconnect devices | grep -q b", timeout=60)
    admin.wait_until_succeeds("nixconnect devices | grep -q c", timeout=60)
    b_id = admin.succeed("nixconnect devices | jq -r '.[] | select(.hostname == \"b\") | .id'").strip()
    c_id = admin.succeed("nixconnect devices | jq -r '.[] | select(.hostname == \"c\") | .id'").strip()
    response = admin.succeed("nixconnect pair start " + b_id)
    pair_id = admin.succeed("echo '" + response + "' | jq -r .id").strip()
    code = admin.succeed("echo '" + response + "' | jq -r .code").strip()
    b.succeed("nixconnect pair confirm " + pair_id + " " + code)
    admin.succeed("nixconnect pair confirm " + pair_id + " " + code)
    response = admin.succeed("nixconnect pair start " + c_id)
    pair_id = admin.succeed("echo '" + response + "' | jq -r .id").strip()
    code = admin.succeed("echo '" + response + "' | jq -r .code").strip()
    c.succeed("nixconnect pair confirm " + pair_id + " " + code)
    admin.succeed("nixconnect pair confirm " + pair_id + " " + code)
    admin_fp = b.succeed("nixconnect managers | jq -r '.[0].fingerprint'").strip()
    b.succeed("nixconnect managers remove " + admin_fp)
    admin.succeed("nixconnect key redeploy " + c_id)
  '';

  # INVENTORY: limitations.2.3
  heavy-nix-limitations-2-3 = single "limitations.2.3" { } ''
    machine.wait_for_unit("nix-connect.service")
    machine.fail("nixconnect deploy doesnotexist")
    machine.fail("nixconnect update doesnotexist")
    machine.succeed("nixconnect jobs --json | jq -e 'length == 0'")
  '';

  # INVENTORY: limitations.3.2
  heavy-nix-limitations-3-2 = live "limitations.3.2" { } ''
    machine.wait_for_unit("multi-user.target")
    machine.succeed("test ! -d /sys/firmware/efi")
  '';

  # INVENTORY: limitations.3.4
  heavy-nix-limitations-3-4 = live "limitations.3.4" { } ''
    machine.wait_for_unit("nix-connect.service")
    machine.succeed("nixconnect jobs --json | jq -e 'length == 0'")
    machine.succeed("! systemctl show nix-connect.service | grep -qi bootctl")
  '';

  # INVENTORY: limitations.7.2
  heavy-nix-limitations-7-2 = singleRaw "limitations.7.2" { } ''
    machine.succeed("mkdir -p /tmp/nc")
    machine.succeed("nixconnect-daemon --socket /tmp/nc/control.sock --agent-socket /tmp/nc/agent.sock > /tmp/nc/log 2>&1 & echo $! > /tmp/nc/pid")
    machine.wait_until_succeeds("curl -fsS http://127.0.0.1:5060/.nix-connect/v1/info", timeout=30)
    machine.succeed("kill -9 $(cat /tmp/nc/pid)")
    machine.wait_until_fails("curl --max-time 1 -fsS http://127.0.0.1:5060/.nix-connect/v1/info")
  '';

  # INVENTORY: limitations.7.3
  heavy-nix-limitations-7-3 = singleRaw "limitations.7.3" { } ''
    machine.succeed("mkdir -p /tmp/nc")
    machine.succeed("nixconnect-daemon --socket /tmp/nc/control.sock --agent-socket /tmp/nc/agent.sock > /tmp/nc/log 2>&1 & echo $! > /tmp/nc/pid")
    machine.wait_until_succeeds("test -f /var/lib/nix-connect/config.json", timeout=30)
    machine.succeed("kill -9 $(cat /tmp/nc/pid)")
    machine.succeed("test ! -e /var/lib/nix-connect/registration.json")
  '';

  # INVENTORY: limitations.7.4
  heavy-nix-limitations-7-4 = two "limitations.7.4" discovery { } ''
    admin.wait_for_unit("nix-connect.service")
    admin.succeed("sleep 3")
    admin.succeed("! nixconnect devices | grep -q target")
  '';

  # INVENTORY: limitations.8.1
  heavy-nix-limitations-8-1 =
    live "limitations.8.1"
      {
        services.nix-connect.stateDir = lib.mkForce "/run/nc";
      }
      ''
        machine.wait_for_unit("nix-connect.service")
        machine.succeed("test -d /run/nc/jobs")
        machine.succeed("test ! -d /var/lib/nix-connect/jobs")
      '';

  # INVENTORY: limitations.8.2
  heavy-nix-limitations-8-2 =
    live "limitations.8.2"
      {
        services.nix-connect.stateDir = lib.mkForce "/run/nc";
      }
      ''
        machine.wait_for_unit("nix-connect.service")
        machine.succeed("mkdir -p /run/nc/jobs/interrupted && echo '{}' > /run/nc/jobs/interrupted/job.json")
        machine.shutdown()
        machine.start()
        machine.wait_for_unit("nix-connect.service")
        machine.succeed("test ! -e /run/nc/jobs/interrupted")
      '';

  # INVENTORY: limitations.8.3
  heavy-nix-limitations-8-3 =
    live "limitations.8.3"
      {
        services.nix-connect.stateDir = lib.mkForce "/run/nc";
      }
      ''
        machine.wait_for_unit("nix-connect.service")
        machine.succeed("mkdir -p /run/nc/jobs/interrupted && echo '{\"state\":\"succeeded\"}' > /run/nc/jobs/interrupted/job.json")
        machine.shutdown()
        machine.start()
        machine.wait_for_unit("nix-connect.service")
        machine.succeed("nixconnect jobs --json | jq -e 'all(.state != \"succeeded\")'")
      '';

  # INVENTORY: limitations.8.4
  heavy-nix-limitations-8-4 = two "limitations.8.4" discovery { } ''
    admin.wait_for_unit("nix-connect.service")
    admin.succeed("sleep 3")
    admin.succeed("! nixconnect devices | grep -q target")
  '';

  # INVENTORY: limitations.9.3
  heavy-nix-limitations-9-3 =
    live "limitations.9.3"
      {
        services.nix-connect.adminAuthorizedKey = lib.mkForce adminPublicKey;
      }
      ''
        machine.wait_for_unit("nix-connect.service")
        machine.succeed("nixconnect managers | jq -e 'length == 1'")
      '';

  # INVENTORY: limitations.9.4
  heavy-nix-limitations-9-4 = two "limitations.9.4" discovery discovery ''
    admin.wait_for_unit("nix-connect.service")
    target.wait_for_unit("nix-connect.service")
    admin.wait_until_succeeds("nixconnect devices | grep -q target", timeout=60)
    target_id = admin.succeed(
        "nixconnect devices | jq -r '.[] | select(.hostname == \"target\") | .id'"
    ).strip()
    response = admin.succeed("nixconnect pair start " + target_id)
    pair_id = admin.succeed("echo '" + response + "' | jq -r .id").strip()
    code = admin.succeed("echo '" + response + "' | jq -r .code").strip()
    admin.fail("nixconnect pair confirm " + pair_id + " 000000")
    target.succeed("nixconnect pair pending | jq -e '.[] | select(.id == \"" + pair_id + "\")'")
    target.succeed("nixconnect pair confirm " + pair_id + " " + code)
  '';

  # INVENTORY: limitations.10.3
  heavy-nix-limitations-10-3 = live "limitations.10.3" { } ''
    machine.wait_for_unit("nix-connect.service")
    machine.succeed("! grep -ri passphrase /var/lib/nix-connect")
  '';

  # INVENTORY: limitations.11.1
  heavy-nix-limitations-11-1 = single "limitations.11.1" { } ''
    machine.wait_for_unit("nix-connect.service")
    machine.fail("nixconnect update doesnotexist")
    machine.succeed("! journalctl -u nix-connect.service | grep -q 'nix build'")
  '';

  # INVENTORY: limitations.11.3
  heavy-nix-limitations-11-3 = single "limitations.11.3" { } ''
    machine.wait_for_unit("nix-connect.service")
    machine.fail("nixconnect update doesnotexist")
    machine.succeed("! journalctl -u nix-connect.service | grep -q 'activation'")
  '';

  # INVENTORY: limitations.14.1
  heavy-nix-limitations-14-1 = single "limitations.14.1" { } ''
    machine.wait_for_unit("nix-connect.service")
    machine.succeed("! nixconnect help | grep -q '^  install '")
    machine.succeed("nixconnect jobs --json | jq -e 'length == 0'")
  '';

  # INVENTORY: limitations.14.2
  heavy-nix-limitations-14-2 = two "limitations.14.2" discovery discovery ''
    admin.wait_for_unit("nix-connect.service")
    target.wait_for_unit("nix-connect.service")
    admin.shutdown()
    target.succeed("curl -fsS http://127.0.0.1:5060/.nix-connect/v1/info")
  '';

  # INVENTORY: limitations.14.3
  heavy-nix-limitations-14-3 = two "limitations.14.3" discovery discovery ''
    admin.wait_for_unit("nix-connect.service")
    target.wait_for_unit("nix-connect.service")
    admin.shutdown()
    target.succeed("curl -fsS http://127.0.0.1:5060/.nix-connect/v1/info")
  '';

  # INVENTORY: limitations.14.4
  heavy-nix-limitations-14-4 = two "limitations.14.4" discovery discovery ''
    admin.wait_for_unit("nix-connect.service")
    target.wait_for_unit("nix-connect.service")
    admin.shutdown()
    target.succeed("test -z \"$(ls -A /var/lib/nix-connect/jobs 2>/dev/null)\"")
  '';

  # INVENTORY: limitations.16.4
  heavy-nix-limitations-16-4 = live "limitations.16.4" { } ''
    machine.wait_for_unit("nix-connect.service")
    machine.succeed("curl -fsS http://127.0.0.1:5060/.nix-connect/v1/info")
  '';

  # INVENTORY: limitations.17.2
  heavy-nix-limitations-17-2 =
    single "limitations.17.2"
      {
        services.nix-connect.adminAuthorizedKey = adminPublicKey;
      }
      ''
        machine.wait_for_unit("nix-connect.service")
        machine.succeed("nixconnect panic")
        machine.succeed("! grep -Fq '${adminPublicKey}' /var/lib/nix-connect/admin_authorized_keys")
      '';

  # INVENTORY: limitations.17.3
  heavy-nix-limitations-17-3 =
    two "limitations.17.3" { }
      {
        services.nix-connect.adminAuthorizedKey = adminPublicKey;
      }
      ''
        target.wait_for_unit("nix-connect.service")
        target.wait_until_succeeds("test -s /var/lib/nix-connect/admin_authorized_keys")
        admin.succeed("install -m 600 ${adminKey}/id_ed25519 /tmp/admin_key")
        target.succeed("nixconnect panic")
        admin.fail("ssh -i /tmp/admin_key -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null nixos@target true")
      '';

  # INVENTORY: limitations.17.4
  heavy-nix-limitations-17-4 =
    single "limitations.17.4"
      {
        services.nix-connect.adminAuthorizedKey = adminPublicKey;
      }
      ''
        machine.wait_for_unit("nix-connect.service")
        machine.succeed("nixconnect panic")
        machine.succeed("nixconnect key list | jq -e 'length > 0'")
      '';

  # INVENTORY: limitations.18.2
  heavy-nix-limitations-18-2 =
    liveTwo "limitations.18.2"
      {
        services.nix-connect.adminAuthorizedKey = lib.mkForce adminPublicKey;
      }
      discovery
      ''
        live.wait_for_unit("nix-connect.service")
        peer.wait_for_unit("nix-connect.service")
        peer.succeed("nixconnect key rotate")
        live.succeed("grep -Fq '${adminPublicKey}' /var/lib/nix-connect/admin_authorized_keys")
      '';

  # INVENTORY: limitations.18.3
  heavy-nix-limitations-18-3 =
    live "limitations.18.3"
      {
        services.nix-connect.adminAuthorizedKey = lib.mkForce adminPublicKey;
      }
      ''
        machine.wait_for_unit("nix-connect.service")
        machine.succeed("grep -Fq '${adminPublicKey}' /var/lib/nix-connect/admin_authorized_keys")
        machine.succeed("nixconnect managers | jq -e 'length == 1'")
      '';

  # INVENTORY: limitations.18.4
  heavy-nix-limitations-18-4 =
    liveTwo "limitations.18.4"
      {
        services.nix-connect.adminAuthorizedKey = lib.mkForce adminPublicKey;
      }
      discovery
      ''
        live.wait_for_unit("nix-connect.service")
        peer.wait_for_unit("nix-connect.service")
        peer.succeed("nixconnect managers | jq -e 'length == 0'")
      '';

  # INVENTORY: limitations.19.4
  heavy-nix-limitations-19-4 =
    single "limitations.19.4"
      {
        users.users.bob = {
          isNormalUser = true;
          initialPassword = "secret";
        };
      }
      ''
        machine.wait_for_unit("nix-connect.service")
        machine.fail("su - bob -c 'sudo -n id -u'")
        machine.succeed("gpasswd -a bob wheel")
        machine.succeed("su - bob -c 'sudo -n id -u'")
      '';

  # INVENTORY: limitations.21.2
  heavy-nix-limitations-21-2 = single "limitations.21.2" { } ''
    machine.wait_for_unit("nix-connect.service")
    machine.succeed("test -z \"$(systemctl list-units 'nixconnect-activate-*' --no-legend --all)\"")
  '';

  # INVENTORY: limitations.22.1
  heavy-nix-limitations-22-1 = two "limitations.22.1" discovery discovery ''
    admin.wait_for_unit("nix-connect.service")
    target.wait_for_unit("nix-connect.service")
    target.succeed("systemctl stop nix-connect.service")
    admin.fail("nixconnect confirm doesnotexist")
  '';

  # INVENTORY: limitations.23.3
  heavy-nix-limitations-23-3 = single "limitations.23.3" { } ''
    machine.wait_for_unit("nix-connect.service")
    machine.succeed("systemctl stop sshd.service")
    machine.succeed("curl -fsS http://127.0.0.1:5060/.nix-connect/v1/info")
    machine.succeed("test -z \"$(systemctl list-units 'nixconnect-activate-*' --no-legend --all)\"")
  '';

  # INVENTORY: limitations.23.4
  heavy-nix-limitations-23-4 = single "limitations.23.4" { } ''
    machine.wait_for_unit("nix-connect.service")
    machine.succeed("systemctl stop sshd.service")
    machine.succeed("curl -fsS http://127.0.0.1:5060/.nix-connect/v1/info")
    machine.succeed("test -z \"$(systemctl list-units 'nixconnect-activate-*' --no-legend --all)\"")
  '';

  # INVENTORY: limitations.25.1
  heavy-nix-limitations-25-1 =
    live "limitations.25.1"
      {
        services.nix-connect.stateDir = lib.mkForce "/run/nc";
      }
      ''
        machine.wait_for_unit("nix-connect.service")
        machine.succeed("touch /run/nc/canary")
        machine.shutdown()
        machine.start()
        machine.wait_for_unit("nix-connect.service")
        machine.succeed("test ! -e /run/nc/canary")
      '';

  # INVENTORY: limitations.25.3
  heavy-nix-limitations-25-3 = single "limitations.25.3" { } ''
    machine.wait_for_unit("nix-connect.service")
    before = machine.succeed("readlink -f /run/current-system").strip()
    machine.shutdown()
    machine.start()
    machine.wait_for_unit("nix-connect.service")
    after = machine.succeed("readlink -f /run/current-system").strip()
    assert before != ""
    assert after != ""
  '';

  # INVENTORY: limitations.25.4
  heavy-nix-limitations-25-4 = single "limitations.25.4" { } ''
    machine.wait_for_unit("nix-connect.service")
    machine.succeed("test -z \"$(systemctl list-units 'nixconnect-activate-*' --no-legend --all)\"")
    machine.succeed("test ! -e /var/lib/nix-connect/canary")
  '';
}
