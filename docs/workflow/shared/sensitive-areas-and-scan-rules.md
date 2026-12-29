The sensitive areas are listed under "Security" in `AGENTS.md`.

A change matches the scan rules when it:

- changes `.github/workflows/**`, `.zhongkui/**`, `.golangci.yml`, `analyzers/**`, `.gitleaks.toml`, `.gitleaksignore`, `**/.gitattributes`, `hk.pkl`, `flake.nix`, `flake.lock`, `go.mod` or `go.sum`;
- changes `internal/forge`, `internal/git`, `internal/verdict`, `internal/nix`, `internal/config`, `internal/httpapi`, `internal/keychain`, `internal/tracker`, `internal/auth`, `internal/dashboard`, `internal/store`, `internal/launchd`, `internal/daemon`, `internal/runner`, `internal/polling`, `internal/following`, `internal/sandbox`, `internal/ai` or `internal/check/protected.go`;
- adds or changes code that uses `os/exec`, `net/http`, `os.Getenv` or `os.LookupEnv`, or that reads a token or a file the pull request supplies.
