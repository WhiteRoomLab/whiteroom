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
      devShells = forAllSystems (pkgs: {
        # Not mkShellNoCC: nixpkgs' Go enables cgo, and -race needs it.
        default = pkgs.mkShell {
          packages = devPackages pkgs;
          env.GOTOOLCHAIN = "local";
        };

        # The Ada/SPARK core of the engine (docs 3.6). gnat15Packages: the default GNAT 16 has no gnatprove.
        core = pkgs.mkShell {
          packages = devPackages pkgs ++ [
            pkgs.gnat15Packages.gprbuild
            pkgs.gnat15Packages.gnatprove
            # The provers; gnatprove bundles none. Not alt-ergo: it is unfree.
            pkgs.z3
            pkgs.cvc5
          ];
          # GNAT goes last so that cgo keeps stdenv's gcc (gnat in packages shadows gcc and cc; env.CC is overwritten).
          shellHook = ''
            export PATH="$PATH:${pkgs.gnat15Packages.gnat}/bin"
          '';
          env.GOTOOLCHAIN = "local";
        };
      });

      packages =
        let
          # The release (docs 9.4): `nix build .#release` is the archive, `nix build .#release-smoke` runs its executables.
          releaseOf =
            pkgs:
            import ./release/release.nix {
              inherit pkgs;
              go = goOf pkgs;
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
