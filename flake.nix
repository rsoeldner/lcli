{
  description = "lcli: Linear issues, comments and workflow states from the CLI";

  inputs.nixpkgs.url = "github:NixOS/nixpkgs/nixpkgs-26.11";

  outputs = { self, nixpkgs }:
    let
      systems = [ "x86_64-linux" "aarch64-darwin" ];
      forAllSystems = nixpkgs.lib.genAttrs systems;
    in
    {
      packages = forAllSystems (system:
        let pkgs = nixpkgs.legacyPackages.${system}; in
        rec {
          lcli = pkgs.buildGoModule {
            pname = "lcli";
            version = "0.1.0";
            src = self;
            vendorHash = "sha256-lCHYI+ShYHFcT2PZSxI6DXKFIiGFeUxtDfAhO4vIce8=";
            # Tests that need ffmpeg skip themselves when it is absent;
            # `lcli issue --frames` needs ffmpeg on PATH at runtime.
            meta.mainProgram = "lcli";
          };
          default = lcli;
        });

      devShells = forAllSystems (system:
        let pkgs = nixpkgs.legacyPackages.${system}; in
        {
          default = pkgs.mkShell {
            packages = [ pkgs.go pkgs.ffmpeg ];
          };
        });
    };
}
