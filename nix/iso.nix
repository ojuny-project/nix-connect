{ config, lib, pkgs, modulesPath, ... }:
let
  packages = import ./packages.nix { inherit pkgs; };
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

  # A deploy opens a monitor on tty2 while tty1 keeps the autologin console
  # and the nmtui instructions.
  systemd.services.nix-connect-monitor = {
    description = "nix-connect deployment monitor";
    wantedBy = [ "multi-user.target" ];
    after = [ "nix-connect.service" ];
    wants = [ "nix-connect.service" ];
    conflicts = [ "getty@tty2.service" ];
    environment.TERM = "linux";
    serviceConfig = {
      ExecStart = "${packages.nixconnect-monitor}/bin/nixconnect-monitor";
      Restart = "always";
      RestartSec = 1;
      TTYPath = "/dev/tty2";
      StandardInput = "tty-force";
      StandardOutput = "tty";
      StandardError = "tty";
      TTYReset = true;
      TTYVHangup = true;
    };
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
  # The daemon writes the banner at startup, so showing it does not depend on
  # the control socket or on the login shell reaching the daemon in time.
  environment.etc."profile.d/nix-connect-banner.sh" = {
    mode = "0755";
    text = ''
      if [ -t 1 ] && [ -z "''${NIX_CONNECT_BANNER_SHOWN:-}" ]; then
        export NIX_CONNECT_BANNER_SHOWN=1
        if [ -s /var/lib/nix-connect/console-banner ]; then
          cat /var/lib/nix-connect/console-banner
        fi
      fi
    '';
  };

  # Autologin means no login prompt is left open, so the same banner is also
  # printed once the getty is running.
  systemd.services.nix-connect-console-banner = {
    description = "Print the nix-connect device identity on the console";
    wantedBy = [ "multi-user.target" ];
    after = [ "getty@tty1.service" ];
    serviceConfig = {
      Type = "oneshot";
      RemainAfterExit = true;
    };
    script = ''
      banner=/var/lib/nix-connect/console-banner
      for attempt in $(seq 1 40); do
        if [ -s "$banner" ]; then
          break
        fi
        sleep 0.5
      done
      if [ -s "$banner" ]; then
        cat "$banner" > /dev/tty1 || true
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
