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
    connect-timeout = 30;
    download-attempts = 10;
    stalled-download-timeout = 600;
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
