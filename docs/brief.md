# zhongkui brief

zhongkui (钟馗, the demon queller of Chinese folklore) verifies code written by
AI agents. For every pull request it answers two questions:

1. **Does it work?** Every acceptance criterion has evidence: an end-to-end
   test that runs the real program.
2. **Did the structure stay on track?** No unrelated changes, existing code
   reused, shared logic extracted, new code in the right module.

It ships as one command, `zk`, plus the instructions that coding agents follow.

## Who it is for

A maintainer who lets coding agents implement well-specified issues and wants
to merge their pull requests by reading a short report instead of every line.

- v1 has one user: zhongkui's own development. It verifies Go command-line
  programs.
- Next: a new project with an agent-backed backend, which brings backend
  services into scope.
- Later: other teams, and existing codebases.

## What it does

- **Hard checks in CI, with no agents.** Lint rules and custom analyzers
  checked against a baseline, protected files, the project's declared build
  and test commands, coverage, an end-to-end test for every acceptance
  criterion, a test that fails before a bug fix and passes after it, and
  security scanners. The zhongkui GitHub App posts the verdict.
- **Local agents from two vendors.** One writes the code and its end-to-end
  tests from the acceptance criteria. The other reviews the code and tests
  against those criteria, and reviews changes to the design documents; it
  never edits files. By default Claude writes and Gemini reviews, and the
  roles can be switched, but nothing is reviewed by the vendor that wrote it.
- **`zk pick`** claims a Linear issue and opens a coding session with its
  acceptance criteria.
- **`zk patrol`** moves open pull requests forward: acceptance review, fixes
  for failures and review comments, and questions to the owner when unsure.
- **`zk rules`** turns the maintainer's review comments into rules, as machine
  checks whenever possible.
- **Linear** holds what and why: issues, acceptance criteria, clarifications.
  **GitHub** holds how: code, checks, reviews.

## What v1 must prove

On its own repository, zhongkui goes through two phases:

1. **Stabilization.** The maintainer still reads the code and compares it with
   the report. Every difference becomes a rule or a better check. This phase
   ends when the maintainer says it is stable.
2. **Blind review.** For about 20 pull requests, the maintainer decides from
   the report alone, then reads the code. Success means no problem the report
   should have caught, and few pull requests (about 2 in 20) where the report
   was not enough to decide.

## What it will not do

- Deploy or roll back.
- Run as a hosted service, or offer anyone's subscription to others.
- Run agents, or hold any AI vendor's credentials, in CI.
- Merge pull requests. In v1 the maintainer merges every one by hand.
- Pick the next issue by itself (not in v1).
- Run as a daemon or schedule processes. `zk` keeps no task state of its own;
  each run reads GitHub and Linear, acts, and exits.
- Build its core flow on one vendor's built-in features, such as
  `/code-review`, `/steward` or Managed Agents.
- Free-form "take a look at this PR" reviews.
