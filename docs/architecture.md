# zhongkui architecture

Where the code does not exist yet, this document describes the plan. Each package's doc comment says what the package does today.

## Principle: judging is separate from doing

The judging layer is zhongkui's referee: it takes data and returns findings, and every decision in it about whether something is right is pure logic. It never touches the network, never starts a process and never reads the working tree; its callers hand it file contents and diffs.

Code that talks to GitHub, Linear, `claude`, `agy`, git or Nix lives in the outside-world layer, and makes no decisions. The flow layer sits between the two: it fetches data through the outside world, hands it to judging, and sends the result on.

The judging layer is a program that applies rules, not an AI model. Where a model's judgment is needed, it comes from the acceptance agent: the AI agent that reviews the code and tests. `.zhongkui/config.toml` picks which agent plays that role (see "Agents"). The judging layer writes the questions for that agent, and checks that the code the agent quotes really exists.

There are four reasons to keep judging pure:

1. **The same data always gives the same verdict.** A check that fetched the changed files itself could answer differently in two runs, after a network error or a new push. When a check is handed its data, its verdict depends on that data alone, and the report can say exactly what was judged.
2. **It cannot read the wrong rules.** Rules always come from the base branch: the branch that the pull request will merge into. A check that read `.zhongkui/config.toml` from disk could pick up the copy that the pull request edited, so a pull request could loosen the rules it is judged by.
3. **The same judging runs in three places:** `zk verify` locally, CI's parallel jobs, and CI's verdict job. The parallel jobs run the pull request's code and each reports its own result; the verdict job never runs that code, and runs the checks that need only the diff and data from Linear. Each place gets its data in its own way, and judging does not need to know where it runs.
4. **It is easy to test.** Tests hand it data and read the findings. They use no fake servers or fake programs, and no code exists only to make tests possible.

### Example: checking protected paths in `zk verify`

```
zk verify              entry: takes the command
└─ internal/verify     flow: runs the steps in order
   ├─ internal/git     outside world: which files changed against the
   │                   base branch, and the base branch's .zhongkui/config.toml
   ├─ internal/config  judging: parses the configuration
   ├─ internal/check   judging: which changes touch protected files
   └─ internal/report  judging: writes the report for cli to print
```

In CI's verdict job, `internal/verdict` takes the place of `internal/verify`. It gets its data from `internal/git`, `internal/github` and `internal/linear`. It calls the same judging code, and posts the result through `internal/github`.

## Modules

