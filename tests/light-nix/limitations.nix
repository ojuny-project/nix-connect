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
  inherit (h) check deploy;
  d = deploy;
  deploytarget = self.nixosConfigurations.deploytarget;
in
{
  # INVENTORY: limitations.2.2
  light-nix-limitations-2-2 = check "limitations.2.2" (
    !(h.has "kexec" (builtins.readFile (h.repo + "/nix/packages.nix")))
  );

  # INVENTORY: limitations.5.3
  light-nix-limitations-5-3 = check "limitations.5.3" (!(d.services.nix-connect ? handover));

  # INVENTORY: limitations.15.1
  light-nix-limitations-15-1 = check "limitations.15.1" (
    d.system.build.isoImage.system == "x86_64-linux"
  );

  # INVENTORY: limitations.15.2
  light-nix-limitations-15-2 = check "limitations.15.2" (
    d.system.build.isoImage.system == "x86_64-linux"
  );

  # INVENTORY: limitations.15.3
  light-nix-limitations-15-3 = check "limitations.15.3" (
    !(self.nixosConfigurations ? deploytarget-aarch64)
  );

  # INVENTORY: limitations.15.4
  light-nix-limitations-15-4 = check "limitations.15.4" (
    self.devShells ? aarch64-linux
    && self.devShells.aarch64-linux ? default
    && self.packages.aarch64-linux ? nixconnect
    && self.packages.aarch64-linux ? nixconnect-daemon
    && self.packages.aarch64-linux ? nixconnect-gui
  );

  # INVENTORY: limitations.16.3
  light-nix-limitations-16-3 = check "limitations.16.3" (
    (d.networking.networkmanager.ensureProfiles.profiles or { }) == { }
  );

  # INVENTORY: limitations.18.1
  light-nix-limitations-18-1 = check "limitations.18.1" (
    let
      a = deploytarget.extendModules {
        modules = [ { services.nix-connect.adminAuthorizedKey = lib.mkForce "ssh-ed25519 AAAA one"; } ];
      };
      b = deploytarget.extendModules {
        modules = [ { services.nix-connect.adminAuthorizedKey = lib.mkForce "ssh-ed25519 AAAA two"; } ];
      };
    in
    a.config.system.build.isoImage.drvPath != b.config.system.build.isoImage.drvPath
  );
}
