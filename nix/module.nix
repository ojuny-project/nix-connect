{ config, lib, pkgs, options, ... }:
let
  cfg = config.services.nix-connect;
  packages = import ./packages.nix { inherit pkgs; };
  sunshineServiceEnabled = (options ? services.sunshine) && config.services.sunshine.enable;

  amfHeaders =
    pkgs.amf-headers.overrideAttrs (
      old:
      if old.version == "1.5.3" then
        {
          src = pkgs.fetchFromGitHub {
            owner = "GPUOpen-LibrariesAndSDKs";
            repo = "AMF";
            tag = "v${old.version}";
            hash = "sha256-A2zO8XE8ndMzjSlbM1QWOvrhFOzfO6x9JTjMVtW2h/g=";
            sparseCheckout = [ "amf/public/include" ];
          };
        }
      else
        { }
    );

  sunshine = pkgs.sunshine.override { amf-headers = amfHeaders; };

  registrationRecord = lib.optionalAttrs (cfg.registration.repository != "") {
    repository = cfg.registration.repository;
    branch = cfg.registration.branch;
    branchAuto = cfg.registration.branch == "";
    localPath = cfg.registration.localPath;
    host = cfg.registration.host;
    installMode = "pushed";
    updatesAllowed = true;
    sshUser = cfg.sshUser;
    sshPort = cfg.sshPort;
    account = cfg.initialAccount;
    updatedAt = "1970-01-01T00:00:00Z";
  };

  webGui =
    let
      settings = config.services.nix-web-gui or { };
    in
    {
      enable = settings.enable or false;
      port = settings.port or 8787;
    };

  remoteFlags = [
    "--remote=${lib.boolToString cfg.remote.enable}"
    "--remote-clipboard=${lib.boolToString cfg.remote.clipboard}"
    "--remote-auto-accept-cast=${lib.boolToString cfg.remote.autoAcceptCast}"
    "--remote-idle-timeout" (toString cfg.remote.idleTimeout)
    "--remote-capture" cfg.remote.capture
    "--remote-output" cfg.remote.output
    "--remote-helper" "${packages.nixconnect-session}/bin/nixconnect-session"
    "--remote-sunshine" "${config.security.wrapperDir}/nixconnect-sunshine"
    "--remote-moonlight" "${pkgs.moonlight-qt}/bin/moonlight"
    "--remote-chooser" "${pkgs.wlr-utils}/bin/wlr-chooser"
    "--remote-xdotool" "${pkgs.xdotool}/bin/xdotool"
    "--remote-xprop" "${pkgs.xprop}/bin/xprop"
    "--remote-fontconfig-lib" "${pkgs.fontconfig.lib}/lib"
  ];

  serverConfig = if cfg ? server then cfg.server else { };
  serverVPN = serverConfig.vpn or { };
  serverWeb = if serverConfig ? web then serverConfig.web else { };
  serverMode = serverConfig.enable or false;
  serverWebPort =
    let
      listen = serverWeb.listen or "127.0.0.1:8788";
      parts = lib.splitString ":" listen;
    in
    lib.toInt (lib.last parts);
  vpnInterface =
    if serverMode then serverVPN.interface or "nixconnect0" else cfg.serverClient.vpnInterface;
  serverFlags =
    lib.optionals serverMode (
      [
        "--server-mode"
        "--vpn-socket" (serverConfig.socket or "/run/nix-connect/vpn.sock")
        "--vpn-interface" vpnInterface
        "--server-directory-port" (toString (serverConfig.directoryPort or 5062))
        "--server-web=${lib.boolToString (serverWeb.enable or false)}"
        "--server-web-port" (toString serverWebPort)
      ]
      ++ lib.concatMap (
        entry: [ "--vpn-extra-traffic" "${entry.protocol}:${toString entry.port}" ]
      ) (serverVPN.extraTraffic or [ ])
    )
    ++ lib.optionals (!serverMode && cfg.serverClient.enable) [
      "--vpn-client"
      "--vpn-interface" vpnInterface
    ];

  daemonArguments = [
    "--state-dir" cfg.stateDir
    "--info-port" (toString cfg.infoPort)
    "--control-port" (toString cfg.controlPort)
    "--socket" cfg.socket
    "--agent-socket" cfg.agentSocket
    "--kind" cfg.kind
    "--account" cfg.initialAccount
    "--ssh-user" cfg.sshUser
    "--ssh-port" (toString cfg.sshPort)
    "--web-gui=${lib.boolToString webGui.enable}"
    "--web-gui-port" (toString webGui.port)
    "--authorized-keys-file" cfg.adminAuthorizedKeyFile
    "--pam-service" cfg.pamService
    "--discovery-auto=${lib.boolToString cfg.discovery.auto}"
    "--discovery-interval" (toString cfg.discovery.interval)
    "--discovery-timeout" (toString cfg.discovery.timeout)
    "--discovery-workers" (toString cfg.discovery.workers)
    "--magic-rollback=${lib.boolToString cfg.magicRollback.enable}"
    "--magic-mode" cfg.magicRollback.mode
    "--magic-auto-timeout" (toString cfg.magicRollback.automaticTimeout)
    "--magic-manual-timeout" (toString cfg.magicRollback.manualTimeout)
  ] ++ remoteFlags ++ serverFlags ++ lib.concatMap (range: [ "--discovery-range" range ]) cfg.discovery.ranges;
