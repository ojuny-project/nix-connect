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
    checkScript
    fails
    has
    hasTool
    packages
    devShell
    ;
  allTools = [
    "go"
    "gcc-wrapper"
    "gnumake"
    "pkg-config-wrapper"
    "gobject-introspection-wrapped"
    "gtk4"
    "libadwaita"
    "git"
    "openssh"
    "rsync"
    "pamtester"
    "nixos-anywhere"
    "deploy-rs"
    "disko"
    "gopls"
    "go-tools"
    "jq"
    "curl"
  ];
  packagesX86 = self.packages.x86_64-linux;
  packagesArm = self.packages.aarch64-linux;
  daemon = packages.nixconnect-daemon;
  daemonClosure = pkgs.closureInfo { rootPaths = [ daemon ]; };
  gui = packages.nixconnect-gui;
  cli = packages.nixconnect;
in
{
  # INVENTORY: flake.1.1
  light-nix-flake-1-1 = check "flake.1.1" (
    hasTool devShell.nativeBuildInputs "go"
    && lib.any (p: h.getName p == "go" && p == pkgs.go) devShell.nativeBuildInputs
    && lib.hasPrefix "1." (lib.getVersion pkgs.go)
  );

  # INVENTORY: flake.1.2
  light-nix-flake-1-2 = check "flake.1.2" (
    lib.all (name: hasTool devShell.nativeBuildInputs name) allTools
  );

  # INVENTORY: flake.1.3
  light-nix-flake-1-3 = check "flake.1.3" (has "GOTOOLCHAIN=local" devShell.shellHook);

  # INVENTORY: flake.1.6
  light-nix-flake-1-6 = check "flake.1.6" (lib.trim devShell.shellHook == "export GOTOOLCHAIN=local");

  # INVENTORY: flake.2.1
  light-nix-flake-2-1 = check "flake.2.1" (
    self.devShells.x86_64-linux ? default
    && self.nixosModules ? default
    && lib.all (name: packagesX86 ? ${name}) [
      "nixconnect"
      "nixconnect-daemon"
      "nixconnect-gui"
      "default"
    ]
  );

  # INVENTORY: flake.2.2
  light-nix-flake-2-2 = check "flake.2.2" (
    self.devShells.aarch64-linux ? default
    && self.nixosModules ? default
    && lib.all (name: packagesArm ? ${name}) [
      "nixconnect"
      "nixconnect-daemon"
      "nixconnect-gui"
      "default"
    ]
  );

  # INVENTORY: flake.2.3
  light-nix-flake-2-3 = check "flake.2.3" (!(self.packages ? riscv64-linux));

  # INVENTORY: flake.2.4
  light-nix-flake-2-4 = check "flake.2.4" (
    builtins.attrNames packagesX86 == builtins.attrNames packagesArm
  );

  # INVENTORY: flake.3.1
  light-nix-flake-3-1 = check "flake.3.1" (
    packagesX86.default.outPath == packagesX86.nixconnect-daemon.outPath
  );

  # INVENTORY: flake.3.2
  light-nix-flake-3-2 = check "flake.3.2" (
    lib.all (name: packagesX86 ? ${name}) [
      "nixconnect"
      "nixconnect-daemon"
      "nixconnect-gui"
    ]
  );

  # INVENTORY: flake.3.3
  light-nix-flake-3-3 = check "flake.3.3" (!(packagesX86 ? nosuchpackage));

  # INVENTORY: flake.4.1
  light-nix-flake-4-1 = checkScript "flake.4.1" ''
    test -x ${daemon}/bin/nixconnect-daemon
    test -x ${daemon}/bin/.nixconnect-daemon-wrapped
    head -c 4 ${daemon}/bin/.nixconnect-daemon-wrapped | grep -q ELF
  '';

  # INVENTORY: flake.4.3
  light-nix-flake-4-3 = check "flake.4.3" (daemon.version == "0.1.0");

  # INVENTORY: flake.4.4
  light-nix-flake-4-4 = checkScript "flake.4.4" ''
    if grep -Eq 'gtk4|libadwaita' ${daemonClosure}/store-paths; then
      echo "daemon closure contains a GTK or libadwaita path" >&2
      exit 1
    fi
  '';

  # INVENTORY: flake.4.5
  light-nix-flake-4-5 = check "flake.4.5" (
    daemon.doCheck == true && hasTool daemon.nativeBuildInputs "git"
  );

  # INVENTORY: flake.5.1
  light-nix-flake-5-1 = checkScript "flake.5.1" ''
    test -x ${cli}/bin/nixconnect
    ${cli}/bin/nixconnect help | grep -q 'Commands:'
  '';

  # INVENTORY: flake.6.1
  light-nix-flake-6-1 = checkScript "flake.6.1" ''
    test -x ${gui}/bin/nixconnect-gui
    test -x ${gui}/bin/.nixconnect-gui-wrapped
    head -c 4 ${gui}/bin/.nixconnect-gui-wrapped | grep -q ELF
  '';

  # INVENTORY: flake.9.1
  light-nix-flake-9-1 = check "flake.9.1" (
    daemon.version == "0.1.0"
    && (builtins.readDir daemon.src) ? "flake.nix"
    && (builtins.readDir daemon.src) ? "go.mod"
    && !((builtins.readDir daemon.src) ? ".git")
  );

  # INVENTORY: flake.9.2
  light-nix-flake-9-2 = check "flake.9.2" (
    daemon.vendorHash != ""
    && (daemon.src + "/go.sum") != null
    && builtins.pathExists (daemon.src + "/go.sum")
  );

  # INVENTORY: flake.9.3
  light-nix-flake-9-3 = check "flake.9.3" (
    daemon.doCheck == true && hasTool daemon.nativeBuildInputs "git"
  );

  # INVENTORY: flake.9.4
  light-nix-flake-9-4 = check "flake.9.4" (
    lib.all (p: hasTool p.nativeBuildInputs "make-shell-wrapper-hook") [
      packages.nixconnect-daemon
      packages.nixconnect
      packages.nixconnect-gui
    ]
  );

  # INVENTORY: flake.10.1
  light-nix-flake-10-1 = check "flake.10.1" ((h.cfgOf { }).services.nix-connect.enable == false);

  # INVENTORY: flake.10.2
  light-nix-flake-10-2 = check "flake.10.2" ((h.cfgOf { }).services.nix-connect.enable == false);

  # INVENTORY: flake.10.3
  light-nix-flake-10-3 = check "flake.10.3" (
    let
      cfg = h.cfgOf { services.nix-connect.enable = true; };
    in
    cfg.services.nix-connect.enable && cfg.systemd.services ? nix-connect
  );

  # INVENTORY: flake.11.1
  light-nix-flake-11-1 = check "flake.11.1" (
    let
      image = h.deploy.system.build.isoImage;
    in
    lib.hasSuffix ".iso" image.name && image ? outPath
  );

  # INVENTORY: flake.11.2
  light-nix-flake-11-2 = check "flake.11.2" (h.deploy.system.build.isoImage.system == "x86_64-linux");

  # INVENTORY: flake.11.3
  light-nix-flake-11-3 = check "flake.11.3" (h.deploy.services.nix-connect.enable == true);

  # INVENTORY: flake.11.4
  light-nix-flake-11-4 = check "flake.11.4" (
    let
      image = h.deploy.system.build.isoImage;
    in
    lib.hasSuffix ".iso" image.name && image ? outPath
  );
}
