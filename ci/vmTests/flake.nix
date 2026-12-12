{
  description = "nix-connect vmTests CI target";

  inputs.target.url = "path:../..";
  inputs.nixpkgs.follows = "target/nixpkgs";
  inputs.nix-cache-discovery.follows = "target/nix-cache-discovery";

  outputs =
    { self, target, nixpkgs, nix-cache-discovery }:
    let
      system = "x86_64-linux";
      pkgs = import nixpkgs { inherit system; };
      lib = pkgs.lib;
      vmTests =
        import ../../tests/heavy-nix/default.nix {
          self = target;
          inherit pkgs lib nixpkgs nix-cache-discovery system;
        }
        // {
          single-node = import ../../nix/tests/single-node.nix { inherit pkgs; };
          two-node = import ../../nix/tests/two-node.nix { inherit pkgs; };
        };
    in
    {
      hydraJobs.x86_64-linux.full = pkgs.linkFarm "nix-connect-vmTests-full-x86_64-linux" (
        lib.mapAttrsToList (name: path: { inherit name path; }) vmTests
      );
    };
}
