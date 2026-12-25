{
  description = "zhongkui development environment";

  inputs.nixpkgs.url = "github:NixOS/nixpkgs/nixos-unstable";
  # Only Go comes from this input, until nixos-unstable has Go 1.27.5 or
  # newer: 1.27.5 fixes GO-2026-7038 in encoding/json, and the 26.05 release
  # already ships it. Then remove this input and use nixpkgs's go again.
  inputs.nixpkgs-go.url = "github:NixOS/nixpkgs/nixos-26.05";

  outputs =
    {
      self,
      nixpkgs,
      nixpkgs-go,
      ...
    }:
    let
      systems = [
        "aarch64-darwin"
        "aarch64-linux"
        "x86_64-linux"
      ];
      forAllSystems = f: nixpkgs.lib.genAttrs systems (system: f nixpkgs.legacyPackages.${system});
      # The Go of the dev shell and of the installed zk. See the nixpkgs-go
      # input above.
      goFor = pkgs: nixpkgs-go.legacyPackages.${pkgs.stdenv.hostPlatform.system}.go_1_27;
    in
    {
      formatter = forAllSystems (pkgs: pkgs.nixfmt);

      # The zk that gets installed: nix profile add github:spacelions/zhongkui
      packages = forAllSystems (
        pkgs:
        let
          # The commit it is built from. A checkout with uncommitted changes
          # has no shortRev, and its dirtyShortRev ends in -dirty.
          version = self.shortRev or self.dirtyShortRev or "dirty";
        in
        {
          # nixpkgs's builder with the dev shell's Go. nixpkgs-go's own builder
          # would download a second set of build tools.
          default = pkgs.buildGoModule.override { go = goFor pkgs; } {
            pname = "zk";
            inherit version;
            src = self;
            subPackages = [ "cmd/zk" ];
            # The checksum of the Go modules, in a file of its own that is not
            # protected. When the modules, or the packages used from them,
            # change, run nix build and put into it the value after "got:".
            # If it prints none, empty the file first: go.sum stays the same
            # when a package of a listed module is used for the first time.
            vendorHash = nixpkgs.lib.fileContents ./go.mod.sri;
            # So that a changed go.sum builds the modules again.
            goSum = ./go.sum;
            ldflags = [ "-X main.version=${version}" ];
            # CI runs the tests. They need git and Nix, which a build has not.
            doCheck = false;
            meta.mainProgram = "zk";
          };
        }
      );

      devShells = forAllSystems (pkgs: {
        default = pkgs.mkShell {
          packages = with pkgs; [
            (goFor pkgs)
            # Without it, git here is whatever the host has: on a Mac, one
            # that may print in the system's language and fail the tests.
            gitMinimal
            golangci-lint
            gitleaks
            govulncheck
            hk
          ];
          shellHook = ''
            # Use this shell's Go toolchain and build settings, not the host's.
            unset GOROOT GOFLAGS GOEXPERIMENT CGO_ENABLED GOOS GOARCH
            export GOTOOLCHAIN=local

            # Register the pre-push hook from hk.pkl in this repository's git
            # config (Git 2.54 or newer). The hook enters this shell first, so
            # each worktree runs the hk and the tools of its own flake. hk's
            # own installer would pin one hk for every worktree instead. Only
            # this repository gets the hook, and CI does not need it.
            top=$(git rev-parse --show-toplevel 2>/dev/null)
            hook="nix develop -c hk run pre-push --from-hook"
            if [ -z "''${CI:-}" ] && cmp -s "$top/flake.nix" ${./flake.nix}; then
              if [ "$(git config --get hook.zhongkui-pre-push.command)" != "$hook" ]; then
                git config hook.zhongkui-pre-push.event pre-push
                git config hook.zhongkui-pre-push.command "$hook"
              fi
            fi
          '';
        };

        # VHS records terminal videos of zk for the acceptance review:
        # nix develop .#record -c vhs demo.tape. It has a shell of its own so
        # the default shell, and with it CI, does not pull in VHS's ffmpeg.
        record = pkgs.mkShell {
          packages = [ pkgs.vhs ];
        };
      });
    };
}
