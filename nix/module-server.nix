{ config, lib, pkgs, ... }:
let
  cfg = config.services.nix-connect.server;
  nixconnect = config.services.nix-connect;
  packages = import ./packages.nix { inherit pkgs; };
  extraTrafficArgs = lib.concatMap (
    entry: [ "--extra-traffic" "${entry.protocol}:${toString entry.port}" ]
  ) cfg.vpn.extraTraffic;
  extraTCPPorts = map (entry: entry.port) (lib.filter (entry: entry.protocol == "tcp") cfg.vpn.extraTraffic);
  extraUDPPorts = map (entry: entry.port) (lib.filter (entry: entry.protocol == "udp") cfg.vpn.extraTraffic);
  webPort = lib.toInt (lib.last (lib.splitString ":" cfg.web.listen));
  webEnabled = cfg.web.enable && webPort > 0;

  # Follow the host Stylix base16 palette when it is enabled. The embedded Nord
  # palette in nixconnect-web is used when no theme file is present.
  stylixColors =
    if (config.stylix.enable or false) then
      lib.filterAttrs (_: value: lib.isString value) (config.lib.stylix.colors or { })
    else
      { };
  base16Keys = [
    "base00"
    "base01"
    "base02"
    "base03"
    "base04"
    "base05"
    "base06"
    "base07"
    "base08"
    "base09"
    "base0A"
    "base0B"
    "base0C"
    "base0D"
    "base0E"
    "base0F"
  ];
  hex = value: "#${lib.removePrefix "#" value}";
  themeCss =
    if stylixColors == { } then
      ""
    else
      ''
        :root {
          color-scheme: ${config.stylix.polarity or "dark"};
        ${lib.concatStrings (
          map (
            name:
            lib.optionalString (lib.hasAttr name stylixColors) "  --${name}: ${hex stylixColors.${name}};\n"
          ) base16Keys
        )}
          --bg: var(--base00);
          --panel: var(--base01);
          --surface: var(--base01);
          --surface-2: var(--base02);
          --border: var(--base03);
          --input: var(--base00);
          --text: var(--base05);
          --text-strong: var(--base06);
          --muted: var(--base04);
          --accent: var(--base0D);
          --accent-text: var(--base00);
          --success: var(--base0B);
          --warning: var(--base0A);
          --danger: var(--base08);
          --error: var(--base08);
        }
      '';
