{
  description = "zhongkui development environment";

  inputs.nixpkgs.url = "github:NixOS/nixpkgs/nixos-unstable";

  outputs =
    { nixpkgs, ... }:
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
            go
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
            if [ -z "''${CI:-}" ] && cmp -s "$top/flake.nix" ${./flake.nix} \
              && [ "$(git config --get hook.zhongkui-pre-push.command)" != "$hook" ]; then
              git config hook.zhongkui-pre-push.event pre-push
              git config hook.zhongkui-pre-push.command "$hook"
            fi
          '';
        };
      });
    };
}
