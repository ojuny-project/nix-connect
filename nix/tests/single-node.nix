{ pkgs }:
pkgs.testers.nixosTest {
  name = "nix-connect-single-node";

  nodes.machine =
    { config, ... }:
    {
      imports = [ ../module.nix ];

      services.nix-connect = {
        enable = true;
        discovery.auto = false;
        initialAccount = "harness";
        members = [ "harness" ];
        adminAuthorizedKey = builtins.readFile ./admin_ssh.pub;
        registration = {
          repository = "path:/tmp/ojuny-flake";
          branch = "main";
          host = "machine";
        };
      };

      users.users.harness = {
        isNormalUser = true;
        extraGroups = [ "wheel" ];
      };

      networking.firewall.enable = false;

      assertions = [
        {
          assertion = config.services.openssh.enable;
          message = "nix-connect must enable the SSH daemon";
        }
        {
          assertion = builtins.elem 22 config.networking.firewall.allowedTCPPorts;
          message = "nix-connect must open the SSH port";
        }
      ];
    };

  testScript = ''
    machine.wait_for_unit("nix-connect.service")
    machine.wait_for_unit("sshd.service")
    machine.wait_for_open_port(22)
    machine.wait_for_open_port(5060)
    machine.wait_for_open_port(5061)
    machine.succeed("${pkgs.curl}/bin/curl -fsS http://127.0.0.1:5060/.nix-connect/v1/info")
    machine.succeed("nixconnect status")
    machine.succeed("grep -q 'test@nix-connect' /var/lib/nix-connect/admin_authorized_keys")
    machine.succeed("grep -q 'AuthorizedKeysFile' /etc/ssh/sshd_config")
    machine.succeed("grep -q 'path:/tmp/ojuny-flake' /var/lib/nix-connect/registration.json")
  '';
}
