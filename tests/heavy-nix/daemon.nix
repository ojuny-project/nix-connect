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
  inherit (h) singleRaw;
in
{
  # INVENTORY: daemon.1.1
  heavy-nix-daemon-1-1 = singleRaw "daemon.1.1" { } ''
    machine.succeed("rm -rf /var/lib/nix-connect")
    machine.succeed("mkdir -p /tmp/nc")
    machine.succeed("nixconnect-daemon --socket /tmp/nc/control.sock --agent-socket /tmp/nc/agent.sock > /tmp/nc/log 2>&1 &")
    machine.wait_until_succeeds("test -f /var/lib/nix-connect/config.json", timeout=30)
  '';
}