| Layer | Directory | Responsibility |
| -- | -- | -- |
| Entry | `cmd/zk` | The `zk` binary: a single package with no subdirectories. It builds the outside-world clients and the flows, and picks the agent for each role from the configuration. It hands the flows to `internal/cli`, and turns errors into exit codes. |
| Entry | `internal/cli` | Defines the commands and flags. Writes output for people, and offers `--json` where a program reads the output. |
| Flow | `internal/verify` | `zk verify`. It runs the hard checks locally, in git hooks and in CI's parallel jobs. It runs the commands declared in `.zhongkui/config.toml` through `internal/nix`, and gets diffs through `internal/git`. Then it hands golangci-lint's output to `internal/lang/golang`, and everything else to `internal/check`. |
| Flow | `internal/verdict` | The CI verdict job. It never runs the pull request's code: it runs the checks that need only the diff and data from Linear, such as the protected-files check, posts their results, and posts the verdict comment. |
| Flow | `internal/pick` | `zk pick` and `zk release`. |
| Flow | `internal/patrol` | `zk patrol`. It scans Linear for issues and tech specs that the maintainer approved with a comment and that have not moved on yet, approved issues to start, issues due for a round of the issue review or the tech spec review, answered clarifications, maintainer comments with no reply, and issues in Code In Progress with no pull request or only draft pull requests: it moves them back when their tech spec is neither approved nor skipped, and otherwise opens the coding session of those with no pull request. It scans GitHub for open pull requests, and moves the work on, one pull request at a time. |
| Flow | `internal/rules` | `zk rules`. |
| Flow | `internal/setup` | `zk init`. It generates the CI workflows. It does not install git hooks; it tells the maintainer to call `zk verify` from the project's own pre-push hook. |
| Judging | `internal/check` | The hard checks (see `docs/done.md`): protected files, scope, baseline, acceptance criteria compared with end-to-end tests, and the rest. |
| Judging | `internal/lang/` | Language packs, one directory per language. The Go pack, `internal/lang/golang`, parses the Go source it is handed, using `go/parser`. It never uses `go/packages`, which starts `go list`. It builds the list of functions and types. It finds `//nolint` comments, the text `DO NOT EDIT`, and newly added skips, sleeps and retries. It also normalizes golangci-lint output. |
| Judging | `internal/accept` | Builds the list of acceptance questions, and verifies the code quoted in the answers. |
| Judging | `internal/report` | The one format for all findings. It renders the report (verdict first), its JSON and zhongkui's comments. It also parses them back, so `internal/patrol` reads earlier comments through it. It keeps output within GitHub's size limits. |
| Judging | `internal/config` | Parses and validates zk's files in `.zhongkui/`: the configuration and the baseline. It works from the bytes it is given, and never opens files. |
| Outside world | `internal/github` | GitHub, over its HTTP API: pull requests, comments, check runs. It takes its token from `GITHUB_TOKEN`, or gets it once from `gh auth token`. It never runs other `gh` commands. In CI, the workflow creates a short-lived GitHub App token with `actions/create-github-app-token` and passes it in `GITHUB_TOKEN`, so zk never signs App JWTs and never handles the App's private key. |
| Outside world | `internal/linear` | Linear: issues, acceptance criteria, history, comments, states. |
| Outside world | `internal/claude` | The only place that runs `claude`. It implements the agent contract. |
| Outside world | `internal/agy` | The only place that runs `agy`, Antigravity's command-line tool for Gemini. It implements the agent contract. |
| Outside world | `internal/git` | Local git: worktrees, fetch, merge, diffs, file contents at a given commit. |
| Outside world | `internal/nix` | Runs the project's declared commands inside its Nix dev shell (`nix develop --no-update-lock-file -c`). It also checks that nix can enter that shell. |
| Contract | `internal/agent` | The agent contract: the types, and the one interface that `internal/claude` and `internal/agy` implement and that flows call. It holds nothing else. |
| Support | `internal/testutil` | Shared test helpers. |
| Support | `analyzers/` | Custom go/analysis checkers, built into one multichecker binary that `zk verify` runs through `internal/nix`. Its `main` sits under `analyzers/cmd/`. Protected (see `docs/workflow/README.md`, "Protected files"). |
| Support | `e2e/` | End-to-end tests written with testscript (see "Tests"). |

Each outside-world package is named after the one system it talks to, so its name says what it does.

## How modules may depend on each other

Dependencies only point down: entry, then flow, then judging and outside world. In addition:

- Flow packages never import each other. Code that two commands both need moves down into the judging or outside-world layer.
- A judging package never imports an outside-world package, and an outside-world package never imports a judging package. A flow package fetches data through the outside world and hands it to judging.
- Outside-world packages never import each other.
- Inside judging, `internal/report` and `internal/config` sit at the bottom. The language packs under `internal/lang/` may import them. `internal/check` and `internal/accept` may import all three (`internal/report`, `internal/config` and the language packs), but not each other. Only `internal/config` parses TOML.
- Except in tests, `internal/cli` reaches the outside world and judging only through flow packages.
- Except in tests, only outside-world packages and `internal/testutil` start processes or make HTTP calls.
- `internal/agent` imports only the standard library and its own packages. Only flows, `internal/claude`, `internal/agy`, `cmd/zk` and `internal/agent` itself may import it.
- `analyzers/` imports only the standard library, `golang.org/x/tools` and its own packages. It never imports `internal/`, so the analyzers on the base branch keep working, whatever a pull request changes in `internal/`. Nothing outside `analyzers/` imports it.
- Only `_test.go` files and `internal/testutil` itself may import `internal/testutil`. `internal/testutil` imports no product package except `internal/report` and `internal/config`.
- Nothing outside `e2e/` imports a package in `e2e/`.
- Every Go package sits in a directory in the module table, or below one; `cmd/zk` has no subdirectories. depguard checks this both ways: code in any other directory may import nothing, and no package may import that code. So a new module needs changes to this document and to the depguard settings first. A new directory inside a module, such as a language pack under `internal/lang/`, needs neither.
- No package imports a directory that `./...` skips, since no linter reads such a directory. `./...` skips a directory whose name starts with `_` or `.`, or is `testdata`.