in
{
  imports = [ ./module.nix ];

  options.services.nix-connect.server = {
    enable = lib.mkEnableOption "nix-connect server mode";

    stateDir = lib.mkOption {
      type = lib.types.str;
      default = "/var/lib/nix-connect-server/vpn";
      description = "VPN server state directory.";
    };

    socket = lib.mkOption {
      type = lib.types.str;
      default = "/run/nix-connect/vpn.sock";
      description = "Local VPN API socket shared with the daemon and webUI.";
    };

    directoryPort = lib.mkOption {
      type = lib.types.port;
      default = 5062;
      description = "VPN-only signed server directory port.";
    };

    vpn = {
      port = lib.mkOption {
        type = lib.types.port;
        default = 51820;
        description = "WireGuard UDP listen port. Also advertised unless publicPort is set.";
      };
      publicHost = lib.mkOption {
        type = lib.types.str;
        default = "";
        description = "Public hostname or address advertised to VPN clients.";
      };
      publicPort = lib.mkOption {
        type = lib.types.port;
        default = 0;
        description = "External advertised UDP port. Zero uses vpn.port.";
      };
      cidr = lib.mkOption {
        type = lib.types.str;
        default = "10.250.0.0/24";
        description = "Private IPv4 overlay CIDR.";
      };
      serverAddress = lib.mkOption {
        type = lib.types.str;
        default = "";
        description = "Optional explicit overlay server address.";
      };
      interface = lib.mkOption {
        type = lib.types.str;
        default = "nixconnect0";
        description = "WireGuard interface name.";
      };
      extraTraffic = lib.mkOption {
        type = lib.types.listOf (
          lib.types.submodule {
            options = {
              port = lib.mkOption { type = lib.types.port; };
              protocol = lib.mkOption {
                type = lib.types.enum [ "tcp" "udp" ];
              };
            };
          }
        );
        default = [ ];
        description = "Extra protocol-aware nix-connect traffic entries.";
      };
    };

    web = {
      enable = lib.mkOption {
        type = lib.types.bool;
        default = true;
        description = "Run the reduced nix-connect webUI HTTP service.";
      };
      listen = lib.mkOption {
        type = lib.types.str;
        default = "127.0.0.1:8788";
        description = "Plain HTTP listen address. Home-server owns public HTTP and PAM login.";
      };
      auth = lib.mkOption {
        type = lib.types.enum [ "header" "pam" ];
        default = "header";
        description = "Authentication mode. header expects the home-server authenticated user header; pam uses local PAM form login.";
      };
      authHeader = lib.mkOption {
        type = lib.types.str;
        default = "X-Home-Server-User";
        description = "Trusted home-server authenticated user header.";
      };
      trustLoopback = lib.mkOption {
        type = lib.types.bool;
        default = true;
        description = "Accept the home-server auth header only from loopback.";
      };
      pamService = lib.mkOption {
        type = lib.types.str;
        default = nixconnect.pamService;
        description = "PAM service for webUI form login.";
      };
    };
  };

  config = lib.mkIf cfg.enable {
    services.nix-connect.enable = lib.mkDefault true;
    services.nix-connect.serverClient.enable = lib.mkDefault true;

    boot.kernelModules = [ "wireguard" ];

    environment.etc."nix-connect/theme.css".text = themeCss;

    systemd.services.nix-connect-vpn = {
      description = "nix-connect VPN server";
      wantedBy = [ "multi-user.target" ];
      after = [ "network-online.target" ];
      wants = [ "network-online.target" ];
      path = with pkgs; [
        nftables
        iproute2
        wireguard-tools
        procps
      ];
      serviceConfig = {
        ExecStart = lib.escapeShellArgs (
          [
            "${packages.nixconnect-vpn}/bin/nixconnect-vpn"
            "--state-dir" cfg.stateDir
            "--socket" cfg.socket
            "--interface" cfg.vpn.interface
            "--port" (toString cfg.vpn.port)
            "--public-host" cfg.vpn.publicHost
            "--public-port" (toString cfg.vpn.publicPort)
            "--cidr" cfg.vpn.cidr
            "--info-port" (toString nixconnect.infoPort)
            "--control-port" (toString nixconnect.controlPort)
            "--ssh-port" (toString nixconnect.sshPort)
            "--directory-port" (toString cfg.directoryPort)
          ]
          ++ lib.optional (cfg.vpn.serverAddress != "") [
            "--server-address"
            cfg.vpn.serverAddress
          ]
          ++ extraTrafficArgs
          ++ lib.optionals webEnabled [ "--extra-traffic" "tcp:${toString webPort}" ]
        );
        Restart = "on-failure";
        StateDirectory = "nix-connect-server/vpn";
        RuntimeDirectory = "nix-connect";
        RuntimeDirectoryMode = "0750";
      };
    };

    systemd.services.nix-connect-web = lib.mkIf cfg.web.enable {
      description = "nix-connect server webUI";
      wantedBy = [ "multi-user.target" ];
      after = [ "nix-connect.service" "nix-connect-vpn.service" ];
      wants = [ "nix-connect.service" "nix-connect-vpn.service" ];
      serviceConfig = {
        ExecStart = lib.escapeShellArgs [
          "${packages.nixconnect-web}/bin/nixconnect-web"
          "--socket" nixconnect.socket
          "--vpn-socket" cfg.socket
          "--listen" cfg.web.listen
          "--auth" cfg.web.auth
          "--auth-header" cfg.web.authHeader
          "--trust-header-loopback=${lib.boolToString cfg.web.trustLoopback}"
          "--pam-service" cfg.web.pamService
          "--theme-file" "/etc/nix-connect/theme.css"
        ];
        Restart = "on-failure";
      };
    };

    networking.firewall = {
      allowedUDPPorts = [ cfg.vpn.port ];
      interfaces.${cfg.vpn.interface} = {
        allowedTCPPorts = lib.unique (
          [
            nixconnect.infoPort
            nixconnect.controlPort
            nixconnect.sshPort
            cfg.directoryPort
            # Remote control and Moonlight/Sunshine ports declared by internal/remote.
            47984
            47989
            47990
            48010
          ]
          ++ extraTCPPorts
          ++ lib.optional webEnabled webPort
        );
        allowedUDPPorts = lib.unique (
          [
            # Remote control and Moonlight/Sunshine ports declared by internal/remote.
            47998
            47999
            48000
            48002
            48010
          ]
          ++ extraUDPPorts
        );
      };
    };

    environment.systemPackages = [
      packages.nixconnect-vpn
      packages.nixconnect-web
    ];
  };
}
