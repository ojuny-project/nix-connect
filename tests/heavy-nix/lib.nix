{
  pkgs,
  lib,
  nixpkgs,
  self,
  system,
  nix-cache-discovery,
}:
let
  repo = ../..;
  module = import (repo + "/nix/module.nix");
  daemonPackage = self.packages.${system}.nixconnect-daemon;

  adminKey =
    pkgs.runCommand "nix-connect-heavy-admin-key"
      {
        nativeBuildInputs = [ pkgs.openssh ];
      }
      ''
        mkdir -p $out
        ssh-keygen -q -t ed25519 -N "" -f $out/id_ed25519
      '';
  adminPublicKey = lib.removeSuffix "\n" (builtins.readFile (adminKey + "/id_ed25519.pub"));

  tools = with pkgs; [
    curl
    jq
    pamtester
    openssh
    netcat
    sshpass
    sudo
    util-linux
    shadow
  ];

  base = {
    nixpkgs.hostPlatform = system;
    system.stateVersion = "25.11";
    environment.systemPackages = tools;
    services.openssh.enable = true;
    services.openssh.openFirewall = true;
  };

  devBase = base // {
    users.users.nixos = {
      isNormalUser = true;
      extraGroups = [ "wheel" ];
      initialPassword = "secret";
    };
    security.sudo.wheelNeedsPassword = false;
  };

  nodeWith = extra: {
    imports = [
      module
      devBase
      { services.nix-connect.enable = true; }
    ]
    ++ (if lib.isList extra then extra else [ extra ]);
  };

  rawNode = extra: {
    imports = [
      base
      {
        environment.systemPackages = [ daemonPackage ] ++ tools;
      }
    ]
    ++ (if lib.isList extra then extra else [ extra ]);
  };

  liveNode = extra: {
    imports = [
      nix-cache-discovery.nixosModules.default
      (repo + "/nix/iso.nix")
      base
      {
        virtualisation.graphics = false;
        services.nix-cache-discovery.enable = lib.mkForce false;
        services.nix-connect.discovery.interval = lib.mkForce 2;
        services.nix-connect.discovery.timeout = lib.mkForce 1;
      }
    ]
    ++ (if lib.isList extra then extra else [ extra ]);
  };

  waitForDaemon = node: ''
    ${node}.wait_for_unit("nix-connect.service")
    ${node}.wait_until_succeeds("test -S /run/nix-connect/control.sock", timeout=30)
    ${node}.wait_for_open_port(5060)
  '';

  test =
    id: nodes: script:
    pkgs.testers.nixosTest {
      name = "heavy-nix-${id}";
      inherit nodes;
      testScript = script;
    };

  single =
    id: extra: script:
    test id { machine = nodeWith extra; } script;
  singleRaw =
    id: extra: script:
    test id { machine = rawNode extra; } script;
  live =
    id: extra: script:
    test id { machine = liveNode extra; } script;

  two =
    id: adminExtra: targetExtra: script:
    test id {
      admin = nodeWith adminExtra;
      target = nodeWith targetExtra;
    } script;

  three =
    id: adminExtra: bExtra: cExtra: script:
    test id {
      admin = nodeWith adminExtra;
      b = nodeWith bExtra;
      c = nodeWith cExtra;
    } script;

  liveTwo =
    id: liveExtra: peerExtra: script:
    test id {
      live = liveNode liveExtra;
      peer = nodeWith peerExtra;
    } script;
in
{
  inherit
    repo
    module
    adminKey
    adminPublicKey
    tools
    base
    devBase
    daemonPackage
    nodeWith
    rawNode
    liveNode
    waitForDaemon
    test
    single
    singleRaw
    live
    two
    three
    liveTwo
    ;
}
