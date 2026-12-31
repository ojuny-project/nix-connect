{ pkgs }:
pkgs.testers.nixosTest {
  name = "nix-connect-server-mode";

  nodes.server =
    { ... }:
    {
      imports = [ ../module-server.nix ];

      networking.interfaces.eth1.ipv4.addresses = [
        {
          address = "192.168.1.10";
          prefixLength = 24;
        }
      ];

      services.nix-connect = {
        discovery.auto = false;
        discovery.ranges = [ "192.168.1.0/24" ];
        discovery.interval = 1;
        initialAccount = "harness";
        members = [ "harness" ];
        server = {
          enable = true;
          vpn.publicHost = "192.168.1.10";
          vpn.port = 51899;
          web.enable = false;
        };
      };

      users.users.harness = {
        isNormalUser = true;
        extraGroups = [ "wheel" ];
      };

      networking.firewall.enable = false;
    };

  nodes.client1 =
    { ... }:
    {
      imports = [ ../module.nix ];

      networking.interfaces.eth1.ipv4.addresses = [
        {
          address = "192.168.1.11";
          prefixLength = 24;
        }
      ];

      services.nix-connect = {
        discovery.auto = false;
        discovery.ranges = [ "192.168.1.0/24" ];
        discovery.interval = 1;
        initialAccount = "harness";
        members = [ "harness" ];
        serverClient.enable = true;
      };

      users.users.harness = {
        isNormalUser = true;
        extraGroups = [ "wheel" ];
      };

      networking.firewall.enable = false;
    };

  nodes.client2 =
    { ... }:
    {
      imports = [ ../module.nix ];

      networking.interfaces.eth1.ipv4.addresses = [
        {
          address = "192.168.1.12";
          prefixLength = 24;
        }
      ];

      services.nix-connect = {
        discovery.auto = false;
        discovery.ranges = [ "192.168.1.0/24" ];
        discovery.interval = 1;
        initialAccount = "harness";
        members = [ "harness" ];
        serverClient.enable = true;
      };

      users.users.harness = {
        isNormalUser = true;
        extraGroups = [ "wheel" ];
      };

      networking.firewall.enable = false;
    };

  testScript = ''
    start_all()
    for node in [server, client1, client2]:
        node.wait_for_unit("nix-connect.service")
        node.wait_for_open_port(5060)

    server.wait_for_unit("nix-connect-vpn.service")
    server.wait_until_succeeds("${pkgs.iproute2}/bin/ss -lun | grep -q 51899", timeout=30)

    def pair(target):
        response = server.succeed(f"nixconnect pair start {target.name}")
        pair_id = server.succeed(f"echo '{response}' | ${pkgs.jq}/bin/jq -r .id").strip()
        code = server.succeed(f"echo '{response}' | ${pkgs.jq}/bin/jq -r .code").strip()
        target.succeed(f"nixconnect pair pending | ${pkgs.jq}/bin/jq -e '.[] | select(.id == \"{pair_id}\")'")
        target.succeed(f"nixconnect pair confirm {pair_id} {code}")
        server.succeed(f"nixconnect pair confirm {pair_id} {code}")

    pair(client1)
    pair(client2)

    client1.wait_until_succeeds("${pkgs.iproute2}/bin/ip link show nixconnect0 | grep -q UP", timeout=90)
    client2.wait_until_succeeds("${pkgs.iproute2}/bin/ip link show nixconnect0 | grep -q UP", timeout=90)

    client1.wait_until_succeeds(
        "nixconnect devices | ${pkgs.jq}/bin/jq -e '.[] | select(.hostname == \"client2\" and .serverDiscovered == true)'",
        timeout=90,
    )

    peer_ip = client1.succeed(
        "nixconnect devices | ${pkgs.jq}/bin/jq -r '.[] | select(.hostname == \"client2\") | .address'"
    ).strip()
    client1.succeed("${pkgs.curl}/bin/curl -fsS http://" + peer_ip + ":5060/.nix-connect/v1/info")
    client1.succeed("! ${pkgs.iproute2}/bin/ip route show default | grep -q nixconnect0")
  '';
}
