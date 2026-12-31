The sensitive areas are listed under "Security" in `AGENTS.md`.

A change matches the scan rules when it:

- changes `.github/workflows/**`, `.zhongkui/**`, `.golangci.yml`, `analyzers/**`, `.gitleaks.toml`, `.gitleaksignore`, `**/.gitattributes`, `hk.pkl`, `flake.nix`, `flake.lock`, `go.mod`, `go.sum` or `docs/workflow/shared/sensitive-areas-and-scan-rules.md`;
- changes `internal/verdict`, `internal/verify`, `internal/auth`, `internal/sandbox`, `internal/git`, `internal/nix`, `internal/daemon/launchd`, `internal/daemon/supervisor.go`, `internal/httpapi`, `internal/config`, `internal/ai`, `internal/runner`, `internal/forge`, `internal/sharedkernel`, `internal/tracker/internal/client`, `internal/assemble/pullrequest`, `internal/check/protected.go`, `internal/check/permission.go` or `internal/check/form`;
- adds or changes code that uses `os/exec`, `net/http`, `os.Getenv` or `os.LookupEnv`, or that reads a token or a file the pull request supplies.
