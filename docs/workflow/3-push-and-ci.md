# Step 3: Push and CI

This document is for agents that change files in the repository, when they commit and push. What CI checks is in `docs/done.md`, "Hard checks in CI".

## Entry

The coding agent has committed its work and is ready to push.

## Work

### Before you push

- Before you push, run the tests and checks with `nix develop -c ...`. Do not push to let CI find your errors.

### Commits

Commit messages and pull request titles follow `<type>(<component>)[SPA-<number>]: title`.

- `<type>` is one of `feat`, `chore`, `build`, `fix`, `style`, `docs` or `refactor`.
- `<component>` is the module you changed. For a change outside the modules, it is the document or the area, such as `workflow`, `ci` or `nix`.
- `SPA-0` is only for work with no issue.

### Git hooks and conflicts

- When a git hook fails, fix what it found and push again; never skip it (see `AGENTS.md`, "Never do these").
- When the hook itself is broken, stop and ask the maintainer.
- When the branch conflicts with `main`, merge `main` into it.

## Done

CI passes every check. The one exception: a failing protected-files check does not hold up a code pull request when the only protected files it changes are protected documents (see `docs/workflow/README.md`, "Keeping documents current").

## Going back

When CI fails, first tell whether the tests never started or really failed:

- A job that failed before its tests started, for example while setting up the environment or because GitHub had an outage, or a job that already passed on the same commit, is run again once, without an agent.
- If it fails again, a job whose tests never started goes to the maintainer, and a real failure goes to fixing (see `docs/workflow/README.md`, "Fixing").

A failing protected-files check is never fixed by an agent:

- A code pull request that only brought protected documents up to date goes on to step 4.
- A code pull request that changed any other protected file, which was not planned, stops and goes to the maintainer as a clarification.
- Planned changes to protected files come in a pull request of their own, which the maintainer admin-merges.
