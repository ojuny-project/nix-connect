{ pkgs }:
let
  version = "0.1.0";
  src = pkgs.lib.cleanSource ../.;

  runtimeTools = with pkgs; [
    btrfs-progs
    coreutils
    cryptsetup
    deploy-rs
    disko
    dosfstools
    e2fsprogs
    f2fs-tools
    findutils
    gptfdisk
    git
    gnugrep
    gnused
    iproute2
    mkpasswd
    nftables
    nix
    nixos-anywhere
    nixos-install-tools
    openssh
    pamtester
    parted
    procps
    rsync
    sudo
    util-linux
    wireguard-tools
    xfsprogs
  ];

  wrapRuntime = ''
    if [ -d "$out/bin" ]; then
      for program in "$out"/bin/*; do
        if [ -f "$program" ] && [ -x "$program" ]; then
          wrapProgram "$program" --prefix PATH : ${pkgs.lib.makeBinPath runtimeTools}
        fi
      done
    fi
  '';

  common = {
    inherit version src;
    vendorHash = "sha256-fChH7+8nZvJst4sG6RFDLWyESblTpKcgyQN62V87JB4=";
    doCheck = true;
    nativeBuildInputs = [ pkgs.makeWrapper ];
    nativeCheckInputs = [ pkgs.git ];
    postFixup = wrapRuntime;
  };
in
{
  nixconnect-daemon = pkgs.buildGoModule (common // {
    pname = "nixconnect-daemon";
    subPackages = [ "cmd/nixconnect-daemon" ];
    meta = {
      mainProgram = "nixconnect-daemon";
    };
  });

  nixconnect = pkgs.buildGoModule (common // {
    pname = "nixconnect";
    subPackages = [ "cmd/nixconnect" ];
    meta = {
      mainProgram = "nixconnect";
    };
    postInstall = ''
      ln -s nixconnect $out/bin/ncon
    '';
  });

  nixconnect-tests = pkgs.buildGoModule (common // {
    pname = "nixconnect-tests";
    subPackages = [ "cmd/nixconnect-daemon" ];
    doCheck = true;
    checkPhase = ''
      go test ./internal/... ./cmd/nixconnect-session ./cmd/nixconnect-vpn ./cmd/nixconnect-web
    '';
    env = {
      CGO_ENABLED = "1";
    };
    nativeBuildInputs = [
      pkgs.makeWrapper
      pkgs.pkg-config
      pkgs.gobject-introspection
    ];
    buildInputs = [
      pkgs.glib
      pkgs.gobject-introspection
      pkgs.gtk4
      pkgs.libadwaita
    ];
    postFixup = "";
  });

  nixconnect-gui = pkgs.buildGoModule (common // {
    pname = "nixconnect-gui";
    subPackages = [ "cmd/nixconnect-gui" ];
    meta = {
      mainProgram = "nixconnect-gui";
    };
    doCheck = false;
    env = {
      CGO_ENABLED = "1";
    };
    nativeBuildInputs = [
      pkgs.makeWrapper
      pkgs.pkg-config
      pkgs.gobject-introspection
      pkgs.wrapGAppsHook4
    ];
    buildInputs = [
      pkgs.glib
      pkgs.gobject-introspection
      pkgs.gtk4
      pkgs.libadwaita
    ];
    postInstall = ''
      install -Dm644 ${../org.ojuny.NixConnect.desktop} \
        $out/share/applications/org.ojuny.NixConnect.desktop
    '';
    postFixup = wrapRuntime;
  });

  nixconnect-session = pkgs.buildGoModule (common // {
    pname = "nixconnect-session";
    subPackages = [ "cmd/nixconnect-session" ];
    meta = {
      mainProgram = "nixconnect-session";
    };
  });

  nixconnect-vpn = pkgs.buildGoModule (common // {
    pname = "nixconnect-vpn";
    subPackages = [ "cmd/nixconnect-vpn" ];
    meta = {
      mainProgram = "nixconnect-vpn";
    };
  });

  nixconnect-web = pkgs.buildGoModule (common // {
    pname = "nixconnect-web";
    subPackages = [ "cmd/nixconnect-web" ];
    meta = {
      mainProgram = "nixconnect-web";
    };
  });

  nixconnect-monitor = pkgs.writeShellApplication {
    name = "nixconnect-monitor";
    runtimeInputs = [
      pkgs.python3
      pkgs.ncurses
      pkgs.kbd
    ];
    text = ''
      export TERMINFO_DIRS=${pkgs.ncurses}/share/terminfo''${TERMINFO_DIRS:+:$TERMINFO_DIRS}
      exec ${pkgs.python3}/bin/python3 ${../monitor/nixconnect_monitor.py} "$@"
    '';
  };

  nixconnect-source = pkgs.runCommand "nixconnect-source" { } ''
    mkdir -p $out
    cp -r ${src}/. $out/
  '';
}
