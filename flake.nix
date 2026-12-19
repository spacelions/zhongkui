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
      devShells = forAllSystems (pkgs: {
        default = pkgs.mkShell {
          packages = with pkgs; [
            go
            golangci-lint
            gofumpt
            gitleaks
            govulncheck
            hk
          ];
          shellHook = ''
            # Use this shell's Go, not a GOROOT or toolchain from the host.
            unset GOROOT
            export GOTOOLCHAIN=local

            # Install the pre-push hook from hk.pkl on a developer's machine,
            # and again whenever hk changes; CI does not need it. The hook's
            # own steps enter this shell too, so skip the install when it is
            # already current.
            top=$(git rev-parse --show-toplevel 2>/dev/null)
            if [ -z "''${CI:-}" ] && [ -f "$top/hk.pkl" ]; then
              hk_bin=$(dirname "$(command -v hk)")
              if ! git config --get hook.hk-pre-push.command | grep -qF "$hk_bin"; then
                hk install >/dev/null
              fi
            fi
          '';
        };
      });
    };
}
