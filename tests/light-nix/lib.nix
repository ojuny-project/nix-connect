{
  pkgs,
  lib,
  nixpkgs,
  self,
  system,
}:
let
  repo = ../..;
  modulePath = repo + "/nix/module.nix";
  module = import modulePath;
  packages = import (repo + "/nix/packages.nix") { inherit pkgs; };
  baseline = {
    nixpkgs.hostPlatform = system;
    system.stateVersion = "25.11";
  };
  mkSystem =
    modules:
    lib.nixosSystem {
      inherit system;
      modules = [
        module
        baseline
      ]
      ++ (if lib.isList modules then modules else [ modules ]);
    };
  cfgOf = extra: (mkSystem [ extra ]).config;
  deploy = self.nixosConfigurations.deploytarget.config;
  devShell = self.devShells.${system}.default;
  getName = p: lib.getName p;
  namesOf = ps: map getName ps;
  hasTool = ps: name: lib.any (p: getName p == name) ps;
  check =
    id: condition:
    if condition then
      pkgs.runCommand "check-light-nix-${id}" { } "touch $out"
    else
      throw "light-nix check ${id} failed";
  fails = id: expression: check id (!(builtins.tryEval expression).success);
  has = needle: haystack: lib.hasInfix needle haystack;
  execStartOf = cfg: cfg.systemd.services.nix-connect.serviceConfig.ExecStart;
  pkgNames = cfg: namesOf cfg.environment.systemPackages;
  indexOf =
    item: list:
    let
      matches = lib.filter (i: lib.elemAt list i == item) (lib.range 0 (lib.length list - 1));
    in
    if matches == [ ] then null else lib.head matches;
  inOrder =
    items: list:
    let
      positions = map (item: indexOf item list) items;
      pairs = lib.zipLists positions (lib.tail positions);
    in
    lib.all (p: p != null) positions
    && lib.all (pair: pair.fst != null && pair.snd != null && pair.fst < pair.snd) pairs;
in
{
  inherit
    repo
    modulePath
    module
    packages
    baseline
    mkSystem
    cfgOf
    deploy
    devShell
    getName
    namesOf
    hasTool
    check
    fails
    has
    execStartOf
    pkgNames
    indexOf
    inOrder
    ;
  checkScript =
    id: script:
    pkgs.runCommand "check-light-nix-${id}"
      {
        nativeBuildInputs = [
          pkgs.coreutils
          pkgs.gnugrep
        ];
      }
      ''
        ${script}
        touch $out
      '';
}
