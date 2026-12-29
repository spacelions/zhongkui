# zhongkui

zhongkui verifies code written by AI agents. It checks for evidence of two things: that every acceptance criterion works, and that the structure hasn't drifted.

See [AGENTS.md](AGENTS.md) for what it is, who it is for, and what it will not do. zhongkui is a work in progress.

## Install

You need Go. In a checkout, build `zk` into `bin/`:

```sh
make build
```

Link it once into a folder that is in your PATH, such as `~/.local/bin`:

```sh
ln -s "$PWD/bin/zk" ~/.local/bin/zk
```

For the newest version, run `git pull` and `make build` again.

Without a checkout:

```sh
go install github.com/spacelions/zhongkui/cmd/zk@main
```

`zk verify` runs a repository's checks in its Nix dev shell, so that command also needs Nix.

## Why "zhongkui"

Zhong Kui (钟馗, Zhōng Kuí) is the ghost catcher of Chinese folklore. In the best-known story, Emperor Xuanzong of Tang lay ill. He dreamed that a small demon was stealing from his palace, until a fierce, bearded figure in an official's robe seized it. The figure said he was Zhong Kui and had sworn to rid the world of demons. The emperor woke up cured and had the painter Wu Daozi paint what he had seen. Ever since, people have hung Zhong Kui's portrait on their doors to keep evil out, especially around the New Year and the Dragon Boat Festival.

Code written by agents has small demons of its own. The code looks tidy and passes its own tests. But a test may check nothing, an error may be silently ignored, logic may be copied instead of reused, or a change may wander into unrelated code. These demons are easy to miss when a pull request looks so polished.

zhongkui guards the door in the same way. It doesn't write the code; it decides what gets in. No argument can change the verdict of its hard checks. Its acceptance review asks for evidence that every criterion really works.

The command is `zk`, short for zhongkui.

## Development

You need Nix with flakes enabled, and Git 2.54 or newer. Run `nix develop` to enter the Nix dev shell, which has the tools this repository uses.

Entering the shell also registers a pre-push hook, which [hk](https://hk.jdx.dev) runs. The hook scans every push for secrets and checks the commit titles. When a push changes anything other than documentation, the hook also checks the pull request line limit and the folder file limit, and runs the linter on the commit being pushed; CI runs the test suite and coverage.

Format code with `golangci-lint fmt`.
