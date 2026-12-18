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
    cfgOf
    deploy
    execStartOf
    pkgNames
    ;
  cfg =
    extra:
    (h.mkSystem [
      { services.nix-connect.enable = true; }
      extra
    ]).config;
  cfgRaw = extra: cfgOf extra;
  defaultCfg = cfg { };
  exec = execStartOf;
  listDiffCount = a: b: lib.length (lib.filter (pair: pair.fst != pair.snd) (lib.zipLists a b));
  countToken = token: tokens: lib.length (lib.filter (t: t == token) tokens);
in
{
  # INVENTORY: module.1.1
  light-nix-module-1-1 = check "module.1.1" (
    let
      c = cfgRaw { };
    in
    c.services.nix-connect.enable == false
    && !(c.systemd.services ? nix-connect)
    && !(c.users.groups ? nix-connect)
    && !(c.security.pam.services ? nixconnect)
    && c.networking.firewall.allowedTCPPorts == [ ]
    && !(lib.elem "nixconnect" (pkgNames c))
  );

  # INVENTORY: module.1.2
  light-nix-module-1-2 = check "module.1.2" (
    let
      c = cfg { services.nix-connect.enable = true; };
    in
    c.services.nix-connect.enable
    && c.systemd.services ? nix-connect
    && c.users.groups ? nix-connect
    && c.security.pam.services ? nixconnect
  );

  # INVENTORY: module.1.3
  light-nix-module-1-3 = check "module.1.3" (
    (h.mkSystem [ { } ]).options.services.nix-connect.enable.description
    == "Whether to enable nix-connect."
  );

  # INVENTORY: module.1.4
  light-nix-module-1-4 = check "module.1.4" (
    let
      c = cfgRaw { services.nix-connect.enable = false; };
    in
    !(c.systemd.services ? nix-connect)
  );

  # INVENTORY: module.2.1
  light-nix-module-2-1 = check "module.2.1" (defaultCfg.services.nix-connect.kind == "installed");

  # INVENTORY: module.2.2
  light-nix-module-2-2 =
    h.fails "module.2.2"
      (cfg { services.nix-connect.kind = "bogus"; }).services.nix-connect.kind;

  # INVENTORY: module.2.3
  light-nix-module-2-3 = check "module.2.3" (
    h.has "--kind live" (
      exec (cfg {
        services.nix-connect.kind = "live";
      })
    )
  );

  # INVENTORY: module.2.4
  light-nix-module-2-4 = check "module.2.4" (deploy.services.nix-connect.kind == "live");

  # INVENTORY: module.3.1
  light-nix-module-3-1 = check "module.3.1" (
    defaultCfg.services.nix-connect.package.outPath == h.packages.nixconnect-daemon.outPath
  );

  # INVENTORY: module.3.2
  light-nix-module-3-2 = check "module.3.2" (
    let
      c = cfg { services.nix-connect.package = pkgs.hello; };
    in
    c.services.nix-connect.package.outPath == pkgs.hello.outPath
    && h.has "/bin/nixconnect-daemon" (exec c)
  );

  # INVENTORY: module.3.3
  light-nix-module-3-3 = check "module.3.3" (
    let
      c = cfg { };
    in
    c.services.nix-connect.package.outPath == h.packages.nixconnect-daemon.outPath
    && h.has "/bin/nixconnect-daemon" (exec c)
  );

  # INVENTORY: module.3.4
  light-nix-module-3-4 = check "module.3.4" (
    let
      c = cfg { services.nix-connect.package = pkgs.hello; };
    in
    c.services.nix-connect.package.outPath == pkgs.hello.outPath
    && h.has "/bin/nixconnect-daemon" (exec c)
  );

  # INVENTORY: module.4.1
  light-nix-module-4-1 = check "module.4.1" (
    defaultCfg.services.nix-connect.cliPackage.outPath == h.packages.nixconnect.outPath
  );

  # INVENTORY: module.4.2
  light-nix-module-4-2 = check "module.4.2" (
    let
      c = cfg {
        services.nix-connect.cli.enable = true;
        services.nix-connect.cliPackage = pkgs.hello;
      };
    in
    lib.elem "hello" (pkgNames c)
  );

  # INVENTORY: module.4.3
  light-nix-module-4-3 = check "module.4.3" (
    exec (cfg {
      services.nix-connect.cliPackage = pkgs.hello;
    }) == exec defaultCfg
  );

  # INVENTORY: module.5.1
  light-nix-module-5-1 = check "module.5.1" (
    defaultCfg.services.nix-connect.guiPackage.outPath == h.packages.nixconnect-gui.outPath
  );

  # INVENTORY: module.5.2
  light-nix-module-5-2 = check "module.5.2" (!(lib.elem "nixconnect-gui" (pkgNames defaultCfg)));

  # INVENTORY: module.5.3
  light-nix-module-5-3 = check "module.5.3" (
    let
      c = cfg {
        services.nix-connect.gui.enable = true;
        services.nix-connect.guiPackage = pkgs.hello;
      };
    in
    lib.elem "hello" (pkgNames c)
  );

  # INVENTORY: module.6.1
  light-nix-module-6-1 = check "module.6.1" (
    defaultCfg.services.nix-connect.cli.enable == true && lib.elem "nixconnect" (pkgNames defaultCfg)
  );

  # INVENTORY: module.6.2
  light-nix-module-6-2 = check "module.6.2" (
    let
      c = cfg { services.nix-connect.cli.enable = false; };
    in
    !(lib.elem "nixconnect" (pkgNames c))
    && c.systemd.services ? nix-connect
    && c.users.groups ? nix-connect
  );

  # INVENTORY: module.6.3
  light-nix-module-6-3 = check "module.6.3" (
    exec (cfg {
      services.nix-connect.cli.enable = false;
    }) == exec defaultCfg
  );

  # INVENTORY: module.7.1
  light-nix-module-7-1 = check "module.7.1" (
    defaultCfg.services.nix-connect.gui.enable == false
    && !(lib.elem "nixconnect-gui" (pkgNames defaultCfg))
  );

  # INVENTORY: module.7.2
  light-nix-module-7-2 = check "module.7.2" (
    lib.elem "nixconnect-gui" (
      pkgNames (cfg {
        services.nix-connect.gui.enable = true;
      })
    )
  );

  # INVENTORY: module.7.3
  light-nix-module-7-3 = check "module.7.3" (
    let
      guiOnly = pkgNames (cfg {
        services.nix-connect.gui.enable = true;
        services.nix-connect.cli.enable = false;
      });
      cliOnly = pkgNames (cfg {
        services.nix-connect.gui.enable = false;
        services.nix-connect.cli.enable = true;
      });
    in
    lib.elem "nixconnect-gui" guiOnly
    && !(lib.elem "nixconnect" guiOnly)
    && lib.elem "nixconnect" cliOnly
    && !(lib.elem "nixconnect-gui" cliOnly)
  );

  # INVENTORY: module.8.1
  light-nix-module-8-1 = check "module.8.1" (defaultCfg.services.nix-connect.infoPort == 5060);

  # INVENTORY: module.8.2
  light-nix-module-8-2 = check "module.8.2" (
    h.has "--info-port 6060" (
      exec (cfg {
        services.nix-connect.infoPort = 6060;
      })
    )
  );

  # INVENTORY: module.8.3
  light-nix-module-8-3 =
    h.fails "module.8.3"
      (cfg { services.nix-connect.infoPort = 70000; }).services.nix-connect.infoPort;

  # INVENTORY: module.8.4
  light-nix-module-8-4 = check "module.8.4" (
    let
      c = cfg {
        services.nix-connect.infoPort = 6060;
        services.nix-connect.openFirewall = true;
      };
    in
    lib.elem 6060 c.networking.firewall.allowedTCPPorts
  );

  # INVENTORY: module.9.1
  light-nix-module-9-1 = check "module.9.1" (defaultCfg.services.nix-connect.controlPort == 5061);

  # INVENTORY: module.9.2
  light-nix-module-9-2 = check "module.9.2" (
    h.has "--control-port 6061" (
      exec (cfg {
        services.nix-connect.controlPort = 6061;
      })
    )
  );

  # INVENTORY: module.9.3
  light-nix-module-9-3 =
    h.fails "module.9.3"
      (cfg { services.nix-connect.controlPort = 70000; }).services.nix-connect.controlPort;

  # INVENTORY: module.9.4
  light-nix-module-9-4 = check "module.9.4" (
    let
      c = cfg {
        services.nix-connect.controlPort = 6061;
        services.nix-connect.openFirewall = true;
      };
    in
    lib.elem 6061 c.networking.firewall.allowedTCPPorts
  );

  # INVENTORY: module.10.1
  light-nix-module-10-1 = check "module.10.1" (
    defaultCfg.services.nix-connect.socket == "/run/nix-connect/control.sock"
  );

  # INVENTORY: module.10.2
  light-nix-module-10-2 = check "module.10.2" (
    h.has "--socket /tmp/custom.sock" (
      exec (cfg {
        services.nix-connect.socket = "/tmp/custom.sock";
      })
    )
  );

  # INVENTORY: module.10.3
  light-nix-module-10-3 = check "module.10.3" (
    (cfg { services.nix-connect.socket = "/tmp/custom.sock"; })
    .systemd.services.nix-connect.serviceConfig.RuntimeDirectory == "nix-connect"
  );

  # INVENTORY: module.10.4
  light-nix-module-10-4 = check "module.10.4" (
    let
      one = cfg { services.nix-connect.socket = "/tmp/one.sock"; };
      two = cfg { services.nix-connect.socket = "/tmp/two.sock"; };
    in
    one.services.nix-connect.socket != two.services.nix-connect.socket
    && h.has "--socket /tmp/one.sock" (exec one)
    && h.has "--socket /tmp/two.sock" (exec two)
  );

  # INVENTORY: module.11.1
  light-nix-module-11-1 = check "module.11.1" (
    defaultCfg.services.nix-connect.agentSocket == "/run/nix-connect/agent.sock"
  );

  # INVENTORY: module.11.2
  light-nix-module-11-2 = check "module.11.2" (
    h.has "--agent-socket /tmp/agent.sock" (
      exec (cfg {
        services.nix-connect.agentSocket = "/tmp/agent.sock";
      })
    )
  );

  # INVENTORY: module.12.1
  light-nix-module-12-1 = check "module.12.1" (
    defaultCfg.services.nix-connect.stateDir == "/var/lib/nix-connect"
  );

  # INVENTORY: module.12.2
  light-nix-module-12-2 = check "module.12.2" (
    let
      c = cfg {
        services.nix-connect.stateDir = "/srv/nix-connect";
        services.nix-connect.adminAuthorizedKey = "ssh-ed25519 AAAA admin";
      };
    in
    h.has "--state-dir /srv/nix-connect" (exec c)
    && h.has "/srv/nix-connect/admin_authorized_keys" c.systemd.services.nix-connect.preStart
  );

  # INVENTORY: module.12.3
  light-nix-module-12-3 = check "module.12.3" (
    (cfg { services.nix-connect.stateDir = "/srv/nix-connect"; })
    .systemd.services.nix-connect.serviceConfig.StateDirectory == "nix-connect"
  );

  # INVENTORY: module.13.1
  light-nix-module-13-1 = check "module.13.1" (
    defaultCfg.services.nix-connect.initialAccount == "nixos"
  );

  # INVENTORY: module.13.2
  light-nix-module-13-2 = check "module.13.2" (
    h.has "--account admin" (
      exec (cfg {
        services.nix-connect.initialAccount = "admin";
      })
    )
  );

  # INVENTORY: module.13.3
  light-nix-module-13-3 = check "module.13.3" (
    (cfg { services.nix-connect.initialAccount = "admin"; }).services.nix-connect.members == [ "admin" ]
  );

  # INVENTORY: module.14.1
  light-nix-module-14-1 = check "module.14.1" (
    defaultCfg.services.nix-connect.members == [ "nixos" ]
  );

  # INVENTORY: module.14.2
  light-nix-module-14-2 = check "module.14.2" (
    let
      names = builtins.attrNames (cfg { services.nix-connect.members = [ "alice" ]; }).users.users;
    in
    lib.elem "alice" names && lib.elem "nixos" names
  );

  # INVENTORY: module.14.3
  light-nix-module-14-3 = check "module.14.3" (
    let
      c = cfg {
        services.nix-connect.members = [
          "alice"
          "alice"
          "nixos"
        ];
      };
      groups = c.users.users.alice.extraGroups;
    in
    lib.count (group: group == "nix-connect") groups == 1
  );

  # INVENTORY: module.14.4
  light-nix-module-14-4 = check "module.14.4" (
    let
      c = cfg {
        services.nix-connect.members = [
          "alice"
          "bob"
        ];
      };
    in
    lib.all (name: lib.elem "nix-connect" c.users.users.${name}.extraGroups) [
      "alice"
      "bob"
      "nixos"
    ]
  );

  # INVENTORY: module.15.1
  light-nix-module-15-1 = check "module.15.1" (defaultCfg.services.nix-connect.sshUser == "nixos");

  # INVENTORY: module.15.2
  light-nix-module-15-2 = check "module.15.2" (
    (cfg { services.nix-connect.initialAccount = "admin"; }).services.nix-connect.sshUser == "admin"
  );

  # INVENTORY: module.15.3
  light-nix-module-15-3 = check "module.15.3" (
    (cfg {
      services.nix-connect.initialAccount = "admin";
      services.nix-connect.sshUser = "ops";
    }).services.nix-connect.sshUser == "ops"
  );

  # INVENTORY: module.15.4
  light-nix-module-15-4 = check "module.15.4" (
    h.has "--ssh-user ops" (
      exec (cfg {
        services.nix-connect.sshUser = "ops";
      })
    )
  );

  # INVENTORY: module.16.1
  light-nix-module-16-1 = check "module.16.1" (defaultCfg.services.nix-connect.sshPort == 22);

  # INVENTORY: module.16.2
  light-nix-module-16-2 = check "module.16.2" (
    h.has "--ssh-port 2222" (
      exec (cfg {
        services.nix-connect.sshPort = 2222;
      })
    )
  );

  # INVENTORY: module.16.3
  light-nix-module-16-3 =
    h.fails "module.16.3"
      (cfg { services.nix-connect.sshPort = 70000; }).services.nix-connect.sshPort;

  # INVENTORY: module.17.1
  light-nix-module-17-1 = check "module.17.1" (
    defaultCfg.services.nix-connect.pamService == "nixconnect"
  );

  # INVENTORY: module.17.2
  light-nix-module-17-2 = check "module.17.2" (
    let
      c = cfg { services.nix-connect.pamService = "custom-pam"; };
    in
    c.security.pam.services ? custom-pam && !(c.security.pam.services ? nixconnect)
  );

  # INVENTORY: module.17.3
  light-nix-module-17-3 = check "module.17.3" (
    h.has "--pam-service custom-pam" (
      exec (cfg {
        services.nix-connect.pamService = "custom-pam";
      })
    )
  );

  # INVENTORY: module.18.1
  light-nix-module-18-1 = check "module.18.1" (
    defaultCfg.services.nix-connect.discovery.auto == true
    && h.has "--discovery-auto=true" (exec defaultCfg)
  );

  # INVENTORY: module.18.2
  light-nix-module-18-2 = check "module.18.2" (
    h.has "--discovery-auto=false" (
      exec (cfg {
        services.nix-connect.discovery.auto = false;
      })
    )
  );

  # INVENTORY: module.18.3
  light-nix-module-18-3 = check "module.18.3" (
    h.has "--discovery-auto=true" (
      exec (cfg {
        services.nix-connect.discovery.auto = true;
      })
    )
    && h.has "--discovery-auto=false" (
      exec (cfg {
        services.nix-connect.discovery.auto = false;
      })
    )
  );

  # INVENTORY: module.18.4
  light-nix-module-18-4 = check "module.18.4" ((cfg { }).services.nix-connect.discovery.auto == true);

  # INVENTORY: module.19.1
  light-nix-module-19-1 = check "module.19.1" (
    defaultCfg.services.nix-connect.discovery.ranges == [ ]
    && !(h.has "--discovery-range" (exec defaultCfg))
  );

  # INVENTORY: module.19.2
  light-nix-module-19-2 = check "module.19.2" (
    let
      tokens = lib.splitString " " (
        exec (cfg {
          services.nix-connect.discovery.ranges = [
            "10.0.0.0/24"
            "10.0.1.0/24"
          ];
        })
      );
    in
    countToken "--discovery-range" tokens == 2
  );

  # INVENTORY: module.19.3
  light-nix-module-19-3 = check "module.19.3" (
    let
      tokens = lib.splitString " " (
        exec (cfg {
          services.nix-connect.discovery.ranges = [
            "10.0.2.0/24"
            "10.0.0.0/24"
            "10.0.1.0/24"
          ];
        })
      );
    in
    h.inOrder [ "10.0.2.0/24" "10.0.0.0/24" "10.0.1.0/24" ] tokens
  );

  # INVENTORY: module.20.1
  light-nix-module-20-1 = check "module.20.1" (
    defaultCfg.services.nix-connect.discovery.interval == 60
  );

  # INVENTORY: module.20.2
  light-nix-module-20-2 = check "module.20.2" (
    h.has "--discovery-interval 15" (
      exec (cfg {
        services.nix-connect.discovery.interval = 15;
      })
    )
  );

  # INVENTORY: module.21.1
  light-nix-module-21-1 = check "module.21.1" (
    defaultCfg.services.nix-connect.discovery.timeout == 2
  );

  # INVENTORY: module.21.2
  light-nix-module-21-2 = check "module.21.2" (
    h.has "--discovery-timeout 5" (
      exec (cfg {
        services.nix-connect.discovery.timeout = 5;
      })
    )
  );

  # INVENTORY: module.22.1
  light-nix-module-22-1 = check "module.22.1" (
    defaultCfg.services.nix-connect.discovery.workers == 64
  );

  # INVENTORY: module.22.2
  light-nix-module-22-2 = check "module.22.2" (
    h.has "--discovery-workers 8" (
      exec (cfg {
        services.nix-connect.discovery.workers = 8;
      })
    )
  );

  # INVENTORY: module.23.1
  light-nix-module-23-1 = check "module.23.1" (
    defaultCfg.services.nix-connect.trustedNetworks == [ ]
  );

  # INVENTORY: module.23.2
  light-nix-module-23-2 = check "module.23.2" (
    exec (cfg {
      services.nix-connect.trustedNetworks = [ "10.0.0.0/8" ];
    }) == exec defaultCfg
  );

  # INVENTORY: module.24.1
  light-nix-module-24-1 = check "module.24.1" (defaultCfg.services.nix-connect.publicIpUrl == "");

  # INVENTORY: module.24.2
  light-nix-module-24-2 = check "module.24.2" (
    exec (cfg {
      services.nix-connect.publicIpUrl = "http://example.invalid/ip";
    }) == exec defaultCfg
  );

  # INVENTORY: module.25.1
  light-nix-module-25-1 = check "module.25.1" (
    defaultCfg.services.nix-connect.magicRollback.enable == true
    && h.has "--magic-rollback=true" (exec defaultCfg)
  );

  # INVENTORY: module.25.2
  light-nix-module-25-2 = check "module.25.2" (
    h.has "--magic-rollback=false" (
      exec (cfg {
        services.nix-connect.magicRollback.enable = false;
      })
    )
  );

  # INVENTORY: module.26.1
  light-nix-module-26-1 = check "module.26.1" (
    defaultCfg.services.nix-connect.magicRollback.mode == "automatic"
  );

  # INVENTORY: module.26.2
  light-nix-module-26-2 = check "module.26.2" (
    h.has "--magic-mode manual" (
      exec (cfg {
        services.nix-connect.magicRollback.mode = "manual";
      })
    )
  );

  # INVENTORY: module.26.3
  light-nix-module-26-3 =
    h.fails "module.26.3"
      (cfg { services.nix-connect.magicRollback.mode = "auto"; }).services.nix-connect.magicRollback.mode;

  # INVENTORY: module.27.1
  light-nix-module-27-1 = check "module.27.1" (
    defaultCfg.services.nix-connect.magicRollback.automaticTimeout == 60
  );

  # INVENTORY: module.27.2
  light-nix-module-27-2 = check "module.27.2" (
    h.has "--magic-auto-timeout 45" (
      exec (cfg {
        services.nix-connect.magicRollback.automaticTimeout = 45;
      })
    )
  );

  # INVENTORY: module.28.1
  light-nix-module-28-1 = check "module.28.1" (
    defaultCfg.services.nix-connect.magicRollback.manualTimeout == 600
  );

  # INVENTORY: module.28.2
  light-nix-module-28-2 = check "module.28.2" (
    h.has "--magic-manual-timeout 900" (
      exec (cfg {
        services.nix-connect.magicRollback.manualTimeout = 900;
      })
    )
  );

  # INVENTORY: module.29.1
  light-nix-module-29-1 = check "module.29.1" (
    defaultCfg.services.nix-connect.openFirewall == true
    &&
      defaultCfg.networking.firewall.allowedTCPPorts == [
        22
        5060
        5061
      ]
  );

  # INVENTORY: module.29.2
  light-nix-module-29-2 = check "module.29.2" (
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

  # INVENTORY: module.29.3
  light-nix-module-29-3 = check "module.29.3" (
    defaultCfg.networking.firewall.allowedTCPPorts == [
      22
      5060
      5061
    ]
    && defaultCfg.networking.firewall.allowedUDPPorts == [ ]
    && !(h.has "--discovery-range" (exec defaultCfg))
  );

  # INVENTORY: module.30.1
  light-nix-module-30-1 = check "module.30.1" (
    defaultCfg.services.nix-connect.adminAuthorizedKey == ""
    && defaultCfg.systemd.services.nix-connect.preStart == ""
  );

  # INVENTORY: module.30.2
  light-nix-module-30-2 = check "module.30.2" (
    let
      c = cfg { services.nix-connect.adminAuthorizedKey = "ssh-ed25519 AAAA admin"; };
    in
    h.has "admin_authorized_keys" c.systemd.services.nix-connect.preStart
    && h.has "install -m 0644" c.systemd.services.nix-connect.preStart
  );

  # INVENTORY: module.30.4
  light-nix-module-30-4 = check "module.30.4" (
    let
      c = cfg { services.nix-connect.adminAuthorizedKey = "ssh-ed25519 AAAA admin"; };
    in
    h.has "cat >" c.systemd.services.nix-connect.preStart && !(h.has "cat >" (exec c))
  );

  # INVENTORY: module.31.1
  light-nix-module-31-1 = check "module.31.1" (
    defaultCfg.services.nix-connect.adminAuthorizedKey == ""
  );

  # INVENTORY: module.31.2
  light-nix-module-31-2 = check "module.31.2" (
    let
      key = "ssh-ed25519 AAAA admin";
      c = cfg { services.nix-connect.adminAuthorizedKey = key; };
    in
    h.has key c.systemd.services.nix-connect.preStart
  );

  # INVENTORY: module.31.3
  light-nix-module-31-3 = check "module.31.3" (
    defaultCfg.services.nix-connect.adminAuthorizedKeyFile
    == "${defaultCfg.services.nix-connect.stateDir}/admin_authorized_keys"
  );

  # INVENTORY: module.32.1
  light-nix-module-32-1 = check "module.32.1" (
    defaultCfg.services.nix-connect.adminAuthorizedKey == ""
    && defaultCfg.users.users.nixos.openssh.authorizedKeys.keys == [ ]
  );

  # INVENTORY: module.32.2
  light-nix-module-32-2 = check "module.32.2" (
    let
      key = "ssh-ed25519 AAAA admin";
      c = cfg { services.nix-connect.adminAuthorizedKey = key; };
    in
    h.has key c.systemd.services.nix-connect.preStart
    && lib.elem c.services.nix-connect.adminAuthorizedKeyFile c.services.openssh.authorizedKeysFiles
  );

  # INVENTORY: module.32.3
  light-nix-module-32-3 = check "module.32.3" (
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

  # INVENTORY: module.33.1
  light-nix-module-33-1 = check "module.33.1" (
    !((h.mkSystem [ { } ]).options.services.nix-connect ? trustCheckInterval)
  );

  # INVENTORY: module.33.2
  light-nix-module-33-2 = check "module.33.2" (!(h.has "trust" (exec defaultCfg)));

  # INVENTORY: module.33.3
  light-nix-module-33-3 = check "module.33.3" (
    !((h.mkSystem [ { } ]).options.services.nix-connect ? trustCheckInterval)
  );

  # INVENTORY: module.34.1
  light-nix-module-34-1 = check "module.34.1" (
    let
      c = cfg {
        services.nix-connect = {
          stateDir = "/srv/nc";
          infoPort = 6060;
          controlPort = 6061;
          socket = "/tmp/c.sock";
          agentSocket = "/tmp/a.sock";
          kind = "live";
          initialAccount = "admin";
          sshUser = "ops";
          sshPort = 2222;
          pamService = "custom-pam";
          discovery.auto = false;
          discovery.interval = 15;
          discovery.timeout = 5;
          discovery.workers = 8;
          magicRollback.enable = false;
          magicRollback.mode = "manual";
          magicRollback.automaticTimeout = 45;
          magicRollback.manualTimeout = 900;
        };
      };
    in
    h.inOrder [
      "--state-dir"
      "--info-port"
      "--control-port"
      "--socket"
      "--agent-socket"
      "--kind"
      "--account"
      "--ssh-user"
      "--ssh-port"
      "--authorized-keys-file"
      "--pam-service"
      "'--discovery-auto=false'"
      "--discovery-interval"
      "--discovery-timeout"
      "--discovery-workers"
      "'--magic-rollback=false'"
      "--magic-mode"
      "--magic-auto-timeout"
      "--magic-manual-timeout"
    ] (lib.splitString " " (exec c))
  );

  # INVENTORY: module.34.2
  light-nix-module-34-2 = check "module.34.2" (
    let
      tokens = lib.splitString " " (
        exec (cfg {
          services.nix-connect.discovery.ranges = [
            "10.0.0.0/24"
            "10.0.1.0/24"
          ];
        })
      );
    in
    h.inOrder [ "--magic-manual-timeout" "--discovery-range" ] tokens
    && countToken "--discovery-range" tokens == 2
  );

  # INVENTORY: module.34.3
  light-nix-module-34-3 = check "module.34.3" (
    let
      c = cfg {
        services.nix-connect.discovery.auto = true;
        services.nix-connect.magicRollback.enable = false;
      };
    in
    h.has "--discovery-auto=true" (exec c)
    && h.has "--magic-rollback=false" (exec c)
    && !(h.has "--discovery-auto " (exec c))
    && !(h.has "--magic-rollback " (exec c))
  );

  # INVENTORY: module.34.4
  light-nix-module-34-4 = check "module.34.4" (
    let
      a = lib.splitString " " (exec defaultCfg);
      b = lib.splitString " " (
        exec (cfg {
          services.nix-connect.sshPort = 2222;
        })
      );
    in
    lib.length a == lib.length b && listDiffCount a b == 1
  );

  # INVENTORY: module.34.5
  light-nix-module-34-5 = check "module.34.5" (
    h.has "'/srv/nix connect'" (
      exec (cfg {
        services.nix-connect.stateDir = "/srv/nix connect";
      })
    )
  );

  # INVENTORY: module.35.1
  light-nix-module-35-1 = check "module.35.1" (
    let
      key = "ssh-ed25519 AAAA admin";
      c = cfg { services.nix-connect.adminAuthorizedKey = key; };
    in
    h.has key c.systemd.services.nix-connect.preStart
    && h.has "admin_authorized_keys" c.systemd.services.nix-connect.preStart
  );

  # INVENTORY: module.35.2
  light-nix-module-35-2 = check "module.35.2" (
    let
      key = "ssh-ed25519 AAAA admin";
      c = cfg { services.nix-connect.adminAuthorizedKey = key; };
    in
    h.has key c.systemd.services.nix-connect.preStart
    && h.has "0644" c.systemd.services.nix-connect.preStart
  );

  # INVENTORY: module.35.4
  light-nix-module-35-4 = check "module.35.4" (
    defaultCfg.systemd.services.nix-connect.preStart == ""
  );

  light-nix-module-webgui-1 = check "module.webgui.1" (
    let
      system = h.mkSystem [
        { services.nix-connect.enable = true; }
        ({ lib, ... }: {
          options.services.nix-web-gui = {
            enable = lib.mkOption {
              type = lib.types.bool;
              default = false;
            };
            port = lib.mkOption {
              type = lib.types.port;
              default = 8787;
            };
          };
        })
        {
          services.nix-web-gui = {
            enable = true;
            port = 9123;
          };
        }
      ];
    in
    h.has "--web-gui=true" (exec system.config)
    && h.has "--web-gui-port 9123" (exec system.config)
  );

  light-nix-module-webgui-2 = check "module.webgui.2" (
    h.has "--web-gui=false" (exec defaultCfg)
    && h.has "--web-gui-port 8787" (exec defaultCfg)
  );
}
