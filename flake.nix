{
  description = "whiteroom development environment";

  inputs.nixpkgs.url = "github:NixOS/nixpkgs/nixos-unstable";

  outputs =
    { self, nixpkgs, ... }:
    let
      inherit (nixpkgs) lib;
      # No x86_64-darwin: nixos-unstable has dropped it.
      forAllSystems =
        f:
        lib.genAttrs [
          "x86_64-linux"
          "aarch64-linux"
          "aarch64-darwin"
        ] (system: f nixpkgs.legacyPackages.${system});
      goOf = pkgs: pkgs.go_1_27;
      # The tools of the Ada/SPARK core (docs 3.6), one GNAT for the dev shell, the release and dmlog.
      # gnat15Packages: the default GNAT 16 has no gnatprove.
      coreToolsOf =
        pkgs:
        let
          gnat = pkgs.gnat15Packages;
        in
        {
          inherit (gnat) gprbuild gnatprove;
          # Goes last in PATH, so that cgo and build.sh keep stdenv's gcc (gnat shadows gcc and cc; env.CC is overwritten).
          gnatBin = "${gnat.gnat}/bin";
        };
      devPackages =
        pkgs:
        [
          (goOf pkgs)
          pkgs.gopls
          pkgs.golangci-lint
          pkgs.jq
          pkgs.python3
          # For go generate ./internal/webp.
          pkgs.libwebp
          pkgs.libvpx
          # For the tests of the server files of internal/build.
          pkgs.nginx
          pkgs.apacheHttpd
          # For the tests of internal/wpblock (WHITEROOM_WP_PARSER) and internal/wpformat
          # (WHITEROOM_WP_FORMATTING) against the PHP of WordPress.
          # Only the out output: the dev output pulls in the build tools of phpize.
          pkgs.php.unwrapped.out
        ]
        # For the dm-log-writes check of internal/store (mke2fs, e2fsck, debugfs); Linux only.
        ++ lib.optionals pkgs.stdenv.hostPlatform.isLinux [ pkgs.e2fsprogs ];
    in
    {
      devShells = forAllSystems (
        pkgs:
        let
          coreTools = coreToolsOf pkgs;
        in
        {
          # Not mkShellNoCC: nixpkgs' Go enables cgo, and -race needs it.
          default = pkgs.mkShell {
            packages = devPackages pkgs;
            env.GOTOOLCHAIN = "local";
          };

          # The Ada/SPARK core of the engine (docs 3.6).
          core = pkgs.mkShell {
            packages = devPackages pkgs ++ [
              coreTools.gprbuild
              coreTools.gnatprove
              # The provers; gnatprove bundles none. Not alt-ergo: it is unfree.
              pkgs.z3
              pkgs.cvc5
            ];
            shellHook = ''
              export PATH="$PATH:${coreTools.gnatBin}"
            '';
            env.GOTOOLCHAIN = "local";
          };
        }
      );

      packages =
        let
          # The release (docs 9.4): `nix build .#release` is the archive, `nix build .#release-smoke` runs its executables.
          releaseOf =
            pkgs:
            import ./release/release.nix {
              inherit pkgs;
              go = goOf pkgs;
              coreTools = coreToolsOf pkgs;
              src = lib.fileset.toSource {
                root = ./.;
                fileset = lib.fileset.unions [
                  ./go.mod
                  ./cmd
                  ./internal
                ];
              };
              version = lib.trim (builtins.readFile ./release/VERSION);
              rev = self.rev or self.dirtyRev or "unknown";
              lastModified = self.lastModified or 1;
            };
        in
        lib.recursiveUpdate
          (lib.genAttrs [ "x86_64-linux" "aarch64-linux" ] (
            system: releaseOf nixpkgs.legacyPackages.${system}
          ))
          {
            # The check of internal/store with dm-log-writes (docs 3.5), in virtual machines: `nix build -L .#dmlog`.
            # The store runs on the core: the build of the test binary runs build.sh (./internal has it and ada/).
            # It needs KVM, and CI does not build it. Only x86_64-linux has run it.
            x86_64-linux.dmlog =
              let
                pkgs = nixpkgs.legacyPackages.x86_64-linux;
              in
              import ./internal/logdb/dmlog/vm.nix {
                inherit pkgs;
                go = goOf pkgs;
                coreTools = coreToolsOf pkgs;
                src = lib.fileset.toSource {
                  root = ./.;
                  fileset = lib.fileset.unions [
                    ./go.mod
                    ./internal
                  ];
                };
              };
          };

      formatter = forAllSystems (pkgs: pkgs.nixfmt-tree);
    };
}
