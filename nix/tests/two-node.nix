{ pkgs }:
pkgs.testers.nixosTest {
  name = "nix-connect-two-node";

  nodes.admin =
    { ... }:
    {
      imports = [ ../module.nix ];

      services.nix-connect = {
        enable = true;
        discovery.auto = false;
        discovery.ranges = [ "192.168.1.0/24" ];
        discovery.interval = 1;
        initialAccount = "harness";
        members = [ "harness" ];
      };

      users.users.harness = {
        isNormalUser = true;
        extraGroups = [ "wheel" ];
      };

      networking.firewall.enable = false;
    };

  nodes.target =
    { ... }:
    {
      imports = [ ../module.nix ];

      services.nix-connect = {
        enable = true;
        discovery.auto = false;
        discovery.ranges = [ "192.168.1.0/24" ];
        discovery.interval = 1;
        initialAccount = "harness";
        members = [ "harness" ];
      };

      users.users.harness = {
        isNormalUser = true;
        extraGroups = [ "wheel" ];
      };

      networking.firewall.enable = false;
    };

  testScript = ''
    start_all()
    admin.wait_for_unit("nix-connect.service")
    target.wait_for_unit("nix-connect.service")
    admin.wait_for_open_port(5060)
    target.wait_for_open_port(5060)
    admin.wait_until_succeeds("nixconnect devices | grep -q target", timeout=30)
    target.wait_until_succeeds("nixconnect devices | grep -q admin", timeout=30)

    target_id = admin.succeed(
        "nixconnect devices | ${pkgs.jq}/bin/jq -r '.[] | select(.hostname == \"target\") | .id'"
    ).strip()
    admin_id = admin.succeed("nixconnect status | ${pkgs.jq}/bin/jq -r .id").strip()
    admin_key = admin.succeed(
        "nixconnect key list | ${pkgs.jq}/bin/jq -r '.[] | select(.selected) | .fingerprint'"
    ).strip()
    target_key = target.succeed(
        "nixconnect key list | ${pkgs.jq}/bin/jq -r '.[] | select(.selected) | .fingerprint'"
    ).strip()

    response = admin.succeed(f"nixconnect pair start {target_id}")
    pair_id = admin.succeed(
        f"echo '{response}' | ${pkgs.jq}/bin/jq -r .id"
    ).strip()
    code = admin.succeed(
        f"echo '{response}' | ${pkgs.jq}/bin/jq -r .code"
    ).strip()
    target.succeed(
        f"nixconnect pair pending | ${pkgs.jq}/bin/jq -e '.[] | select(.id == \"{pair_id}\")'"
    )
    target.succeed(f"nixconnect pair confirm {pair_id} {code}")
    admin.succeed(f"nixconnect pair confirm {pair_id} {code}")

    admin.succeed(
        f"nixconnect targets | ${pkgs.jq}/bin/jq -e '.[] | select(.fingerprint == \"{target_id}\")'"
    )
    target.succeed(
        f"nixconnect managers | ${pkgs.jq}/bin/jq -e '.[] | select(.fingerprint == \"{admin_key}\")'"
    )
    admin.succeed("nixconnect managers | ${pkgs.jq}/bin/jq -e 'length == 0'")
    target.succeed("nixconnect targets | ${pkgs.jq}/bin/jq -e 'length == 0'")
    admin.succeed(
        f"nixconnect managers | ${pkgs.jq}/bin/jq -e 'all(.fingerprint != \"{target_key}\")'"
    )

    rotated = admin.succeed("nixconnect key rotate").strip()
    admin.succeed(f"nixconnect key redeploy {target_id}")
    target.succeed(
        f"nixconnect managers | ${pkgs.jq}/bin/jq -e 'length == 1 and .[0].fingerprint == \"{rotated}\"'"
    )
    admin.succeed(f"nixconnect targets remove {target_id}")
    target.succeed(f"nixconnect managers remove {rotated}")
    admin.succeed("nixconnect targets | ${pkgs.jq}/bin/jq -e 'length == 0'")
    target.succeed("nixconnect managers | ${pkgs.jq}/bin/jq -e 'length == 0'")
  '';
}