The exact import rules live in `.golangci.yml`: in the depguard settings and in revive's `imports-blocklist`. The linter enforces them.

While Go is the only language, the language packs share no interface. When a second language arrives, the functions that both packs provide become a small interface in `internal/lang`.

## Agents

zhongkui works with two agent vendors: Claude, through `internal/claude`, and Gemini, through `internal/agy`. Both run only on the maintainer's machine, never in CI.

- **One contract.** Both implement the interface in `internal/agent`. It has two methods: one starts an interactive session with a first task, and the other runs a task once, without interaction. Each call takes a request with the model, the optional effort level and the limits on what the agent may do; for one-off runs, it also carries the JSON shape of the result. There is no method for reading `AGENTS.md`: both command-line tools already read it in the project directory. Flows depend only on this contract.
- **Roles are configured.** `.zhongkui/config.toml` names a vendor and a model for each role, plus an optional effort level. The roles are coding, fixing, conflict resolution, acceptance and rules. Both `claude` and `agy` accept the effort level as `--effort`. By default, Claude writes and Gemini reviews, and any role can be switched. Claude models are named by alias, such as `opus`, so an upgrade needs no configuration change. `agy` has no aliases, so its model names change when Gemini's do.
- **The writer never reviews its own work.** The vendor of the acceptance role must differ from the vendor of every role that changes code: coding, fixing and conflict resolution. `internal/config` rejects a configuration that breaks this rule; otherwise one vendor could fix code and then accept its own fix. Because `agy` also runs Claude models, `internal/config` also checks that every model a role names, including the fixing role's stronger model, belongs to that role's vendor. A fresh session of the same model brings a new view, but the same blind spots. Every review role, the acceptance review and the security review, comes from a vendor other than these roles. In v1 the security review is a fresh session with the acceptance role's vendor and model, so the configuration needs no role of its own for it.
- **The tech spec has a writer and a reviewer.** In step 2 of the workflow (see `docs/workflow/2-design.md`), the vendor of the coding role writes the tech spec, and the vendor of the acceptance role reviews it, each with its strongest model. In v1 the driver starts both sessions and picks those models, so the configuration needs no roles of their own for them.
- **No fallback across vendors.** When one vendor fails, the other does not step in, because that could break the rule above. The step is left undone, and the next `zk patrol` run tries again.
- **Adding a vendor** means adding one more outside-world package that implements the same contract.

## Change types and reference implementations

Most changes are one of the types below. Each type gets one reference implementation, built with the first real feature of that type. The table lists it once it is merged. New code of that type follows its reference.

| Change type | Touches | Reference |
| -- | -- | -- |
| A new hard check | `internal/check`, its report in `internal/report`, an offline end-to-end test | the protected-files check: `internal/check/protected.go`, `internal/report/protected.go` and `e2e/testdata/protected_*.txtar` |
| A new command or flag | `internal/cli`, one flow package, and the wiring in `cmd/zk` | `zk verify`: `internal/cli/verify.go` and `internal/verify` |
| A new call to an outside system | one method in the matching outside-world package, tested against a local fake server | creating a check run: `CreateCheckRun` in `internal/github/checkrun.go`, its unit test against the fake server in `internal/testutil`, and `e2e/testdata/verdict_*.txtar` |
| A new language-pack capability | `internal/lang/golang` | reading golangci-lint's results: `internal/lang/golang/golangcilint.go`, the finding format in `internal/report/finding.go` and `e2e/testdata/lint_*.txtar` |
| A new custom analyzer | `analyzers/`, with analysistest good and bad examples | not yet |
| A new agent capability | the contract in `internal/agent`, and both `internal/claude` and `internal/agy` | not yet |

