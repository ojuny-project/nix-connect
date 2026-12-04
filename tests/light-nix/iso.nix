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
  inherit (h) check deploy pkgNames;
  d = deploy;
  isoSource = builtins.readFile (h.repo + "/nix/iso.nix");
  deploytarget = self.nixosConfigurations.deploytarget;
in
{
  # INVENTORY: iso.1.1
  light-nix-iso-1-1 = check "iso.1.1" (
    h.has "installation-cd-minimal.nix" isoSource
    && h.has "./module.nix" isoSource
    && d.system.build.toplevel.drvPath != ""
  );

  # INVENTORY: iso.1.2
  light-nix-iso-1-2 = check "iso.1.2" (
    let
      name = d.system.build.isoImage.name;
    in
    name != "" && lib.hasSuffix ".iso" name
  );

  # INVENTORY: iso.2.3
  light-nix-iso-2-3 = check "iso.2.3" (
    lib.elem 5060 d.networking.firewall.allowedTCPPorts
    && lib.elem 5061 d.networking.firewall.allowedTCPPorts
  );

  # INVENTORY: iso.2.4
  light-nix-iso-2-4 = check "iso.2.4" (
    d.services.nix-connect.infoPort == 5060
    && d.services.nix-connect.controlPort == 5061
    && d.services.nix-connect.initialAccount == "nixos"
    && d.services.nix-connect.magicRollback.mode == "automatic"
    && d.services.nix-connect.discovery.auto == true
  );

  # INVENTORY: iso.3.1
  light-nix-iso-3-1 = check "iso.3.1" (d.services.openssh.enable == true);

  # INVENTORY: iso.3.2
  light-nix-iso-3-2 = check "iso.3.2" (
    d.services.openssh.settings.PermitRootLogin == "prohibit-password"
  );

  # INVENTORY: iso.4.1
  light-nix-iso-4-1 = check "iso.4.1" (d.networking.networkmanager.enable == true);

  # INVENTORY: iso.6.1
  light-nix-iso-6-1 = check "iso.6.1" (lib.elem "wheel" d.users.users.nixos.extraGroups);

  # INVENTORY: iso.6.2
  light-nix-iso-6-2 = check "iso.6.2" (d.security.sudo.wheelNeedsPassword == false);

  # INVENTORY: iso.6.4
  light-nix-iso-6-4 = check "iso.6.4" (
    let
      users = d.users.users;
      normal = lib.filter (name: users.${name}.isNormalUser) (builtins.attrNames users);
    in
    normal == [ "nixos" ] && d.security.sudo.wheelNeedsPassword == false
  );

  # INVENTORY: iso.7.1
  light-nix-iso-7-1 = check "iso.7.1" (d.system.stateVersion == "25.11");

  # INVENTORY: iso.7.2
  light-nix-iso-7-2 = check "iso.7.2" (
    (deploytarget.extendModules {
      modules = [ { services.nix-connect.infoPort = 6060; } ];
    }).config.system.stateVersion == "25.11"
  );

  # INVENTORY: iso.7.3
  light-nix-iso-7-3 = check "iso.7.3" (d.system.stateVersion == "25.11");

  # INVENTORY: iso.8.1
  light-nix-iso-8-1 = check "iso.8.1" (
    d.services.nix-connect.adminAuthorizedKey == ""
    && !(deploytarget.options.services.nix-connect ? prepairedFingerprint)
    && !(deploytarget.options.services.nix-connect ? prepairedPublicKey)
  );

  # INVENTORY: iso.9.2
  light-nix-iso-9-2 = check "iso.9.2" (
    !(h.has "disko" isoSource)
    && h.has "installation-cd-minimal.nix" isoSource
    && h.has "./module.nix" isoSource
  );

  # INVENTORY: iso.9.4
  light-nix-iso-9-4 = check "iso.9.4" (
    !(lib.elem "disko" (pkgNames d)) && !(h.has "disko" isoSource) && d.system.build.isoImage ? outPath
  );

  # INVENTORY: iso.10.2
  light-nix-iso-10-2 = check "iso.10.2" (d.services.getty.autologinUser == "nixos");

  # INVENTORY: iso.11.1
  light-nix-iso-11-1 = check "iso.11.1" (d.services.xserver.enable == false);

  # INVENTORY: iso.11.2
  light-nix-iso-11-2 = check "iso.11.2" (
    !(lib.elem "calamares" (pkgNames d)) && !(lib.any (name: h.has "calamares" name) (pkgNames d))
  );

  # INVENTORY: iso.11.3
  light-nix-iso-11-3 = check "iso.11.3" (
    h.has "installation-cd-minimal.nix" isoSource
    && h.has "./module.nix" isoSource
    && !(h.has "calamares" isoSource)
    && !(h.has "plasma" isoSource)
  );

  # INVENTORY: iso.11.4
  light-nix-iso-11-4 = check "iso.11.4" (
    let
      names = pkgNames d;
    in
    !(lib.any (name: h.has "calamares" name || h.has "plasma" name || h.has "gnome-shell" name) names)
    && !(h.has "calamares" isoSource)
  );
}
