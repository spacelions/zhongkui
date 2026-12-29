{
  description = "zhongkui development environment";

  inputs.nixpkgs.url = "github:NixOS/nixpkgs/nixos-unstable";
  # Only Go comes from this input, until nixos-unstable has Go 1.27.5 or
  # newer: 1.27.5 fixes GO-2026-7038 in encoding/json, and the 26.05 release
  # already ships it. Then remove this input and use nixpkgs's go again.
  inputs.nixpkgs-go.url = "github:NixOS/nixpkgs/nixos-26.05";

  outputs =
    { nixpkgs, nixpkgs-go, ... }:
    let
      systems = [
        "aarch64-darwin"
        "aarch64-linux"
        "x86_64-linux"
      ];
      forAllSystems = f: nixpkgs.lib.genAttrs systems (system: f nixpkgs.legacyPackages.${system});
    in
    {
      formatter = forAllSystems (pkgs: pkgs.nixfmt);

      devShells = forAllSystems (pkgs: {
        default = pkgs.mkShell {
          packages = with pkgs; [
            # See the nixpkgs-go input above.
            nixpkgs-go.legacyPackages.${stdenv.hostPlatform.system}.go_1_27
            # Without it, git here is whatever the host has: on a Mac, one
            # that may print in the system's language and fail the tests.
            gitMinimal
            golangci-lint
            gitleaks
            govulncheck
            hk
            # The pull-request-lines hook in hk.pkl reads gh stack's JSON with it.
            jq
          ];
          shellHook = ''
            # Use this shell's Go toolchain and build settings, not the host's.
            unset GOROOT GOFLAGS GOEXPERIMENT CGO_ENABLED GOOS GOARCH
            export GOTOOLCHAIN=local
            # A Go environment file, GOENV's or the host's default one, can
            # set the same things, such as test-skipping GOFLAGS. Nothing can
            # be under /dev/null, so Go reads no file and go env -w fails.
            # GOENV=off would let go env -w write the host's default file.
            export GOENV=/dev/null/go.env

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
