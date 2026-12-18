{
  pkgs,
  lib,
  nixpkgs,
  self,
  system,
}:
let
  h = import ./lib.nix {
    inherit
      pkgs
      lib
      nixpkgs
      self
      system
      ;
  };
  inherit (h)
    check
    deploy
    execStartOf
    pkgNames
    ;
  d = deploy;
  cfg =
    extra:
    (h.mkSystem [
      { services.nix-connect.enable = true; }
      extra
    ]).config;
  cfgRaw = extra: h.cfgOf extra;
  service = d.systemd.services.nix-connect;
in
{
  # INVENTORY: nixos.1.1
  light-nix-nixos-1-1 = check "nixos.1.1" (service.description == "nix-connect daemon");

  # INVENTORY: nixos.1.2
  light-nix-nixos-1-2 = check "nixos.1.2" (
    lib.elem "multi-user.target" service.wantedBy && lib.elem "network-online.target" service.after
  );

  # INVENTORY: nixos.1.3
  light-nix-nixos-1-3 = check "nixos.1.3" (
    service.wants == [ "network-online.target" ] && (service.requires or [ ]) == [ ]
  );

  # INVENTORY: nixos.1.4
  light-nix-nixos-1-4 = check "nixos.1.4" (
    d.services.nix-connect.package.outPath
    == self.packages.${d.system.build.toplevel.system}.nixconnect-daemon.outPath
    && h.has "/bin/nixconnect-daemon" (execStartOf d)
    && h.has "--state-dir /var/lib/nix-connect" (execStartOf d)
  );

  # INVENTORY: nixos.1.5
  light-nix-nixos-1-5 = check "nixos.1.5" (service.serviceConfig.Group == "nix-connect");

  # INVENTORY: nixos.2.1
  light-nix-nixos-2-1 = check "nixos.2.1" (
    let
      c = cfg {
        services.nix-connect.stateDir = "/var/lib/nix-connect";
        services.nix-connect.adminAuthorizedKey = "ssh-ed25519 AAAA admin";
      };
    in
    h.has "/var/lib/nix-connect/admin_authorized_keys" c.systemd.services.nix-connect.preStart
  );

  # INVENTORY: nixos.2.5
  light-nix-nixos-2-5 = check "nixos.2.5" (
    let
      c = cfg { services.nix-connect.adminAuthorizedKey = ""; };
    in
    c.systemd.services.nix-connect.preStart == ""
  );

  # INVENTORY: nixos.5.2
  light-nix-nixos-5-2 = check "nixos.5.2" (
    d.users.groups.nix-connect.gid == null
    && !(h.has "gid =" (builtins.readFile (h.repo + "/nix/module.nix")))
  );

  # INVENTORY: nixos.5.3
  light-nix-nixos-5-3 = check "nixos.5.3" (
    let
      c = cfgRaw { services.nix-connect.enable = false; };
    in
    !(c.users.groups ? nix-connect) && !(c.systemd.services ? nix-connect)
  );

  # INVENTORY: nixos.6.1
  light-nix-nixos-6-1 = check "nixos.6.1" (
    let
      c = cfg {
        services.nix-connect.members = [
          "alice"
          "bob"
        ];
      };
    in
    lib.elem "nix-connect" c.users.users.alice.extraGroups
    && lib.elem "nix-connect" c.users.users.bob.extraGroups
  );

  # INVENTORY: nixos.6.2
  light-nix-nixos-6-2 = check "nixos.6.2" (
    let
      c = cfg { services.nix-connect.members = [ "alice" ]; };
    in
    lib.elem "nix-connect" c.users.users.nixos.extraGroups
  );

  # INVENTORY: nixos.6.3
  light-nix-nixos-6-3 = check "nixos.6.3" (
    let
      c = cfg {
        services.nix-connect.members = [ "alice" ];
        users.users.alice.extraGroups = [ "wheel" ];
      };
    in
    lib.elem "wheel" c.users.users.alice.extraGroups
    && lib.elem "nix-connect" c.users.users.alice.extraGroups
  );

  # INVENTORY: nixos.7.1
  light-nix-nixos-7-1 = check "nixos.7.1" (
    let
      key = "ssh-ed25519 AAAA admin";
      c = cfg { services.nix-connect.adminAuthorizedKey = key; };
    in
    h.has key c.systemd.services.nix-connect.preStart
    && lib.elem c.services.nix-connect.adminAuthorizedKeyFile c.services.openssh.authorizedKeysFiles
  );

  # INVENTORY: nixos.7.2
  light-nix-nixos-7-2 = check "nixos.7.2" (
    let
      c = cfg { services.nix-connect.adminAuthorizedKey = ""; };
    in
    c.users.users.nixos.openssh.authorizedKeys.keys == [ ]
  );

  # INVENTORY: nixos.7.3
  light-nix-nixos-7-3 = check "nixos.7.3" (
    let
      key = "ssh-ed25519 AAAA admin";
      c = cfg {
        services.nix-connect.adminAuthorizedKey = key;
        services.nix-connect.members = [ "alice" ];
      };
    in
    h.has key c.systemd.services.nix-connect.preStart
    && !(lib.elem key c.users.users.alice.openssh.authorizedKeys.keys)
  );

  # INVENTORY: nixos.8.1
  light-nix-nixos-8-1 = check "nixos.8.1" (
    lib.elem 5060 d.networking.firewall.allowedTCPPorts
    && lib.elem 5061 d.networking.firewall.allowedTCPPorts
  );

  # INVENTORY: nixos.8.2
  light-nix-nixos-8-2 = check "nixos.8.2" (
    let
      c = cfg {
        services.nix-connect.openFirewall = false;
        networking.firewall.allowedTCPPorts = [ 9999 ];
      };
    in
    c.networking.firewall.allowedTCPPorts == [
      22
      9999
    ]
  );

  # INVENTORY: nixos.8.3
  light-nix-nixos-8-3 = check "nixos.8.3" (
    lib.elem 5060 d.networking.firewall.allowedTCPPorts
    && lib.elem 5061 d.networking.firewall.allowedTCPPorts
    && d.networking.firewall.allowedUDPPorts == [ ]
  );

  # INVENTORY: nixos.8.5
  light-nix-nixos-8-5 = check "nixos.8.5" (
    let
      first = cfg { services.nix-connect.infoPort = 5060; };
      second = cfg { services.nix-connect.infoPort = 6060; };
    in
    lib.elem 6060 second.networking.firewall.allowedTCPPorts
    && !(lib.elem 5060 second.networking.firewall.allowedTCPPorts)
  );

  # INVENTORY: nixos.9.1
  light-nix-nixos-9-1 = check "nixos.9.1" (
    let
      text = d.security.pam.services.nixconnect.text;
    in
    text != "" && h.has "auth" text && h.has "account" text
  );

  # INVENTORY: nixos.9.2
  light-nix-nixos-9-2 = check "nixos.9.2" (
    lib.elem "pam.d/nixconnect" (builtins.attrNames d.environment.etc)
  );

  # INVENTORY: nixos.10.1
  light-nix-nixos-10-1 = check "nixos.10.1" (
    let
      c = cfg { services.nix-connect.cli.enable = true; };
    in
    lib.elem "nixconnect" (pkgNames c)
  );

  # INVENTORY: nixos.10.2
  light-nix-nixos-10-2 = check "nixos.10.2" (
    !(lib.elem "nixconnect-gui" (pkgNames d))
    && lib.elem "nixconnect-gui" (
      pkgNames (cfg {
        services.nix-connect.gui.enable = true;
      })
    )
  );

  # INVENTORY: nixos.10.3
  light-nix-nixos-10-3 = check "nixos.10.3" (
    let
      c = cfg {
        services.nix-connect.cli.enable = true;
        services.nix-connect.gui.enable = true;
      };
    in
    lib.elem "nixconnect" (pkgNames c) && lib.elem "nixconnect-gui" (pkgNames c)
  );

  # INVENTORY: nixos.10.4
  light-nix-nixos-10-4 = check "nixos.10.4" (
    let
      c = cfg {
        services.nix-connect.cli.enable = false;
        services.nix-connect.gui.enable = false;
      };
    in
    !(lib.elem "nixconnect" (pkgNames c))
    && !(lib.elem "nixconnect-gui" (pkgNames c))
    && h.has "nixconnect-daemon" (execStartOf c)
  );
}
