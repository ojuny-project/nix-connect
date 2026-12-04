{
  pkgs,
  lib,
  nixpkgs,
  self,
  system,
}:
let
  arguments = {
    inherit
      pkgs
      lib
      nixpkgs
      self
      system
      ;
  };
in
(import ./flake.nix arguments)
// (import ./module.nix arguments)
// (import ./nixos.nix arguments)
// (import ./iso.nix arguments)
// (import ./limitations.nix arguments)