in
{
  options.services.nix-connect = {
    enable = lib.mkEnableOption "nix-connect";

    kind = lib.mkOption {
      type = lib.types.enum [ "installed" "live" ];
      default = "installed";
      description = "Device kind advertised on the public plane.";
    };

    package = lib.mkOption {
      type = lib.types.package;
      default = packages.nixconnect-daemon;
    };

    cliPackage = lib.mkOption {
      type = lib.types.package;
      default = packages.nixconnect;
    };

    guiPackage = lib.mkOption {
      type = lib.types.package;
      default = packages.nixconnect-gui;
    };

    cli.enable = lib.mkOption {
      type = lib.types.bool;
      default = true;
    };

    gui.enable = lib.mkOption {
      type = lib.types.bool;
      default = false;
    };

    infoPort = lib.mkOption {
      type = lib.types.port;
      default = 5060;
    };

    controlPort = lib.mkOption {
      type = lib.types.port;
      default = 5061;
    };

    socket = lib.mkOption {
      type = lib.types.str;
      default = "/run/nix-connect/control.sock";
    };

    agentSocket = lib.mkOption {
      type = lib.types.str;
      default = "/run/nix-connect/agent.sock";
    };

    stateDir = lib.mkOption {
      type = lib.types.str;
      default = "/var/lib/nix-connect";
    };

    initialAccount = lib.mkOption {
      type = lib.types.str;
      default = "nixos";
      description = "Account advertised as the default SSH and consent account.";
    };

    members = lib.mkOption {
      type = lib.types.listOf lib.types.str;
      default = [ cfg.initialAccount ];
      description = "Accounts allowed to use the local control and agent sockets.";
    };

    sshUser = lib.mkOption {
      type = lib.types.str;
      default = cfg.initialAccount;
    };

    sshPort = lib.mkOption {
      type = lib.types.port;
      default = 22;
    };

    pamService = lib.mkOption {
      type = lib.types.str;
      default = "nixconnect";
    };

    discovery = {
      auto = lib.mkOption {
        type = lib.types.bool;
        default = true;
      };
      ranges = lib.mkOption {
        type = lib.types.listOf lib.types.str;
        default = [ ];
      };
      interval = lib.mkOption {
        type = lib.types.int;
        default = 60;
      };
      timeout = lib.mkOption {
        type = lib.types.int;
        default = 2;
      };
      workers = lib.mkOption {
        type = lib.types.int;
        default = 64;
      };
    };

    trustedNetworks = lib.mkOption {
      type = lib.types.listOf lib.types.str;
      default = [ ];
    };

    publicIpUrl = lib.mkOption {
      type = lib.types.str;
      default = "";
    };

    magicRollback = {
      enable = lib.mkOption {
        type = lib.types.bool;
        default = true;
      };
      mode = lib.mkOption {
        type = lib.types.enum [ "automatic" "manual" ];
        default = "automatic";
      };
      automaticTimeout = lib.mkOption {
        type = lib.types.int;
        default = 60;
      };
      manualTimeout = lib.mkOption {
        type = lib.types.int;
        default = 600;
      };
    };

    openFirewall = lib.mkOption {
      type = lib.types.bool;
      default = true;
    };

    serverClient = {
      enable = lib.mkOption {
        type = lib.types.bool;
        default = true;
        description = "Enable daemon-side automatic join and directory use for a discovered nix-connect server VPN.";
      };
      vpnInterface = lib.mkOption {
        type = lib.types.str;
        default = "nixconnect0";
        description = "WireGuard interface used for the server-mode VPN client.";
      };
    };

    remote = {
      enable = lib.mkOption {
        type = lib.types.bool;
        default = false;
        description = "Allow other systems to remote into or cast to this device. Outbound remote-in and cast are always available.";
      };

      clipboard = lib.mkOption {
        type = lib.types.bool;
        default = true;
        description = "Enable UTF-8 text clipboard sync for remote-in sessions.";
      };

      autoAcceptCast = lib.mkOption {
        type = lib.types.bool;
        default = false;
        description = "Accept incoming cast requests without a local approval prompt. Enable by default on console devices.";
      };

      idleTimeout = lib.mkOption {
        type = lib.types.int;
        default = 120;
        description = "Seconds without a connected client before a Sunshine session stops.";
      };

      capture = lib.mkOption {
        type = lib.types.enum [ "kms" "auto" "wlr" "portal" ];
        default = "kms";
        description = "Sunshine capture backend.";
      };

      output = lib.mkOption {
        type = lib.types.str;
        default = "";
        description = "Optional Sunshine output name. Empty selects the only connected output automatically and opens wlr-chooser when multiple outputs are connected.";
      };
    };

    adminAuthorizedKey = lib.mkOption {
      type = lib.types.str;
      default = "";
      description = "Management SSH public key seeded into the manager key file on first start.";
    };

    adminAuthorizedKeyFile = lib.mkOption {
      type = lib.types.str;
      default = "${cfg.stateDir}/admin_authorized_keys";
      description = "File that sshd reads for accepted management keys. The daemon rewrites it on pairing, re-deploy and panic.";
    };

    registration = {
      repository = lib.mkOption {
        type = lib.types.str;
        default = "";
        description = "Repository URL or path used to register this device to itself.";
      };

      branch = lib.mkOption {
        type = lib.types.str;
        default = "";
        description = "Branch for self-registration. Empty resolves the checked-out branch of a local repository at runtime.";
      };

      localPath = lib.mkOption {
        type = lib.types.str;
        default = "";
        description = "Path of the local flake checkout on this device. Empty derives it from the repository or the account home.";
      };

      host = lib.mkOption {
        type = lib.types.str;
        default = "";
        description = "nixosConfigurations host attribute used for self-registration.";
      };
    };
  };

  config = lib.mkIf cfg.enable {
    users.groups.nix-connect = { };

    # The VPN is managed by nix-connect directly. Keep NetworkManager from
    # adopting the interface as an external WireGuard profile that desktop VPN
    # panels expose and can disconnect.
    networking.networkmanager.unmanaged =
      lib.optional (serverMode || cfg.serverClient.enable) "interface-name:${vpnInterface}";

    boot.kernelModules = lib.mkIf cfg.serverClient.enable [ "wireguard" ];

    hardware.uinput.enable = true;

    services.udev.packages = lib.optional (!sunshineServiceEnabled) sunshine;

    users.groups.uinput.members =
      lib.unique (
        lib.mapAttrsToList (name: _: name) (lib.filterAttrs (_: user: user.isNormalUser) config.users.users)
        ++ cfg.members
        ++ [ cfg.initialAccount ]
      );

    programs.moonlight-qt.enable = true;
    services.pipewire.enable = lib.mkDefault true;

    security.wrappers.nixconnect-sunshine = {
      owner = "root";
      group = "root";
      source = lib.getExe sunshine;
      capabilities = "cap_sys_admin+ep";
    };

    security.polkit.enable = true;

    nix.settings.experimental-features = [ "nix-command" "flakes" ];

    environment.etc."polkit-1/actions/org.ojuny.nixconnect.panic.policy".text = ''
      <?xml version="1.0" encoding="UTF-8"?>
      <!DOCTYPE policyconfig PUBLIC "-//freedesktop//DTD PolicyKit Policy Configuration 1.0//EN"
       "http://www.freedesktop.org/standards/PolicyKit/1/policyconfig.dtd">
      <policyconfig>
        <vendor>nix-connect</vendor>
        <action id="org.ojuny.nixconnect.panic">
          <description>Remove every manager key from this device</description>
          <message>Authentication is required to stop this device from being managed</message>
          <defaults>
            <allow_any>no</allow_any>
            <allow_inactive>no</allow_inactive>
            <allow_active>auth_admin_keep</allow_active>
          </defaults>
        </action>
      </policyconfig>
    '';

    systemd.services.nix-connect = {
      description = "nix-connect daemon";
      wantedBy = [ "multi-user.target" ];
      after = [ "network-online.target" ];
      wants = [ "network-online.target" ];
      path = [ pkgs.polkit "/run/current-system/sw" ];
      preStart = lib.concatStringsSep "\n" (
        lib.optional (cfg.adminAuthorizedKey != "") ''
          if [ ! -e ${cfg.adminAuthorizedKeyFile} ]; then
            install -m 0644 /dev/null ${cfg.adminAuthorizedKeyFile}
            cat > ${cfg.adminAuthorizedKeyFile} <<'EOF'
          ${cfg.adminAuthorizedKey}
          EOF
          fi
        ''
        ++ lib.optional (cfg.registration.repository != "" && cfg.registration.host != "") ''
          if [ ! -e ${cfg.stateDir}/registration.json ]; then
            cat > ${cfg.stateDir}/registration.json <<'EOF'
          ${builtins.toJSON registrationRecord}
          EOF
            chmod 0600 ${cfg.stateDir}/registration.json
          fi
        ''
      );
      serviceConfig = {
        ExecStart = "${cfg.package}/bin/nixconnect-daemon ${lib.escapeShellArgs daemonArguments}";
        Group = "nix-connect";
        StateDirectory = "nix-connect";
        RuntimeDirectory = "nix-connect";
        RuntimeDirectoryMode = "0750";
        Restart = "on-failure";
      };
    };

    users.users = lib.genAttrs (lib.unique (cfg.members ++ [ cfg.initialAccount ])) (name: {
      extraGroups = [ "nix-connect" ];
    });

    services.openssh = {
      enable = true;
      authorizedKeysFiles = lib.optional (cfg.adminAuthorizedKeyFile != "") cfg.adminAuthorizedKeyFile;
    };

    networking.firewall = lib.mkMerge [
      (lib.mkIf cfg.openFirewall {
        allowedTCPPorts = [ cfg.infoPort cfg.controlPort cfg.sshPort ];
      })
      # Allow the nix-connect traffic allowlist on the client VPN interface even
      # when the host firewall opens the LAN ports only on a specific interface.
      (lib.mkIf (!serverMode && cfg.serverClient.enable) {
        interfaces.${vpnInterface} = {
          allowedTCPPorts = lib.unique [
            cfg.infoPort
            cfg.controlPort
            cfg.sshPort
            # Remote control and Moonlight/Sunshine ports declared by internal/remote.
            47984
            47989
            47990
            48010
          ];
          allowedUDPPorts = [
            47998
            47999
            48000
            48002
            48010
          ];
        };
      })
    ];

    security.pam.services.${cfg.pamService} = { };

    environment.systemPackages =
      lib.optional cfg.cli.enable cfg.cliPackage
      ++ lib.optional cfg.gui.enable cfg.guiPackage
      ++ [
        packages.nixconnect-session
        pkgs.wl-clipboard
        pkgs.xclip
      ]
      ++ lib.optional (!sunshineServiceEnabled) sunshine
      ++ lib.optionals cfg.serverClient.enable [
        pkgs.iproute2
        pkgs.wireguard-tools
        pkgs.nftables
      ];
  };
}
