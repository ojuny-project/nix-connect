{
  pkgs,
  lib,
  nixpkgs,
  self,
  system,
  nix-cache-discovery,
}:
let
  arguments = {
    inherit
      pkgs
      lib
      nixpkgs
      self
      system
      nix-cache-discovery
      ;
  };
in
(import ./module.nix arguments)
// (import ./nixos.nix arguments)
// (import ./iso.nix arguments)
// (import ./daemon.nix arguments)
// (import ./limitations.nix arguments)
