# AGENTS.md

This file says how agents work in this repository. Read these documents first; this file does not repeat them:

- [docs/brief.md](docs/brief.md): what zhongkui is and what it will not do.
- [docs/architecture.md](docs/architecture.md): the layers, the modules, and where new code goes.
- [docs/workflow/README.md](docs/workflow/README.md): how work moves through zhongkui step by step, from the issue review to the hand-over, the rules the steps share, and the reviewers' briefs.
- [docs/done.md](docs/done.md): what "done" means for a pull request, the evidence and the test rules.
- [docs/rules/README.md](docs/rules/README.md) and [docs/rules/soft.md](docs/rules/soft.md): the hard and the soft rules.

Every agent, whatever its role, writes in plain language: short sentences and common words, saying what happens and why. This covers everything a person reads, such as documentation, issue drafts, code comments, commit messages, pull request text, reports and questions. Review comments are written for agents: short, and technical words are allowed (see `docs/workflow/README.md`, "Reviewers").

Everything agents write on Linear and GitHub is in English. Chat with the maintainer is not covered by this rule.

First find the step you are in, in `docs/workflow/README.md`, and follow its document.

## Never do these

Every agent, whatever its role, never merges a pull request.

These rules are for agents that change files in the repository:

- Do not skip or weaken git hooks, for example with `--no-verify`, an environment variable that turns them off, or an edit to the hook configuration.
- Do not rewrite pushed history: no force-push, and no rebase of commits you have pushed. To resolve conflicts, merge `main` into your branch.
- Never push to `main`.
