{ config, lib, pkgs, modulesPath, ... }:
let
  prepaired =
    if builtins.pathExists ../prepaired.json
    then builtins.fromJSON (builtins.readFile ../prepaired.json)
    else { };
  shortID = builtins.substring 0 8 (prepaired.fingerprint or "");
  imageName = if shortID == "" then "deploytarget" else "deploytarget-${shortID}";
in
{
  imports = [
    (modulesPath + "/installer/cd-dvd/installation-cd-minimal.nix")
    ./module.nix
  ];

  services.nix-connect = {
    enable = true;
    kind = "live";
    discovery.auto = true;
    openFirewall = true;
    adminAuthorizedKey = prepaired.adminAuthorizedKey or "";
  };

  # Same LAN cache configuration as the Ojuny discovery ISO variant: the live
  # system substitutes source-built paths from peers before falling back to the
  # public cache, so an install does not rebuild the flake from source.
  services.nix-cache-discovery = {
    enable = true;
    exclusive = true;
    port = 5055;
    discovery.auto = true;
    discovery.interval = 60;
    discovery.timeout = 2000;
    proxy.wait = 240;
  };

  nix.settings = {
    # A source build on an unknown target must not run several derivations at
    # once. One derivation with two compile threads keeps peak memory bounded;
    # the LAN cache should supply most paths before a build is needed.
    max-jobs = 1;
    cores = 2;
    connect-timeout = 30;
    download-attempts = 10;
    stalled-download-timeout = 600;
  };

  # Compressed swap gives a low-RAM target room for a source build and for the
  # live store. It costs no disk space on the target.
  zramSwap = {
    enable = true;
    memoryPercent = 50;
  };

  # The live console is the only way to read the identity of a headless target.
  # Print the same short ID the manager lists when the login shell starts.
  environment.etc."profile.d/nix-connect-banner.sh" = {
    mode = "0755";
    text = ''
      if [ -t 1 ] && [ -z "''${NIX_CONNECT_BANNER_SHOWN:-}" ]; then
        export NIX_CONNECT_BANNER_SHOWN=1
        status=""
        for attempt in 1 2 3 4 5 6 7 8 9 10; do
          if status="$(${config.services.nix-connect.cliPackage}/bin/nixconnect --socket ${config.services.nix-connect.socket} status 2>/dev/null)"; then
            break
          fi
          sleep 0.5
        done
        if [ -n "$status" ]; then
          short="$(printf '%s' "$status" | ${pkgs.jq}/bin/jq -r '.shortId // "unknown"')"
          id="$(printf '%s' "$status" | ${pkgs.jq}/bin/jq -r '.id // "unknown"')"
          model="$(printf '%s' "$status" | ${pkgs.jq}/bin/jq -r '.model // ""')"
          host="$(printf '%s' "$status" | ${pkgs.jq}/bin/jq -r '.hostname // "deploy-target"')"
          echo
          echo "nix-connect deploy target"
          echo "  Hostname:  $host"
          if [ -n "$model" ]; then
            echo "  Model:     $model"
          fi
          echo "  Device ID: $short"
          echo "  Full ID:   $id"
          echo
        fi
      fi
    '';
  };

  services.openssh = {
    enable = true;
    settings = {
      PermitRootLogin = "prohibit-password";
      PasswordAuthentication = false;
    };
  };

  networking.networkmanager.enable = true;
  networking.hostName = lib.mkForce "deploy-target";
  services.getty.autologinUser = "nixos";

  users.users.nixos.extraGroups = [ "wheel" ];
  security.sudo.wheelNeedsPassword = false;

  image.baseName = lib.mkForce imageName;

  system.stateVersion = "25.11";
}
