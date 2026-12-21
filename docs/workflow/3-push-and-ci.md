# Step 3: Push and CI

This document is for agents that change files in the repository, when they commit and push. What CI checks is in `docs/done.md`, "Hard checks in CI".

## Before you push

- Before you push, run the tests and checks with `nix develop -c ...`. Do not push to let CI find your errors.

## Commits

Commit messages and pull request titles follow `<type>(<component>)[SPA-<number>]: title`.

- `<type>` is one of `feat`, `chore`, `build`, `fix`, `style`, `docs` or `refactor`.
- `<component>` is the module you changed. For a change outside the modules, it is the document or the area, such as `workflow`, `ci` or `nix`.
- `SPA-0` is only for work with no issue.
