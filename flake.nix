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
              # Older Git ignores hooks in git config without a word. This is
              # the host's Git, the one that runs `git push`.
              version=$(git --version | sed -E 's/^[^0-9]*([0-9]+)\.([0-9]+).*/\1 \2/')
              read -r major minor <<< "$version"
              if [ "$major" -lt 2 ] || { [ "$major" -eq 2 ] && [ "$minor" -lt 54 ]; }; then
                echo "warning: $(git --version) is older than 2.54," >&2
                echo "so the pre-push hook will not run." >&2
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
