# zhongkui brief

zhongkui (钟馗, the ghost catcher of Chinese folklore) verifies code written by AI agents. For every pull request, it answers two questions:

1. **Does it work?** Every acceptance criterion has evidence: an end-to-end test that runs the real program.
2. **Did the structure stay on track?** The pull request makes no unrelated changes, reuses existing code, extracts shared logic, and puts new code in the right module.

It comes as one command, `zk`, plus the instructions that coding agents follow.

## Who it is for

zhongkui is for a maintainer who lets coding agents implement well-specified issues, and wants to merge their pull requests by reading a short report instead of every line.

- v1 has one user: zhongkui's own development. It verifies Go command-line programs.
- Next: a new project whose backend calls AI agents while it runs, which brings backend services into scope.
- Later: other teams, and existing codebases.

## What it does

- **Hard checks in CI, with no agents.** CI runs the hard checks: each job reports its own result, and the zhongkui GitHub App posts the protected-files check and the verdict comment. The checks cover:
  - lint rules and custom analyzers, checked against a baseline (the list of violations that already existed when a rule was added);
  - changes to protected files (the files that decide how zhongkui judges a change);
  - the project's declared build and test commands;
  - coverage;
  - an end-to-end test for every acceptance criterion;
  - a test that fails before a bug fix and passes after it;
  - security scanners.
- **Local agents from two vendors.** An agent from one vendor writes the code and its end-to-end tests from the acceptance criteria. An agent from the other vendor reviews the code and tests against those criteria, and never edits files. By default, Claude writes and Gemini reviews. The roles can be switched, but a vendor never accepts code that it changed.
- **`zk pick`** claims a Linear issue and opens a session in which the agent that will write the code writes the tech spec: how it will meet the issue's acceptance criteria. An issue that needs no tech spec goes straight to a coding session.
- **`zk patrol`** moves the work forward. It scans Linear for issues and tech specs that the maintainer approved with a comment and that have not moved on yet, approved issues to start, issues due for a round of the issue review or the tech spec review, answered clarifications, maintainer comments with no reply and issues whose tech spec is approved or skipped and that wait for their coding session, and GitHub for open pull requests. It starts the issue and tech spec reviews, opens the coding session once the maintainer has approved the tech spec, runs the acceptance review, fixes failures and review comments, and asks the owner (the person who approved the issue; the maintainer in v1) when it is unsure.
- **`zk rules`** turns the maintainer's review comments into rules, and makes each rule a machine check whenever possible.
- **Linear** holds the what and the why, and the tech spec that says how the work will be done: issues, acceptance criteria, tech specs and clarifications. **GitHub** holds the code, checks and reviews.

## What v1 must prove

On its own repository, zhongkui goes through two phases:

1. **Stabilization.** The maintainer still reads the code and compares it with the report. Every difference becomes a rule or a better check. This phase ends when the maintainer says it is stable.
2. **Blind review.** For about 20 pull requests, the maintainer decides on each one from the report alone, and then reads the code. Success means that the maintainer finds no problem that the report should have caught, and that for only a few pull requests (about 2 in 20) the report was not enough to decide.

## What it will not do

- Deploy or roll back.
- Run as a hosted service, or let others use anyone's subscription.
- Run agents in CI, or hold any AI vendor's credentials in CI.
- Merge pull requests. In v1, the maintainer merges every one by hand.
- Decide what is worth doing. The maintainer chooses the work by approving issues, and `zk` starts only approved ones.
- Run as a daemon or schedule processes. `zk` keeps no task state of its own: each run reads GitHub and Linear, acts, and exits.
- Build its core flow on one vendor's built-in features, such as `/code-review`, `/steward` or Managed Agents.
- Do free-form "take a look at this PR" reviews.