## Foundational conventions

**Command line.** Commands and flags use cobra. Commands return errors, and `cmd/zk` turns them into the exit codes below.

**Configuration.** Project settings live in `.zhongkui/config.toml`, and the baseline lives in `.zhongkui/baseline.toml`. `internal/config` parses both with `github.com/pelletier/go-toml/v2`. Verification always reads the copies on the base branch, and hands them to the parser as file content. Two rules keep them strict:

- Decode with `DisallowUnknownFields`, so a misspelled key is an error instead of being silently ignored.
- Environment variables and flags never override verification settings, so no run can loosen the project's rules.

Secrets never go in `.zhongkui/`. They come from the environment, or from logins the user already has, such as `gh`, `claude` and `agy`.

**Output and logging.** Standard output carries the command's result, for people or as JSON. Logs go to standard error through `log/slog`. The `--verbose` flag adds debug detail.

**Errors.** Wrap errors with context using `fmt.Errorf("...: %w", err)`. Exit codes:

- `0`: done, and every check passed;
- `1`: done, and at least one check failed;
- `2`: could not finish, for example bad input, a missing tool or an API error.

`zk verdict` is an exception: it reports through the check results it posts to GitHub, not through its exit code. It exits `0` once it has posted them, whatever they say, and exits `2` when it cannot finish.

What blocks the merge is a check result that fails, or one that is missing when `zk verdict` cannot finish: the ruleset for the default branch requires the check results that the zhongkui GitHub App posts, accepted only from the App, and those of CI's jobs (Build zk from main and the jobs that run the pull request's code), accepted only from GitHub Actions (see `docs/done.md`, "Hard checks in CI", for why those jobs never get a token that can write check results or commit statuses). CI's verdict job is triggered by `workflow_run` so that it runs the default branch's workflow, which a pull request cannot change, keeps the App's key away from pull request code, and runs only after the maintainer has let an outside contributor's pull request run. It runs on the default branch, so GitHub shows the job's own status on the latest commit of the default branch, not on the pull request. Exiting `1` would mark that commit as failing and block nothing.

**Context.** Any function that does I/O takes a `context.Context` as its first parameter. In test helpers, it comes right after `*testing.T`, `*testing.B`, `*testing.F` or `testing.TB`.

**Package comments.** Each package's doc comment says what the package does and how. It gives more detail than the module table above, which aims for one line per module. The comment changes with the code, in the same pull request. Once a package is written, its comment takes over the details that this document gives about it, and the maintainer trims them from this document in the next documentation pull request.

**Wiring.** An outside-world client that calls an HTTP API takes the API's base URL in its constructor. Flow packages take concrete outside-world clients as constructor arguments. They take agents through the `internal/agent` interface, which has two real implementations. No interface exists only so that tests can swap in mocks.

**Tests.**

- Unit tests sit next to the code they test.
- Tests fake external programs, such as `claude` and `agy`, by putting a fake binary on `PATH`. Flow tests use the real `internal/claude` and `internal/agy` against those fakes, never a hand-written stand-in for the `internal/agent` interface. So the code that runs the real tools is tested too. Unit and integration tests fake HTTP APIs by pointing the real clients at local servers. Until the test GitHub organization in `docs/done.md` exists, offline end-to-end tests fake GitHub the same way. A fake that several tests use is shared: its content lives in `internal/testutil`, and the test-script command that installs it lives in `e2e`, next to the tests. A fake that only one scenario needs may stay in its test. There are no other test-only packages.
- End-to-end tests run the compiled `zk` in a temporary directory. `docs/done.md`, "Evidence", says which kinds there are and what each kind may reach.
